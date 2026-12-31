# SPDX-License-Identifier: AGPL-3.0-only
"""Safe text extraction for uploaded office/text documents.

Modern container formats (OOXML, ODF, EPUB, XPS) and plain-text formats
are parsed here with the standard library only: no macros, embedded
objects, external entities, or linked resources are ever executed or
fetched, and every archive/XML/text expansion is size-capped. Legacy
binary formats that have no safe pure-Python parser (Word 97-2003 .doc,
WordPerfect, Pages, ...) are converted by headless LibreOffice inside a
bubblewrap sandbox with no network, no environment/secrets, and no
filesystem access beyond the runtime and a private temp directory.
"""

import email
import email.policy
import io
import os
import posixpath
import re
import resource
import shutil
import stat
import subprocess
import tempfile
import threading
import urllib.parse
import zipfile
from html.parser import HTMLParser
from pathlib import Path
from typing import Any, ClassVar
from xml.etree import ElementTree

from app.config import MAX_EXTRACTED_TEXT_CHARS
from app.errors import ApiError

MAX_DOCUMENT_BYTES = 25 * 1024 * 1024
MAX_ZIP_ENTRIES = 2_000
MAX_UNCOMPRESSED_BYTES = 100 * 1024 * 1024
MAX_XML_BYTES = 50 * 1024 * 1024
MAX_TEXT_CHARS = MAX_EXTRACTED_TEXT_CHARS
# Converter timeout chain, innermost first: one LibreOffice conversion
# gets 90s; a request may additionally wait up to 60s for the single
# converter slot (two ingest workers, one converter); the sidecar's
# client timeout for the converter service must cover queue + run +
# transfer, and the Go client's extract budget (210s) covers that in
# turn. The old flat 120s at both the converter client and the Go
# client raced each other and retried conversions still in flight.
LIBREOFFICE_TIMEOUT_SECONDS = 90
CONVERTER_QUEUE_TIMEOUT_SECONDS = 60
CONVERTER_CLIENT_TIMEOUT_SECONDS = 180
# Cap on the converter service's JSON response: text at the extraction
# cap, worst-case JSON-escaped, plus envelope.
MAX_CONVERTER_RESPONSE_BYTES = 32 * 1024 * 1024
_LIBREOFFICE_SEMAPHORE = threading.BoundedSemaphore(1)

OOXML_EXTENSIONS = {"docx", "docm", "dotx", "dotm", "docb"}
ODF_EXTENSIONS = {"odt", "ott", "sxw", "stw"}
FLAT_XML_EXTENSIONS = {"fodt", "uot"}
TEXT_EXTENSIONS = {"md", "markdown", "mdown", "mkd", "txt", "text"}
HTML_EXTENSIONS = {"html", "htm", "xhtml", "oth"}
MHTML_EXTENSIONS = {"mhtml", "mht"}
EPUB_EXTENSIONS = {"epub"}
XPS_EXTENSIONS = {"xps", "oxps"}
# Legacy/binary writer formats converted by sandboxed LibreOffice.
LIBREOFFICE_EXTENSIONS = {
    "doc",
    "dot",
    "wps",
    "wpd",
    "lwp",
    "abw",
    "zabw",
    "hwp",
    "hwpx",
    "pages",
    "cwk",
    "vor",
}
SUPPORTED_EXTENSIONS = (
    OOXML_EXTENSIONS
    | ODF_EXTENSIONS
    | FLAT_XML_EXTENSIONS
    | TEXT_EXTENSIONS
    | HTML_EXTENSIONS
    | MHTML_EXTENSIONS
    | EPUB_EXTENSIONS
    | XPS_EXTENSIONS
    | LIBREOFFICE_EXTENSIONS
    | {"rtf", "xml"}
)


def _invalid(detail: str) -> ApiError:
    return ApiError(422, "invalid_document", detail)


def _clean_text(text: str) -> str:
    text = text.lstrip("\ufeff").replace("\r\n", "\n").replace("\r", "\n").replace("\x00", "")
    text = re.sub(r"[ \t]+\n", "\n", text)
    text = re.sub(r"\n{3,}", "\n\n", text)
    text = text.strip()
    if len(text) > MAX_TEXT_CHARS:
        raise ApiError(413, "too_large", "document text exceeds the extraction limit")
    if not text:
        raise ApiError(422, "empty_extraction", "no readable text was found in the document")
    return text


