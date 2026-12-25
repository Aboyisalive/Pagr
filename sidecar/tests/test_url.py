# SPDX-License-Identifier: AGPL-3.0-only
"""Tests for POST /extract/url, including SSRF defences.

No real network: DNS is faked via app.ssrf._default_resolve and HTTP via an
httpx.MockTransport stored on app.state.http_transport. The fake resolver
returns public IPs for "example.com" so pinning can be asserted: requests
must go to the validated IP with the original Host header/SNI.
"""

import asyncio
import socket
import time

import httpx
import pytest
from fastapi.testclient import TestClient

import app.main as main_module
from app import ssrf
from app.errors import ApiError
from tests.conftest import AUTH_HEADERS

PUBLIC_IP = "93.184.216.34"

ARTICLE_HTML = (
    "<html><head><title>Example Article</title></head><body>"
    "<nav>navigation menu noise</nav><article>"
    "<h1>Main Story</h1>"
    f"<p>{'This paragraph is the main article body text used for extraction tests. ' * 8}</p>"
    f"<p>{'A second paragraph adds more substantial body text for the extractor. ' * 8}</p>"
    "</article><footer>footer noise</footer></body></html>"
)


def fake_resolver(mapping: dict[str, list[str]]):
    def resolve(host: str, port: int) -> list[str]:
        if host not in mapping:
            raise socket.gaierror(f"no such host {host}")
        return mapping[host]

    return resolve


def install_transport(
    monkeypatch: pytest.MonkeyPatch, handler, mapping: dict[str, list[str]]
) -> None:
    monkeypatch.setattr(ssrf, "_default_resolve", fake_resolver(mapping))
    main_module.app.state.http_transport = httpx.MockTransport(handler)


@pytest.fixture(autouse=True)
def clear_transport():
    yield
    main_module.app.state.http_transport = None


def post_url(client: TestClient, url: str):
    return client.post("/extract/url", json={"url": url}, headers=AUTH_HEADERS)


def test_extract_url_success_and_ip_pinning(client: TestClient, monkeypatch) -> None:
    seen: dict[str, object] = {}

    def handler(request: httpx.Request) -> httpx.Response:
        seen["url_host"] = request.url.host
        seen["host_header"] = request.headers.get("host")
        seen["sni"] = request.extensions.get("sni_hostname")
        return httpx.Response(200, text=ARTICLE_HTML)

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/article")

    assert response.status_code == 200
    body = response.json()
    assert body["url"] == "https://example.com/article"
    assert "main article body text" in body["text"]
    # Pinned to the validated IP, original host preserved for Host/SNI.
    assert seen["url_host"] == PUBLIC_IP
    assert seen["host_header"] == "example.com"
    assert seen["sni"] == "example.com"


def test_extract_url_requires_secret(client: TestClient) -> None:
    response = client.post("/extract/url", json={"url": "https://example.com/"})
    assert response.status_code == 401
    assert response.json()["error"] == "unauthorized"


