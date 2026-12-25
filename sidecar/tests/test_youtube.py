# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /extract/youtube and the caption parsers.

yt-dlp and the network are both mocked: extract_info_with_ytdlp is replaced
with a fake returning canned track metadata, and the caption-file download
goes through an httpx.MockTransport with a fake DNS resolver. No test hits
YouTube or any other real host.
"""

import socket

import httpx
import pytest
from fastapi.testclient import TestClient

import app.main as main_module
from app import ssrf, youtube
from tests.conftest import AUTH_HEADERS

PUBLIC_IP = "93.184.216.34"

SAMPLE_VTT = """WEBVTT

NOTE this comment block
should be skipped entirely

1
00:00:00.000 --> 00:00:01.500
<c>Hello</c> brave new
world

00:00:02.000 --> 00:00:03.250
Second line here

00:00:04.000 --> 00:00:05.000
Second line here
"""

SAMPLE_SRT = """1
00:00:00,000 --> 00:00:01,250
First subtitle line

2
00:00:02,000 --> 00:00:03,000
Second subtitle line
"""

SAMPLE_JSON3 = (
    '{"events": ['
    '{"tStartMs": 0, "dDurationMs": 1500, "segs": [{"utf8": "Hello "}, {"utf8": "json3"}]},'
    '{"tStartMs": 2000, "dDurationMs": 1000, "segs": [{"utf8": "second event"}]}'
    "]}"
)


@pytest.fixture(autouse=True)
def clear_transport():
    yield
    main_module.app.state.http_transport = None


def install_caption_server(monkeypatch, info: dict, bodies_by_path: dict[str, str]) -> None:
    def fake_extract_info(_url: str) -> dict:
        return info

    def fake_resolve(host: str, port: int) -> list[str]:
        if host != "example.com":
            raise socket.gaierror(f"no such host {host}")
        return [PUBLIC_IP]

    def handler(request: httpx.Request) -> httpx.Response:
        body = bodies_by_path.get(request.url.path, SAMPLE_VTT)
        return httpx.Response(200, text=body)

    monkeypatch.setattr(youtube, "extract_info_with_ytdlp", fake_extract_info)
    monkeypatch.setattr(ssrf, "_default_resolve", fake_resolve)
    main_module.app.state.http_transport = httpx.MockTransport(handler)


def track(url: str, ext: str = "vtt") -> list[dict]:
    return [{"ext": ext, "url": url}]


def make_info(manual=None, automatic=None) -> dict:
    return {
        "id": "dQw4w9WgXcQ",
        "title": "Test Video",
        "subtitles": manual or {},
        "automatic_captions": automatic or {},
    }


def post_youtube(client: TestClient, payload: dict):
    return client.post("/extract/youtube", json=payload, headers=AUTH_HEADERS)


def test_manual_captions_preferred(client: TestClient, monkeypatch) -> None:
    info = make_info(
        manual={"en": track("https://example.com/caps/manual-en.vtt")},
        automatic={"en": track("https://example.com/caps/auto-en.vtt")},
    )
    bodies = {
        "/caps/manual-en.vtt": SAMPLE_VTT,
        "/caps/auto-en.vtt": SAMPLE_VTT.replace("Hello", "Automatic"),
    }
    install_caption_server(monkeypatch, info, bodies)

    response = post_youtube(client, {"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ"})

    assert response.status_code == 200
    body = response.json()
    assert body["caption_type"] == "manual"
    assert body["language"] == "en"
    assert body["video_id"] == "dQw4w9WgXcQ"
    assert body["segments"][0]["text"] == "Hello brave new world"
    assert body["segments"][0]["start"] == 0.0
    assert body["segments"][0]["end"] == 1.5


def test_auto_captions_fallback(client: TestClient, monkeypatch) -> None:
    info = make_info(automatic={"es": track("https://example.com/caps/auto-es.vtt")})
    install_caption_server(monkeypatch, info, {})

    response = post_youtube(client, {"url": "https://youtu.be/dQw4w9WgXcQ"})

    assert response.status_code == 200
    assert response.json()["caption_type"] == "automatic"
    assert response.json()["language"] == "es"


def test_preferred_language_selected(client: TestClient, monkeypatch) -> None:
    info = make_info(
        manual={
            "en": track("https://example.com/caps/en.vtt"),
            "es": track("https://example.com/caps/es.vtt"),
        }
    )
    bodies = {
        "/caps/en.vtt": SAMPLE_VTT,
        "/caps/es.vtt": SAMPLE_VTT.replace("Hello", "Hola"),
    }
    install_caption_server(monkeypatch, info, bodies)

    response = post_youtube(
        client, {"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ", "lang": "es"}
    )

    assert response.status_code == 200
    assert response.json()["language"] == "es"
    assert response.json()["segments"][0]["text"].startswith("Hola")


def test_no_captions(client: TestClient, monkeypatch) -> None:
    install_caption_server(monkeypatch, make_info(), {})

    response = post_youtube(client, {"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ"})

    assert response.status_code == 422
    assert response.json()["error"] == "no_captions"


def test_invalid_youtube_url(client: TestClient, monkeypatch) -> None:
    def exploding_extract(_url: str) -> dict:
        raise AssertionError("yt-dlp must not be called for non-YouTube hosts")

    monkeypatch.setattr(youtube, "extract_info_with_ytdlp", exploding_extract)

    for bad_url in ("https://vimeo.com/12345", "ftp://youtube.com/watch?v=x", "https://youtu.be/"):
        response = post_youtube(client, {"url": bad_url})
        assert response.status_code == 422, bad_url
        assert response.json()["error"] == "invalid_youtube_url"


def test_ytdlp_failure_is_generic_502(client: TestClient, monkeypatch) -> None:
    def failing_extract(_url: str) -> dict:
        raise RuntimeError("secret internal path /home/col/boom")

    monkeypatch.setattr(youtube, "extract_info_with_ytdlp", failing_extract)

    response = post_youtube(client, {"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ"})

    assert response.status_code == 502
    assert response.json()["error"] == "youtube_fetch_failed"
    assert "boom" not in response.json()["detail"]


def test_youtube_requires_secret(client: TestClient) -> None:
    response = client.post(
        "/extract/youtube", json={"url": "https://www.youtube.com/watch?v=dQw4w9WgXcQ"}
    )
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"


def test_parse_vtt_skips_notes_and_dedupes() -> None:
    segments = youtube.parse_captions(SAMPLE_VTT, "vtt")
    assert segments == [
        {"start": 0.0, "end": 1.5, "text": "Hello brave new world"},
        {"start": 2.0, "end": 5.0, "text": "Second line here"},
    ]


def test_parse_srt() -> None:
    segments = youtube.parse_captions(SAMPLE_SRT, "srt")
    assert segments == [
        {"start": 0.0, "end": 1.25, "text": "First subtitle line"},
        {"start": 2.0, "end": 3.0, "text": "Second subtitle line"},
    ]


def test_parse_json3() -> None:
    segments = youtube.parse_captions(SAMPLE_JSON3, "json3")
    assert segments == [
        {"start": 0.0, "end": 1.5, "text": "Hello json3"},
        {"start": 2.0, "end": 3.0, "text": "second event"},
    ]