def _check_budget(parts: list[str]) -> None:
    if sum(len(part) for part in parts) > MAX_TEXT_CHARS:
        raise ApiError(413, "too_large", "document text exceeds the extraction limit")


def _decode_text(data: bytes) -> str:
    if data.startswith((b"\xff\xfe\x00\x00", b"\x00\x00\xfe\xff")):
        return data.decode("utf-32")
    if data.startswith((b"\xff\xfe", b"\xfe\xff")):
        return data.decode("utf-16")
    if b"\x00" in data:
        raise _invalid("file contains binary data")
    try:
        return data.decode("utf-8-sig")
    except UnicodeDecodeError:
        # Legacy Word/LibreOffice text exports are commonly Windows-1252.
        return data.decode("windows-1252")


def _open_zip(data: bytes) -> zipfile.ZipFile:
    try:
        archive = zipfile.ZipFile(io.BytesIO(data))
    except zipfile.BadZipFile as exc:
        raise _invalid("file is not a valid document archive") from exc
    infos = archive.infolist()
    if len(infos) > MAX_ZIP_ENTRIES:
        raise ApiError(413, "too_large", "document archive has too many entries")
    total = 0
    names: set[str] = set()
    for info in infos:
        if info.flag_bits & 0x1:
            raise _invalid("password-protected documents are not supported")
        if info.filename in names:
            raise _invalid("document archive has duplicate entries")
        names.add(info.filename)
        total += info.file_size
        if total > MAX_UNCOMPRESSED_BYTES:
            raise ApiError(413, "too_large", "document expands beyond the extraction limit")
        if info.compress_size and info.file_size / info.compress_size > 200:
            raise ApiError(413, "too_large", "document archive compression ratio is too high")
    return archive


def _read_zip_entry(archive: zipfile.ZipFile, name: str, *, limit: int = MAX_XML_BYTES) -> bytes:
    try:
        info = archive.getinfo(name)
    except KeyError as exc:
        raise _invalid(f"document is missing {name}") from exc
    if info.file_size > limit:
        raise ApiError(413, "too_large", "document part exceeds the extraction limit")
    try:
        with archive.open(info) as handle:
            data = handle.read(limit + 1)
    except (OSError, RuntimeError, zipfile.BadZipFile) as exc:
        raise _invalid("document archive could not be read") from exc
    if len(data) > limit:
        raise ApiError(413, "too_large", "document part exceeds the extraction limit")
    return data


def _parse_xml(data: bytes) -> ElementTree.Element:
    if len(data) > MAX_XML_BYTES:
        raise ApiError(413, "too_large", "document XML exceeds the extraction limit")
    # Decode first so UTF-16/32 documents cannot hide a DOCTYPE from a
    # raw-byte scan; DTDs/entities are never needed for text extraction.
    try:
        decoded = _decode_text(data)
    except Exception:  # noqa: BLE001 - decode probe only
        decoded = data.decode("utf-8", errors="ignore")
    lowered = decoded.lower()
    if "<!doctype" in lowered or "<!entity" in lowered:
        raise _invalid("document XML declarations are not supported")
    try:
        root = ElementTree.fromstring(data)
    except ElementTree.ParseError as exc:
        raise _invalid("document XML could not be parsed") from exc
    count = 0
    stack = [(root, 0)]
    while stack:
        node, depth = stack.pop()
        count += 1
        if count > 2_000_000 or depth > 200:
            raise ApiError(413, "too_large", "document XML is too complex")
        stack.extend((child, depth + 1) for child in node)
    return root


def _local(tag: str) -> str:
    return tag.rsplit("}", 1)[-1].rsplit(":", 1)[-1]


def _ooxml_paragraph(paragraph: ElementTree.Element) -> str:
    parts: list[str] = []
    for node in paragraph.iter():
        name = _local(node.tag)
        if name == "t" and node.text:
            parts.append(node.text)
        elif name == "tab":
            parts.append("\t")
        elif name in {"br", "cr"}:
            parts.append("\n")
        elif name == "noBreakHyphen":
            parts.append("-")
    return "".join(parts).strip()


