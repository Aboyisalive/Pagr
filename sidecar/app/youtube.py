# SPDX-License-Identifier: AGPL-3.0-only
"""YouTube caption extraction via yt-dlp.

Track preference: the caller's language (if given), then manual captions
(English first, then any), then automatic captions (same order). Only
youtube.com/youtu.be (and nocookie) hosts are accepted. The chosen caption
track is downloaded through the same SSRF-guarded fetcher as URL sources,
then parsed into timestamped segments; consecutively duplicated cues
(from rolling auto-captions) are collapsed.
"""

import asyncio
import html
import json
import re
from typing import Any
from urllib.parse import urlparse

import httpx

from app.config import MAX_EXTRACTED_TEXT_CHARS
from app.errors import ApiError
from app.ssrf import fetch_public_bytes

_YOUTUBE_HOSTS = {
    "youtube.com",
    "www.youtube.com",
    "m.youtube.com",
    "music.youtube.com",
    "youtu.be",
    "youtube-nocookie.com",
    "www.youtube-nocookie.com",
}

_TIMESTAMP_RE = re.compile(r"(?:(\d+):)?([0-5]?\d):([0-5]\d)[.,](\d{3})")
_TAG_RE = re.compile(r"<[^>]+>")
_WHITESPACE_RE = re.compile(r"\s+")


def validate_youtube_url(raw_url: str) -> str:
    """Return the stripped URL, or raise invalid_youtube_url."""
    url = raw_url.strip()
    parsed = urlparse(url)
    if parsed.scheme not in ("http", "https") or not parsed.hostname:
        raise ApiError(422, "invalid_youtube_url", "only http(s) YouTube URLs are allowed")
    host = parsed.hostname.lower()
    if host not in _YOUTUBE_HOSTS:
        raise ApiError(422, "invalid_youtube_url", "URL is not a YouTube video URL")
    if host == "youtu.be" and not parsed.path.strip("/"):
        raise ApiError(422, "invalid_youtube_url", "YouTube URL is missing a video id")
    return url


def extract_info_with_ytdlp(url: str) -> dict[str, Any]:
    """Fetch video metadata (including caption tracks) via yt-dlp."""
    from yt_dlp import YoutubeDL

    options = {
        "quiet": True,
        "no_warnings": True,
        "skip_download": True,
        "noplaylist": True,
        "socket_timeout": 15,
    }
    with YoutubeDL(options) as yt:
        info = yt.extract_info(url, download=False)
    return info or {}


def _lang_matches(language: str, preferred: str) -> bool:
    pref = preferred.lower()
    lang = language.lower()
    return lang == pref or lang.startswith((f"{pref}-", f"{pref}_"))


def _pick_format(track: Any) -> tuple[str, dict[str, Any]] | None:
    """Prefer vtt, then srt, then json3 formats within one caption track."""
    if not isinstance(track, list):
        return None
    formats = [fmt for fmt in track if isinstance(fmt, dict) and fmt.get("url")]
    for ext in ("vtt", "srt", "json3"):
        for fmt in formats:
            if str(fmt.get("ext", "")).lower() == ext:
                return ext, fmt
    return None


def choose_caption_track(
    info: dict[str, Any], preferred_lang: str | None
) -> tuple[str, str, str, dict[str, Any]] | None:
    """Return (language, caption_type, format_ext, format) or None.

    Order: preferred language (manual, then auto), manual English, any
    manual, auto English, any auto. Language iteration is sorted for
    determinism.
    """
    manual = info.get("subtitles") or {}
    automatic = info.get("automatic_captions") or {}
    ordered: list[tuple[str, str]] = []

    def add(caption_type: str, tracks: dict[str, Any], predicate) -> None:
        for language in sorted(tracks):
            if predicate(language):
                ordered.append((caption_type, language))

    if preferred_lang:
        add("manual", manual, lambda lang: _lang_matches(lang, preferred_lang))
        add("automatic", automatic, lambda lang: _lang_matches(lang, preferred_lang))
    add("manual", manual, lambda lang: _lang_matches(lang, "en"))
    add("manual", manual, lambda _lang: True)
    add("automatic", automatic, lambda lang: _lang_matches(lang, "en"))
    add("automatic", automatic, lambda _lang: True)

    seen: set[tuple[str, str]] = set()
    for caption_type, language in ordered:
        if (caption_type, language) in seen:
            continue
        seen.add((caption_type, language))
        tracks = manual if caption_type == "manual" else automatic
        picked = _pick_format(tracks.get(language))
        if picked is not None:
            ext, fmt = picked
            return language, caption_type, ext, fmt
    return None


def _parse_timestamp(token: str) -> float | None:
    match = _TIMESTAMP_RE.search(token)
    if match is None:
        return None
    hours = int(match.group(1) or 0)
    minutes = int(match.group(2))
    seconds = int(match.group(3))
    millis = int(match.group(4))
    return hours * 3600 + minutes * 60 + seconds + millis / 1000.0


