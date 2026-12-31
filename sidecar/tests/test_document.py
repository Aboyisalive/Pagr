# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /extract/document across office/text formats."""

import io
import zipfile

import pytest
from fastapi.testclient import TestClient

from app import document as document_module
from tests.conftest import AUTH_HEADERS


def zip_bytes(entries: dict[str, str]) -> bytes:
    buffer = io.BytesIO()
    with zipfile.ZipFile(buffer, "w", zipfile.ZIP_DEFLATED) as archive:
        for name, content in entries.items():
            archive.writestr(name, content)
    return buffer.getvalue()


def post_document(client: TestClient, filename: str, data: bytes):
    return client.post(
        "/extract/document",
        files={"file": (filename, data, "application/octet-stream")},
        headers=AUTH_HEADERS,
    )


def extracted(client: TestClient, filename: str, data: bytes) -> str:
    response = post_document(client, filename, data)
    assert response.status_code == 200, response.text
    return response.json()["pages"][0]["text"]


def test_docx_paragraphs_tables_and_footnotes(client: TestClient) -> None:
    data = zip_bytes(
        {
            "word/document.xml": """<?xml version="1.0"?>
<w:document xmlns:w="urn:word"><w:body>
<w:p><w:r><w:t>Cell biology</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Organelle</w:t></w:r></w:p></w:tc>
<w:tc><w:p><w:r><w:t>Function</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
</w:body></w:document>""",
            "word/footnotes.xml": """<w:footnotes xmlns:w="urn:word">
<w:footnote><w:p><w:r><w:t>Source note</w:t></w:r></w:p></w:footnote>
</w:footnotes>""",
        }
    )
    text = extracted(client, "cells.docx", data)
    assert "Cell biology" in text
    assert "Organelle\tFunction" in text
    assert "Source note" in text


def test_odt_and_flat_odt(client: TestClient) -> None:
    content = """<office:document-content
 xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"
 xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0">
<office:body><office:text><text:h>Photosynthesis</text:h>
<text:p>Plants make glucose.</text:p></office:text></office:body>
</office:document-content>"""
    assert "Plants make glucose." in extracted(
        client, "plants.odt", zip_bytes({"content.xml": content, "mimetype": "x"})
    )
    assert "Photosynthesis" in extracted(client, "plants.fodt", content.encode())


@pytest.mark.parametrize(
    ("filename", "data", "expected"),
    [
        ("notes.md", b"# Cells\n\nMitochondria make ATP.", "Mitochondria"),
        ("notes.txt", "café cells".encode("utf-16"), "café"),
        ("notes.rtf", rb"{\rtf1\ansi Cells\par Mitochondria\'92s job}", "Mitochondria’s job"),
        (
            "page.html",
            (
                b"<html><head><title>x</title><script>bad()</script></head>"
                b"<body><h1>Cells</h1><p>ATP &amp; energy</p></body></html>"
            ),
            "ATP & energy",
        ),
        ("word.xml", b"<root><p>XML paragraph</p></root>", "XML paragraph"),
    ],
)
def test_text_formats(client: TestClient, filename: str, data: bytes, expected: str) -> None:
    assert expected in extracted(client, filename, data)


def test_epub_spine_order(client: TestClient) -> None:
    data = zip_bytes(
        {
            "mimetype": "application/epub+zip",
            "META-INF/container.xml": """<container><rootfiles>
<rootfile full-path="OEBPS/content.opf"/></rootfiles></container>""",
            "OEBPS/content.opf": """<package><manifest>
<item id="two" href="two.xhtml"/><item id="one" href="one.xhtml"/>
</manifest><spine><itemref idref="one"/><itemref idref="two"/></spine></package>""",
            "OEBPS/one.xhtml": "<html><body><p>First chapter</p></body></html>",
            "OEBPS/two.xhtml": "<html><body><p>Second chapter</p></body></html>",
        }
    )
    text = extracted(client, "book.epub", data)
    assert text.index("First chapter") < text.index("Second chapter")


def test_zip_bomb_and_xxe_rejected(client: TestClient) -> None:
    bomb = zip_bytes({"word/document.xml": "x" * 2_000_000})
    response = post_document(client, "bomb.docx", bomb)
    assert response.status_code == 413

    xxe = b"""<?xml version="1.0"?><!DOCTYPE root [<!ENTITY xxe SYSTEM "file:///etc/passwd">]>
<root><p>&xxe;</p></root>"""
    response = post_document(client, "evil.xml", xxe)
    assert response.status_code == 422
    assert response.json()["error"] == "invalid_document"


def test_unsupported_and_binary_text_rejected(client: TestClient) -> None:
    assert post_document(client, "program.exe", b"MZ").status_code == 422
    assert post_document(client, "notes.txt", b"hello\x00world").status_code == 422


def test_document_requires_secret(client: TestClient) -> None:
    response = client.post(
        "/extract/document", files={"file": ("notes.md", b"hello", "text/markdown")}
    )
    assert response.status_code == 401


def test_legacy_doc_uses_sandboxed_converter(
    client: TestClient, monkeypatch: pytest.MonkeyPatch
) -> None:
    monkeypatch.setattr(
        document_module,
        "_extract_with_libreoffice",
        lambda data, extension: f"converted {extension} {len(data)}",
    )
    assert extracted(client, "old.doc", b"\xd0\xcf\x11\xe0legacy") == "converted doc 10"


def test_format_lists_match_backend_and_web() -> None:
    import re
    from pathlib import Path

    root = Path(__file__).resolve().parents[2]
    go = (root / "backend/internal/httpapi/document.go").read_text()
    web = (root / "web/src/features/workspace/documentFormats.ts").read_text()
    go_exts = set(re.findall(r'"\.([a-z0-9]+)":', go))
    web_exts = set(re.findall(r'"\.([a-z0-9]+)"', web))
    assert go_exts == document_module.SUPPORTED_EXTENSIONS
    assert web_exts - {"pdf"} == document_module.SUPPORTED_EXTENSIONS


def test_utf16_xxe_and_epub_spine_repeat_rejected(client: TestClient) -> None:
    xxe = (
        '<?xml version="1.0"?><!DOCTYPE root [<!ENTITY x "boom">]>'
        "<root><p>&x;</p></root>"
    ).encode("utf-16")
    assert post_document(client, "evil.xml", xxe).status_code == 422

    chapter = "<html><body><p>" + ("cell " * 4000) + "</p></body></html>"
    refs = "".join('<itemref idref="one"/>' for _ in range(500))
    data = zip_bytes(
        {
            "META-INF/container.xml": '<container><rootfiles><rootfile full-path="content.opf"/></rootfiles></container>',
            "content.opf": f'<package><manifest><item id="one" href="one.xhtml"/></manifest><spine>{refs}</spine></package>',
            "one.xhtml": chapter,
        }
    )
    assert post_document(client, "repeat.epub", data).status_code == 413


def test_converter_service_rejects_oversize_payload(monkeypatch: pytest.MonkeyPatch) -> None:
    """The converter endpoint caps base64 payloads before decoding."""
    import base64

    from app import converter as converter_module

    monkeypatch.setattr(converter_module, "MAX_DOCUMENT_BYTES", 8)
    monkeypatch.setattr(converter_module, "_MAX_CONTENT_B64_CHARS", 12)
    with TestClient(converter_module.app) as converter_client:
        response = converter_client.post(
            "/convert",
            json={
                "filename": "old.doc",
                "content_b64": base64.b64encode(b"x" * 64).decode(),
            },
            headers=AUTH_HEADERS,
        )
    assert response.status_code == 413