def _ooxml_text(root: ElementTree.Element) -> str:
    lines: list[str] = []

    def walk(node: ElementTree.Element) -> None:
        name = _local(node.tag)
        if name == "tbl":
            for row in node:
                if _local(row.tag) != "tr":
                    continue
                cells = []
                for cell in row:
                    if _local(cell.tag) != "tc":
                        continue
                    cell_lines = [
                        _ooxml_paragraph(p) for p in cell.iter() if _local(p.tag) == "p"
                    ]
                    cells.append(" ".join(line for line in cell_lines if line))
                if any(cells):
                    lines.append("\t".join(cells))
            return
        if name == "p":
            line = _ooxml_paragraph(node)
            if line:
                lines.append(line)
            return
        for child in node:
            walk(child)

    walk(root)
    return "\n".join(lines)


def _extract_ooxml(data: bytes) -> str:
    archive = _open_zip(data)
    names = set(archive.namelist())
    if "word/document.xml" not in names:
        raise _invalid("file is not a Word document")
    parts = ["word/document.xml"]
    parts.extend(
        name
        for name in (
            "word/footnotes.xml",
            "word/endnotes.xml",
        )
        if name in names
    )
    parts.extend(
        sorted(
            name
            for name in names
            if re.fullmatch(r"word/(header|footer)\d+\.xml", name)
        )
    )
    texts: list[str] = []
    for part in parts:
        text = _ooxml_text(_parse_xml(_read_zip_entry(archive, part)))
        if text:
            texts.append(text)
            _check_budget(texts)
    return "\n\n".join(texts)


def _odf_text(root: ElementTree.Element) -> str:
    lines: list[str] = []

    def inline(node: ElementTree.Element) -> str:
        parts: list[str] = []
        if node.text:
            parts.append(node.text)
        for child in node:
            name = _local(child.tag)
            if name == "s":
                count = 1
                for key, value in child.attrib.items():
                    if _local(key) == "c":
                        count = min(int(value) if value.isdigit() else 1, 20)
                parts.append(" " * count)
            elif name == "tab":
                parts.append("\t")
            elif name == "line-break":
                parts.append("\n")
            elif name in {"note", "annotation"}:
                note = inline(child).strip()
                if note:
                    parts.append(f" ({note})")
            else:
                parts.append(inline(child))
            if child.tail:
                parts.append(child.tail)
        return "".join(parts)

    def walk(node: ElementTree.Element) -> None:
        name = _local(node.tag)
        if name == "table":
            for row in node.iter():
                if _local(row.tag) != "table-row":
                    continue
                cells = []
                for cell in row:
                    if _local(cell.tag) not in {"table-cell", "covered-table-cell"}:
                        continue
                    cell_lines = [
                        inline(p).strip()
                        for p in cell.iter()
                        if _local(p.tag) in {"p", "h"}
                    ]
                    cells.append(" ".join(line for line in cell_lines if line))
                if any(cells):
                    lines.append("\t".join(cells))
            return
        if name in {"p", "h"}:
            line = inline(node).strip()
            if line:
                lines.append(line)
                if len(lines) % 1000 == 0:
                    _check_budget(lines)
            return
        for child in node:
            # Metadata/styles contain text that is not document content.
            if _local(child.tag) not in {"meta", "styles", "automatic-styles", "font-face-decls"}:
                walk(child)

    body = next((node for node in root.iter() if _local(node.tag) == "body"), root)
    walk(body)
    return "\n".join(lines)


def _extract_odf(data: bytes) -> str:
    archive = _open_zip(data)
    return _odf_text(_parse_xml(_read_zip_entry(archive, "content.xml")))


class _HTMLTextParser(HTMLParser):
    BLOCKS: ClassVar[set[str]] = {
        "address", "article", "aside", "blockquote", "div", "figcaption",
        "figure", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header",
        "li", "main", "nav", "p", "pre", "section", "table", "tr",
    }

    def __init__(self) -> None:
        super().__init__(convert_charrefs=True)
        self.parts: list[str] = []
        self.skip_depth = 0

    def handle_starttag(self, tag: str, attrs: list[tuple[str, str | None]]) -> None:
        if tag in {"script", "style", "noscript", "svg", "head"}:
            self.skip_depth += 1
        elif not self.skip_depth and (tag in self.BLOCKS or tag == "br"):
            self.parts.append("\n")
        elif not self.skip_depth and tag in {"td", "th"}:
            self.parts.append("\t")

    def handle_endtag(self, tag: str) -> None:
        if tag in {"script", "style", "noscript", "svg", "head"} and self.skip_depth:
            self.skip_depth -= 1
        elif not self.skip_depth and tag in self.BLOCKS:
            self.parts.append("\n")

    def handle_data(self, data: str) -> None:
        if not self.skip_depth:
            self.parts.append(data)