def _clean_cue_text(text: str) -> str:
    text = _TAG_RE.sub("", text)
    text = html.unescape(text)
    return _WHITESPACE_RE.sub(" ", text).strip()


def _finish_segments(raw_segments: list[list[Any]]) -> list[dict[str, Any]]:
    segments: list[dict[str, Any]] = []
    for start, end, text in raw_segments:
        if not text:
            continue
        if segments and segments[-1]["text"] == text:
            segments[-1]["end"] = round(end if end is not None else start, 3)
            continue
        segments.append(
            {
                "start": round(start, 3),
                "end": round(end, 3) if end is not None else None,
                "text": text,
            }
        )
    for index, segment in enumerate(segments):
        if segment["end"] is None:
            following = (
                segments[index + 1]["start"] if index + 1 < len(segments) else segment["start"]
            )
            segment["end"] = round(following, 3)
    return segments


def parse_vtt_or_srt(text: str) -> list[dict[str, Any]]:
    """Parse WebVTT/SRT cue timings + text into timestamped segments."""
    raw_segments: list[list[Any]] = []
    lines = text.splitlines()
    index = 0
    while index < len(lines):
        line = lines[index].strip()
        index += 1
        if not line or line == "WEBVTT" or line.startswith(("NOTE", "STYLE", "REGION")):
            # Skip NOTE/STYLE/REGION blocks (VTT) up to the next blank line.
            if line.startswith(("NOTE", "STYLE", "REGION")):
                while index < len(lines) and lines[index].strip():
                    index += 1
            continue
        if "-->" not in line:
            continue
        start_token, _, end_token = line.partition("-->")
        start = _parse_timestamp(start_token)
        end = _parse_timestamp(end_token)
        if start is None:
            continue
        cue_lines: list[str] = []
        while index < len(lines) and lines[index].strip():
            cue_lines.append(lines[index])
            index += 1
        cleaned = _clean_cue_text(" ".join(cue_lines))
        if cleaned:
            raw_segments.append([start, end, cleaned])
    return _finish_segments(raw_segments)


def parse_json3(text: str) -> list[dict[str, Any]]:
    """Parse yt-dlp's json3 caption format into timestamped segments."""
    try:
        data = json.loads(text)
    except (json.JSONDecodeError, ValueError):
        return []
    raw_segments: list[list[Any]] = []
    for event in data.get("events", []) if isinstance(data, dict) else []:
        if not isinstance(event, dict):
            continue
        parts = [str(seg.get("utf8", "")) for seg in event.get("segs", []) if isinstance(seg, dict)]
        cleaned = _clean_cue_text("".join(parts))
        if not cleaned:
            continue
        start = float(event.get("tStartMs", 0)) / 1000.0
        duration_ms = event.get("dDurationMs")
        end = start + float(duration_ms) / 1000.0 if duration_ms is not None else None
        raw_segments.append([start, end, cleaned])
    return _finish_segments(raw_segments)


def parse_captions(text: str, ext: str) -> list[dict[str, Any]]:
    if ext.lower() == "json3":
        return parse_json3(text)
    return parse_vtt_or_srt(text)


async def fetch_youtube_transcript(
    raw_url: str,
    preferred_lang: str | None = None,
    *,
    transport: httpx.AsyncBaseTransport | None = None,
) -> dict[str, Any]:
    """Return timestamped caption segments for a YouTube URL."""
    url = validate_youtube_url(raw_url)
    try:
        info = await asyncio.to_thread(extract_info_with_ytdlp, url)
    except ApiError:
        raise
    except Exception as exc:
        raise ApiError(
            502,
            "youtube_fetch_failed",
            "could not fetch information for this video",
        ) from exc
    if not isinstance(info, dict):
        raise ApiError(502, "youtube_fetch_failed", "could not fetch information for this video")

    chosen = choose_caption_track(info, preferred_lang)
    if chosen is None:
        raise ApiError(422, "no_captions", "this video has no captions available")
    language, caption_type, ext, fmt = chosen
    subtitle_url = str(fmt.get("url", ""))
    if not subtitle_url:
        raise ApiError(502, "youtube_fetch_failed", "caption track has no downloadable URL")

    fetched = await fetch_public_bytes(subtitle_url, transport=transport)
    caption_text = fetched.body.decode(fetched.encoding or "utf-8", errors="replace")
    segments = parse_captions(caption_text, ext)
    if not segments:
        raise ApiError(422, "no_captions", "this video has no captions available")
    full_text = "\n".join(segment["text"] for segment in segments)
    if len(full_text) > MAX_EXTRACTED_TEXT_CHARS:
        raise ApiError(413, "too_large", "caption text exceeds the extraction limit")
    return {
        "video_id": info.get("id"),
        "title": info.get("title"),
        "url": url,
        "language": language,
        "caption_type": caption_type,
        "segments": segments,
        "full_text": full_text,
    }