@pytest.mark.parametrize(
    "blocked_ip",
    [
        "127.0.0.1",  # loopback
        "10.0.0.5",  # private
        "172.16.0.1",  # private
        "192.168.1.1",  # private
        "169.254.169.254",  # link-local / cloud metadata
        "100.64.0.1",  # CGNAT shared space
        "0.0.0.0",  # unspecified
        "::1",  # IPv6 loopback
        "fd00:ec2::254",  # IPv6 unique-local (metadata form)
        "::ffff:127.0.0.1",  # IPv4-mapped loopback
    ],
)
def test_ssrf_blocked_addresses(client: TestClient, monkeypatch, blocked_ip: str) -> None:
    calls = {"count": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        calls["count"] += 1
        return httpx.Response(200, text=ARTICLE_HTML)

    install_transport(monkeypatch, handler, {"internal.example": [blocked_ip]})
    response = post_url(client, "http://internal.example/secret")

    assert response.status_code == 403
    assert response.json()["error"] == "ssrf_blocked"
    assert calls["count"] == 0  # never fetched


def test_ssrf_mixed_resolution_blocked(client: TestClient, monkeypatch) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        raise AssertionError("transport must not be called for blocked hosts")

    install_transport(monkeypatch, handler, {"example.com": ["8.8.8.8", "10.0.0.1"]})
    response = post_url(client, "https://example.com/")
    assert response.status_code == 403
    assert response.json()["error"] == "ssrf_blocked"


def test_redirect_to_private_blocked(client: TestClient, monkeypatch) -> None:
    calls = {"count": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        calls["count"] += 1
        return httpx.Response(302, headers={"Location": "http://metadata.example/latest"})

    install_transport(
        monkeypatch,
        handler,
        {"example.com": [PUBLIC_IP], "metadata.example": ["169.254.169.254"]},
    )
    response = post_url(client, "https://example.com/start")

    assert response.status_code == 403
    assert response.json()["error"] == "ssrf_blocked"
    assert calls["count"] == 1  # re-checked after redirect, second hop not fetched


def test_relative_redirect_followed(client: TestClient, monkeypatch) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        if request.url.path == "/start":
            return httpx.Response(302, headers={"Location": "/final"})
        return httpx.Response(200, text=ARTICLE_HTML)

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/start")

    assert response.status_code == 200
    assert response.json()["url"] == "https://example.com/final"


def test_too_many_redirects(client: TestClient, monkeypatch) -> None:
    calls = {"count": 0}

    def handler(request: httpx.Request) -> httpx.Response:
        calls["count"] += 1
        return httpx.Response(302, headers={"Location": "/loop"})

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/loop")

    assert response.status_code == 502
    assert response.json()["error"] == "too_many_redirects"
    assert calls["count"] == ssrf.MAX_REDIRECTS + 1


@pytest.mark.parametrize(
    "bad_url",
    [
        "ftp://example.com/file",
        "file:///etc/passwd",
        "https://user:password@example.com/",
        "http:///no-host",
        "",
    ],
)
def test_invalid_urls(client: TestClient, monkeypatch, bad_url: str) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        raise AssertionError("transport must not be called for invalid URLs")

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, bad_url)
    assert response.status_code == 422
    assert response.json()["error"] == "invalid_url"


def test_dns_failure(client: TestClient, monkeypatch) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        raise AssertionError("transport must not be called when DNS fails")

    install_transport(monkeypatch, handler, {})  # resolver raises gaierror
    response = post_url(client, "https://missing.example/")
    assert response.status_code == 502
    assert response.json()["error"] == "dns_failed"


def test_upstream_error_status(client: TestClient, monkeypatch) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(500, text="boom")

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/broken")
    assert response.status_code == 502
    assert response.json()["error"] == "fetch_failed"
    assert "500" in response.json()["detail"]


def test_response_size_cap(client: TestClient, monkeypatch) -> None:
    monkeypatch.setattr(ssrf, "MAX_FETCH_BYTES", 1024)

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, text="<p>" + "x" * 4096 + "</p>")

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/huge")
    assert response.status_code == 413
    assert response.json()["error"] == "too_large"


def test_empty_extraction(client: TestClient, monkeypatch) -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            text="<html><head><title>x</title><script>var a = 1;</script></head>"
            "<body></body></html>",
        )

    install_transport(monkeypatch, handler, {"example.com": [PUBLIC_IP]})
    response = post_url(client, "https://example.com/empty")
    assert response.status_code == 422
    assert response.json()["error"] == "empty_extraction"


def test_fetch_timeout_deadline() -> None:
    def slow_resolver(host: str, port: int) -> list[str]:
        time.sleep(0.05)
        return [PUBLIC_IP]

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, text=ARTICLE_HTML)

    transport = httpx.MockTransport(handler)
    with pytest.raises(ApiError) as excinfo:
        asyncio.run(
            ssrf.fetch_public_bytes(
                "https://example.com/",
                timeout_seconds=0.001,
                transport=transport,
                resolver=slow_resolver,
            )
        )
    assert excinfo.value.code == "fetch_timeout"