def _html_text(data: bytes) -> str:
    parser = _HTMLTextParser()
    try:
        parser.feed(_decode_text(data))
        parser.close()
    except Exception as exc:  # HTMLParser is forgiving; this is a backstop.
        raise _invalid("HTML document could not be parsed") from exc
    lines = [re.sub(r"[ \t]+", " ", line).strip() for line in "".join(parser.parts).splitlines()]
    return "\n".join(line for line in lines if line)


def _extract_mhtml(data: bytes) -> str:
    try:
        message = email.message_from_bytes(data, policy=email.policy.default)
    except Exception as exc:
        raise _invalid("MHTML document could not be parsed") from exc
    texts: list[str] = []
    for part in message.walk():
        if part.get_content_maintype() != "text":
            continue
        payload = part.get_payload(decode=True)
        if not payload:
            continue
        if part.get_content_subtype() == "html":
            texts.append(_html_text(payload))
        elif part.get_content_subtype() == "plain":
            texts.append(_decode_text(payload))
    # MHTML usually carries both HTML and a plain fallback; prefer HTML.
    return max(texts, key=len) if texts else ""


def _extract_epub(data: bytes) -> str:
    archive = _open_zip(data)
    container = _parse_xml(_read_zip_entry(archive, "META-INF/container.xml"))
    rootfile = next(
        (node.attrib.get("full-path") for node in container.iter() if _local(node.tag) == "rootfile"),
        None,
    )
    if not rootfile:
        raise _invalid("EPUB is missing its package document")
    package = _parse_xml(_read_zip_entry(archive, rootfile))
    manifest: dict[str, str] = {}
    spine: list[str] = []
    for node in package.iter():
        if _local(node.tag) == "item" and node.attrib.get("id") and node.attrib.get("href"):
            manifest[node.attrib["id"]] = node.attrib["href"]
        elif _local(node.tag) == "itemref" and node.attrib.get("idref"):
            spine.append(node.attrib["idref"])
    if len(spine) > 2_000:
        raise ApiError(413, "too_large", "EPUB has too many chapters")
    base = posixpath.dirname(rootfile)
    names = set(archive.namelist())
    texts: list[str] = []
    for item_id in spine:
        href = manifest.get(item_id)
        if not href:
            continue
        path = posixpath.normpath(posixpath.join(base, urllib.parse.unquote(href.split("#", 1)[0])))
        if path.startswith("../") or path not in names:
            continue
        text = _html_text(_read_zip_entry(archive, path))
        if text:
            texts.append(text)
            _check_budget(texts)
    return "\n\n".join(texts)


def _extract_xps(data: bytes) -> str:
    archive = _open_zip(data)
    pages = sorted(
        (name for name in archive.namelist() if name.lower().endswith(".fpage")),
        key=lambda name: [int(part) if part.isdigit() else part for part in re.split(r"(\d+)", name)],
    )
    if not pages:
        raise _invalid("file is not an XPS document")
    page_texts: list[str] = []
    for page in pages:
        root = _parse_xml(_read_zip_entry(archive, page))
        lines: list[str] = []
        last_y: float | None = None
        for node in root.iter():
            if _local(node.tag) != "Glyphs":
                continue
            text = node.attrib.get("UnicodeString", "").strip()
            if not text:
                continue
            try:
                y = float(node.attrib.get("OriginY", "0"))
            except ValueError:
                y = 0
            if last_y is None or abs(y - last_y) > 2:
                lines.append(text)
            else:
                lines[-1] = f"{lines[-1]} {text}"
            last_y = y
        if lines:
            page_texts.append("\n".join(lines))
            _check_budget(page_texts)
    return "\n\n".join(page_texts)


_RTF_SKIP_DESTINATIONS = {
    "fonttbl", "colortbl", "stylesheet", "info", "pict", "object",
    "objdata", "header", "footer", "footnote", "annotation", "field",
    "fldinst", "datafield", "themedata", "colorschememapping",
    "latentstyles", "listtable", "listoverridetable", "rsidtbl",
    "generator", "filetbl", "revtbl", "bkmkstart", "bkmkend",
}


