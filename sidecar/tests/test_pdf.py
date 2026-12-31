# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /extract/pdf. Fixture PDFs are generated with PyMuPDF."""

import pymupdf
import pytest
from fastapi.testclient import TestClient

from app import extract as extract_module
from tests.conftest import AUTH_HEADERS

LONG_TEXT = (
    "Photosynthesis is the process by which green plants convert sunlight, "
    "water and carbon dioxide into oxygen and glucose. " * 4
)


def make_pdf_bytes(page_texts: list[str]) -> bytes:
    document = pymupdf.open()
    for text in page_texts:
        page = document.new_page()
        page.insert_text((72, 72), text)
    data = document.tobytes()
    document.close()
    return data


def post_pdf(client: TestClient, data: bytes):
    return client.post(
        "/extract/pdf",
        files={"file": ("sample.pdf", data, "application/pdf")},
        headers=AUTH_HEADERS,
    )


def test_extract_pdf_returns_pages(client: TestClient) -> None:
    response = post_pdf(client, make_pdf_bytes([LONG_TEXT, LONG_TEXT]))

    assert response.status_code == 200
    body = response.json()
    assert body["page_count"] == 2
    assert [page["page"] for page in body["pages"]] == [1, 2]
    assert "Photosynthesis" in body["pages"][0]["text"]
    assert "Photosynthesis" in body["pages"][1]["text"]


def test_extract_pdf_requires_secret(client: TestClient) -> None:
    data = make_pdf_bytes([LONG_TEXT])
    response = client.post("/extract/pdf", files={"file": ("sample.pdf", data, "application/pdf")})
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"


def test_scanned_pdf_rejected(client: TestClient) -> None:
    # A blank page stands in for a scanned image-only page: no text layer.
    response = post_pdf(client, make_pdf_bytes([""]))
    assert response.status_code == 422
    assert response.json()["error"] == "scanned_pdf_unsupported"


def test_near_zero_text_pdf_rejected(client: TestClient) -> None:
    response = post_pdf(client, make_pdf_bytes(["hi"]))
    assert response.status_code == 422
    assert response.json()["error"] == "scanned_pdf_unsupported"


def test_invalid_pdf_rejected(client: TestClient) -> None:
    response = post_pdf(client, b"this is not a pdf at all")
    assert response.status_code == 422
    assert response.json()["error"] == "invalid_pdf"


def test_pdf_size_cap(client: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(extract_module, "MAX_PDF_BYTES", 10)
    response = post_pdf(client, make_pdf_bytes([LONG_TEXT]))
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"


def test_pdf_extracted_text_cap(client: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(extract_module, "MAX_EXTRACTED_TEXT_CHARS", 10)
    response = post_pdf(client, make_pdf_bytes([LONG_TEXT]))
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"


def test_pdf_page_cap(client: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    monkeypatch.setattr(extract_module, "MAX_PDF_PAGES", 1)
    response = post_pdf(client, make_pdf_bytes([LONG_TEXT, LONG_TEXT]))
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"
