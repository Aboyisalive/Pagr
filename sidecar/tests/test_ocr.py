# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /ocr (Phase 1A). Fixtures are generated with PyMuPDF.

Real-OCR tests need the tesseract binary (installed in CI and in the
sidecar image); they skip with a reason where it is absent. The
flag/auth/cap tests run everywhere.
"""

import shutil

import pymupdf
import pytest
from fastapi.testclient import TestClient

from app import ocr as ocr_module
from tests.conftest import AUTH_HEADERS

requires_tesseract = pytest.mark.skipif(
    shutil.which("tesseract") is None, reason="tesseract binary not installed"
)

PAGE_TEXT = (
    "Photosynthesis converts sunlight water and carbon dioxide "
    "into glucose and oxygen in green plants"
)


def render_text_png(text: str) -> bytes:
    document = pymupdf.open()
    page = document.new_page(width=1240, height=1754)
    # insert_textbox wraps; plain insert_text would run off the page.
    page.insert_textbox(pymupdf.Rect(90, 90, 1150, 900), text, fontsize=42)
    png = page.get_pixmap().tobytes("png")
    document.close()
    return png


def make_scanned_pdf_bytes(page_texts: list[str]) -> bytes:
    """Image-only PDF: each page is a rendered picture of text."""
    document = pymupdf.open()
    for text in page_texts:
        page = document.new_page(width=1240, height=1754)
        page.insert_image(page.rect, stream=render_text_png(text))
    data = document.tobytes()
    document.close()
    return data


def post_ocr(client: TestClient, filename: str, data: bytes):
    return client.post(
        "/ocr",
        files={"file": (filename, data, "application/octet-stream")},
        headers=AUTH_HEADERS,
    )


@pytest.fixture()
def ocr_on(monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setenv("PAGR_FEATURE_OCR_ENABLED", "true")


def test_ocr_disabled_by_default(client: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.delenv("PAGR_FEATURE_OCR_ENABLED", raising=False)
    response = post_ocr(client, "scan.pdf", make_scanned_pdf_bytes([PAGE_TEXT]))
    assert response.status_code == 503
    assert response.json()["error"] == "feature_disabled"


def test_ocr_requires_secret(client: TestClient, ocr_on: None) -> None:
    response = client.post(
        "/ocr", files={"file": ("scan.pdf", make_scanned_pdf_bytes([PAGE_TEXT]))}
    )
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"


def test_ocr_invalid_file_rejected(client: TestClient, ocr_on: None) -> None:
    response = post_ocr(client, "x.bin", b"this is neither a pdf nor an image")
    assert response.status_code == 422
    assert response.json()["error"] == "invalid_image"


def test_ocr_page_cap(client: TestClient, ocr_on: None, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(ocr_module, "MAX_OCR_PAGES", 1)
    response = post_ocr(client, "scan.pdf", make_scanned_pdf_bytes([PAGE_TEXT, PAGE_TEXT]))
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"


def test_ocr_size_cap(client: TestClient, ocr_on: None, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(ocr_module, "MAX_OCR_BYTES", 10)
    response = post_ocr(client, "scan.pdf", make_scanned_pdf_bytes([PAGE_TEXT]))
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"


@requires_tesseract
def test_ocr_image_returns_text_confidence_and_words(client: TestClient, ocr_on: None) -> None:
    response = post_ocr(client, "page.png", render_text_png(PAGE_TEXT))
    assert response.status_code == 200, response.text
    body = response.json()
    assert body["engine"] == "tesseract"
    assert body["page_count"] == 1
    page = body["pages"][0]
    assert page["page"] == 1
    assert "Photosynthesis" in page["text"]
    assert page["confidence"] is not None and page["confidence"] > 50
    assert body["mean_confidence"] is not None
    assert page["words"], "word regions must be returned for 1B review"
    word = page["words"][0]
    assert word["text"] and len(word["bbox"]) == 4 and word["confidence"] >= 0


@requires_tesseract
def test_ocr_scanned_pdf_preserves_page_numbers(client: TestClient, ocr_on: None) -> None:
    data = make_scanned_pdf_bytes(
        [PAGE_TEXT, "Mitochondria generate most chemical energy stored in ATP molecules"]
    )
    response = post_ocr(client, "scan.pdf", data)
    assert response.status_code == 200, response.text
    body = response.json()
    assert body["page_count"] == 2
    assert [page["page"] for page in body["pages"]] == [1, 2]
    assert "Photosynthesis" in body["pages"][0]["text"]
    assert "Mitochondria" in body["pages"][1]["text"]


@requires_tesseract
def test_ocr_blank_image_fails_visibly(client: TestClient, ocr_on: None) -> None:
    document = pymupdf.open()
    page = document.new_page(width=800, height=1000)
    blank_png = page.get_pixmap().tobytes("png")
    document.close()
    response = post_ocr(client, "blank.png", blank_png)
    assert response.status_code == 422
    assert response.json()["error"] == "ocr_no_text"