def _extract_rtf(data: bytes) -> str:
    text = _decode_text(data)
    if not text.lstrip().startswith(r"{\rtf"):
        raise _invalid("file is not an RTF document")
    out: list[str] = []
    stack: list[bool] = []
    skipping = False
    ignore_next_group = False
    unicode_fallback_chars = 1
    skip_fallback = 0
    i = 0
    control = re.compile(r"\\([a-zA-Z]+)(-?\d+)? ?|\\(.)", re.DOTALL)
    while i < len(text):
        char = text[i]
        if char == "{":
            stack.append(skipping)
            if ignore_next_group:
                skipping = True
                ignore_next_group = False
            i += 1
        elif char == "}":
            skipping = stack.pop() if stack else False
            i += 1
        elif char == "\\":
            match = control.match(text, i)
            if not match:
                i += 1
                continue
            word, arg, symbol = match.groups()
            i = match.end()
            if symbol == "*":
                ignore_next_group = True
                continue
            if symbol:
                if not skipping:
                    if symbol in "\\{}":
                        out.append(symbol)
                    elif symbol == "~":
                        out.append("\u00a0")
                    elif symbol == "-":
                        out.append("\u00ad")
                    elif symbol == "_":
                        out.append("-")
                    elif symbol == "'":
                        hex_value = text[i:i + 2]
                        if re.fullmatch(r"[0-9a-fA-F]{2}", hex_value):
                            out.append(bytes([int(hex_value, 16)]).decode("windows-1252"))
                            i += 2
                elif symbol == "'":
                    i += 2
                continue
            if word in _RTF_SKIP_DESTINATIONS:
                skipping = True
                continue
            if skipping:
                continue
            if word in {"par", "sect", "line"}:
                out.append("\n")
            elif word == "tab" or word == "cell":
                out.append("\t")
            elif word == "row":
                out.append("\n")
            elif word == "uc":
                unicode_fallback_chars = max(0, min(int(arg or "1"), 10))
            elif word == "u" and arg is not None:
                codepoint = int(arg)
                if codepoint < 0:
                    codepoint += 65536
                if 0 <= codepoint <= 0x10FFFF:
                    out.append(chr(codepoint))
                skip_fallback = unicode_fallback_chars
        elif char in "\r\n":
            i += 1
        else:
            if not skipping:
                if skip_fallback:
                    skip_fallback -= 1
                else:
                    out.append(char)
            i += 1
        if len(out) > MAX_TEXT_CHARS:
            raise ApiError(413, "too_large", "document text exceeds the extraction limit")
    return "".join(out)


def _generic_xml_text(root: ElementTree.Element) -> str:
    if any(_local(node.tag) == "p" for node in root.iter()) and any(
        _local(node.tag) == "t" for node in root.iter()
    ):
        return _ooxml_text(root)
    lines: list[str] = []
    blocks = {"p", "h", "heading", "title", "div", "li", "row", "tr", "paragraph", "section"}

    def walk(node: ElementTree.Element) -> None:
        if _local(node.tag) in blocks:
            line = " ".join("".join(node.itertext()).split())
            if line:
                lines.append(line)
            return
        for child in node:
            walk(child)

    walk(root)
    if not lines:
        lines = [" ".join("".join(root.itertext()).split())]
    return "\n".join(line for line in lines if line)


def _libreoffice_limits() -> None:
    resource.setrlimit(resource.RLIMIT_CPU, (60, 60))
    resource.setrlimit(resource.RLIMIT_FSIZE, (50 * 1024 * 1024, 50 * 1024 * 1024))
    resource.setrlimit(resource.RLIMIT_NOFILE, (256, 256))
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    resource.setrlimit(resource.RLIMIT_AS, (4 * 1024**3, 4 * 1024**3))
    resource.setrlimit(resource.RLIMIT_NPROC, (128, 128))


def _extract_with_libreoffice(data: bytes, extension: str) -> str:
    soffice = shutil.which("soffice") or shutil.which("libreoffice")
    bwrap = shutil.which("bwrap")
    if not soffice or not bwrap:
        raise ApiError(
            503,
            "converter_unavailable",
            f".{extension} documents need the LibreOffice converter, which is unavailable",
        )
    with tempfile.TemporaryDirectory(prefix="pagr-document-") as tmp:
        work = Path(tmp)
        (work / "out").mkdir()
        (work / "profile" / "user").mkdir(parents=True)
        # Very-high macro security in the throwaway profile as well as the
        # conversion sandbox below; macros are never needed for text.
        (work / "profile" / "user" / "registrymodifications.xcu").write_text(
            """<?xml version="1.0" encoding="UTF-8"?>
<oor:items xmlns:oor="http://openoffice.org/2001/registry"
 xmlns:xs="http://www.w3.org/2001/XMLSchema">
 <item oor:path="/org.openoffice.Office.Common/Security/Scripting">
  <prop oor:name="MacroSecurityLevel" oor:op="fuse"><value>3</value></prop>
  <prop oor:name="DisableMacroExecution" oor:op="fuse"><value>true</value></prop>
 </item>
</oor:items>
""",
            encoding="utf-8",
        )
        source = work / f"input.{extension}"
        source.write_bytes(data)
        command = [
            bwrap,
            "--unshare-all",
            "--die-with-parent",
            "--new-session",
            "--clearenv",
            "--setenv", "HOME", "/work",
            "--setenv", "TMPDIR", "/work",
            "--setenv", "PATH", "/usr/bin:/bin",
            "--setenv", "LANG", "C.UTF-8",
            "--ro-bind", "/usr", "/usr",
            "--ro-bind", "/etc", "/etc",
            "--symlink", "usr/lib", "/lib",
            "--symlink", "usr/lib64", "/lib64",
            "--symlink", "usr/bin", "/bin",
            "--symlink", "usr/sbin", "/sbin",
            # No proc/devpts mounts: Docker's default profile denies
            # them to unprivileged bwrap. A tmpfs /proc plus the few
            # device nodes LibreOffice needs is enough.
            # Fake minimal /proc: LibreOffice needs /proc/self/exe to
            # locate its install, but a real proc bind would expose the
            # sidecar process (and its secret) to the sandbox.
            "--tmpfs", "/proc",
            "--ro-bind", "/proc/cpuinfo", "/proc/cpuinfo",
            "--ro-bind", "/proc/meminfo", "/proc/meminfo",
            "--ro-bind", "/proc/version", "/proc/version",
            "--ro-bind", "/proc/uptime", "/proc/uptime",
            "--ro-bind", "/proc/stat", "/proc/stat",
            "--dir", "/proc/self",
            "--symlink", "/usr/lib/libreoffice/program/soffice.bin", "/proc/self/exe",
            "--tmpfs", "/dev",
            "--dev-bind", "/dev/null", "/dev/null",
            "--dev-bind", "/dev/zero", "/dev/zero",
            "--dev-bind", "/dev/urandom", "/dev/urandom",
            "--dev-bind", "/dev/random", "/dev/random",
            "--size", str(64 * 1024 * 1024), "--tmpfs", "/tmp",
            "--bind", str(work), "/work",
            "--chdir", "/work",
            soffice,
            "--headless",
            "--norestore",
            "--nologo",
            "--nodefault",
            "--nolockcheck",
            "-env:UserInstallation=file:///work/profile",
            "--convert-to",
            "txt:Text (encoded):UTF8",
            "--outdir",
            "/work/out",
            f"/work/input.{extension}",
        ]
        try:
            result = subprocess.run(
                command,
                capture_output=True,
                timeout=LIBREOFFICE_TIMEOUT_SECONDS,
                check=False,
                preexec_fn=_libreoffice_limits,
            )
        except subprocess.TimeoutExpired as exc:
            raise ApiError(422, "invalid_document", "document conversion timed out") from exc
        if result.returncode != 0:
            raise _invalid("document could not be converted (it may be damaged or protected)")
        # O_NOFOLLOW on both the directory and file: a symlink planted
        # inside the sandbox must never redirect this read to host files
        # (e.g. /proc/self/environ with the sidecar secret).
        try:
            out_fd = os.open(work / "out", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
            try:
                file_fd = os.open("input.txt", os.O_RDONLY | os.O_NOFOLLOW, dir_fd=out_fd)
            finally:
                os.close(out_fd)
        except OSError as exc:
            raise _invalid("document could not be converted (it may be damaged or protected)") from exc
        with os.fdopen(file_fd, "rb") as handle:
            if not stat.S_ISREG(os.fstat(handle.fileno()).st_mode):
                raise _invalid("document conversion produced no text file")
            converted = handle.read(20 * 1024 * 1024 + 1)
        if len(converted) > 20 * 1024 * 1024:
            raise ApiError(413, "too_large", "document text exceeds the extraction limit")
        return converted.decode("utf-8", errors="replace")


def _convert_via_service(converter_url: str, filename: str, data: bytes) -> str:
    import base64
    import json
    import urllib.error
    import urllib.request

    payload = json.dumps(
        {"filename": filename, "content_b64": base64.b64encode(data).decode()}
    ).encode()
    request = urllib.request.Request(
        converter_url + "/convert",
        data=payload,
        headers={
            "Content-Type": "application/json",
            "X-Pagr-Sidecar-Secret": os.environ.get("PAGR_SIDECAR_SECRET", ""),
        },
        method="POST",
    )
    try:
        with urllib.request.urlopen(
            request, timeout=CONVERTER_CLIENT_TIMEOUT_SECONDS
        ) as response:
            body = response.read(MAX_CONVERTER_RESPONSE_BYTES + 1)
        if len(body) > MAX_CONVERTER_RESPONSE_BYTES:
            raise ApiError(413, "too_large", "document text exceeds the extraction limit")
        text = str(json.loads(body)["text"])
        if len(text) > MAX_TEXT_CHARS:
            raise ApiError(413, "too_large", "document text exceeds the extraction limit")
        return text
    except urllib.error.HTTPError as exc:
        if exc.code == 413:
            raise ApiError(413, "too_large", "document text exceeds the extraction limit") from exc
        if exc.code in (400, 422):
            raise _invalid(
                "document could not be converted (it may be damaged or protected)"
            ) from exc
        raise ApiError(503, "converter_unavailable", "document converter unavailable") from exc
    except OSError as exc:
        raise ApiError(503, "converter_unavailable", "document converter unavailable") from exc


def extract_document_text(filename: str, data: bytes) -> dict[str, Any]:
    """Extract one pseudo-page of text from an uploaded document."""
    if not data:
        raise _invalid("empty file")
    if len(data) > MAX_DOCUMENT_BYTES:
        raise ApiError(413, "too_large", "document exceeds the maximum size")
    extension = Path(filename).suffix.lower().lstrip(".")
    if extension not in SUPPORTED_EXTENSIONS:
        raise ApiError(422, "unsupported_document", f".{extension or 'unknown'} files are not supported")
    try:
        if extension in OOXML_EXTENSIONS:
            text = _extract_ooxml(data)
        elif extension in ODF_EXTENSIONS:
            text = _extract_odf(data)
        elif extension in FLAT_XML_EXTENSIONS:
            text = _odf_text(_parse_xml(data))
        elif extension in TEXT_EXTENSIONS:
            text = _decode_text(data)
        elif extension in HTML_EXTENSIONS:
            text = _html_text(data)
        elif extension in MHTML_EXTENSIONS:
            text = _extract_mhtml(data)
        elif extension in EPUB_EXTENSIONS:
            text = _extract_epub(data)
        elif extension in XPS_EXTENSIONS:
            text = _extract_xps(data)
        elif extension == "rtf":
            text = _extract_rtf(data)
        elif extension == "xml":
            text = _generic_xml_text(_parse_xml(data))
        else:
            # Pre-validate container formats so archive bombs cannot
            # bypass the pure-Python caps via a LibreOffice extension.
            if extension in {"hwpx", "pages"}:
                _open_zip(data)
            if extension == "zabw" and len(data) >= 4:
                import struct

                if struct.unpack("<I", data[-4:])[0] > MAX_UNCOMPRESSED_BYTES:
                    raise ApiError(413, "too_large", "document expands beyond the extraction limit")
            converter_url = os.environ.get("PAGR_CONVERTER_URL", "").rstrip("/")
            if converter_url:
                text = _convert_via_service(converter_url, filename, data)
            else:
                # Bounded queue wait: if the single converter slot is
                # busy past the budget, fail retryable instead of
                # blocking an extraction thread until the Go client
                # times out and retries on top of us.
                if not _LIBREOFFICE_SEMAPHORE.acquire(
                    timeout=CONVERTER_QUEUE_TIMEOUT_SECONDS
                ):
                    raise ApiError(
                        503,
                        "converter_unavailable",
                        "document converter is busy; try again later",
                    )
                try:
                    text = _extract_with_libreoffice(data, extension)
                finally:
                    _LIBREOFFICE_SEMAPHORE.release()
    except ApiError:
        raise
    except Exception as exc:
        raise _invalid("document could not be read (it may be damaged or password-protected)") from exc
    cleaned = _clean_text(text)
    return {"pages": [{"page": 1, "text": cleaned}], "page_count": 1}
