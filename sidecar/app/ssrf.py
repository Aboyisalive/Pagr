# SPDX-License-Identifier: AGPL-3.0-only
"""SSRF-guarded HTTP fetching for user-supplied URLs.

Rules enforced for every request, including every redirect hop:

- scheme must be http or https, host must be present, no URL credentials;
- the hostname is DNS-resolved first and *every* resulting address must be
  a global (public) IP — loopback, private, link-local (incl. the cloud
  metadata address 169.254.169.254), CGNAT, multicast, reserved and
  unspecified ranges are rejected, including IPv4 addresses embedded in
  IPv6 forms (mapped/6to4/Teredo);
- at most 3 redirects, re-validating scheme + DNS at each hop;
- the connection is pinned to a validated IP (Host header and TLS SNI keep
  the original hostname), so a DNS answer cannot change between validation
  and connect (TOCTOU/rebinding);
- 15s total timeout and a 10 MB cap on the (decoded) response body.

Tests inject a fake resolver and an httpx.MockTransport, so no test touches
the real network.
"""

import asyncio
import ipaddress
import socket
from collections.abc import Callable
from dataclasses import dataclass
from urllib.parse import urljoin, urlparse, urlunparse

import httpx

from app.errors import ApiError

FETCH_TIMEOUT_SECONDS = 15.0
MAX_FETCH_BYTES = 10 * 1024 * 1024
MAX_REDIRECTS = 3
MAX_URL_CHARS = 8192
REDIRECT_STATUSES = {301, 302, 303, 307, 308}
USER_AGENT = "PagrSidecar/0.1 (internal text extraction)"

Resolver = Callable[[str, int], list[str]]


@dataclass(frozen=True)
class FetchResult:
    body: bytes
    final_url: str
    content_type: str
    encoding: str | None


@dataclass(frozen=True)
class _ParsedUrl:
    scheme: str
    host: str
    port: int
    explicit_port: bool
    path: str
    query: str
    params: str

    @property
    def is_https(self) -> bool:
        return self.scheme == "https"

    @property
    def host_header(self) -> str:
        host = f"[{self.host}]" if ":" in self.host else self.host
        default_port = 443 if self.is_https else 80
        if self.explicit_port and self.port != default_port:
            return f"{host}:{self.port}"
        return host


def _default_resolve(host: str, port: int) -> list[str]:
    """Resolve a hostname to its unique IP addresses (sync, for to_thread)."""
    addresses: list[str] = []
    for info in socket.getaddrinfo(host, port, proto=socket.IPPROTO_TCP):
        ip = info[4][0]
        if ip not in addresses:
            addresses.append(ip)
    return addresses


def _embedded_ipv4_addresses(ip: ipaddress.IPv4Address | ipaddress.IPv6Address):
    """IPv4 addresses embedded in an IPv6 address, if any."""
    if isinstance(ip, ipaddress.IPv6Address):
        embedded = []
        if ip.ipv4_mapped is not None:
            embedded.append(ip.ipv4_mapped)
        if ip.sixtofour is not None:
            embedded.append(ip.sixtofour)
        if ip.teredo is not None:
            embedded.extend(ip.teredo)
        return embedded
    return []


def _validate_public_ip(ip_text: str) -> None:
    try:
        ip = ipaddress.ip_address(ip_text)
    except ValueError as exc:
        raise ApiError(403, "ssrf_blocked", "URL host resolved to an invalid address") from exc
    candidates = [ip, *_embedded_ipv4_addresses(ip)]
    for candidate in candidates:
        if (
            candidate.is_unspecified
            or candidate.is_loopback
            or candidate.is_private
            or candidate.is_link_local
            or candidate.is_multicast
            or candidate.is_reserved
            or not candidate.is_global
        ):
            raise ApiError(
                403,
                "ssrf_blocked",
                "URL host resolves to a non-public address; refusing to fetch it",
            )


def resolve_public_addresses(host: str, port: int, resolver: Resolver) -> list[str]:
    """Resolve and require every resulting address to be public."""
    try:
        addresses = resolver(host, port)
    except ApiError:
        raise
    except OSError as exc:
        raise ApiError(502, "dns_failed", "could not resolve URL host") from exc
    if not addresses:
        raise ApiError(502, "dns_failed", "could not resolve URL host")
    for address in addresses:
        _validate_public_ip(address)
    return addresses


def _parse_url(raw_url: str) -> _ParsedUrl:
    if not raw_url.strip() or len(raw_url) > MAX_URL_CHARS:
        raise ApiError(422, "invalid_url", "URL is empty or too long")
    parsed = urlparse(raw_url.strip())
    if parsed.scheme not in ("http", "https"):
        raise ApiError(422, "invalid_url", "only http(s) URLs are allowed")
    if parsed.username or parsed.password:
        raise ApiError(422, "invalid_url", "URLs with credentials are not allowed")
    if not parsed.hostname:
        raise ApiError(422, "invalid_url", "URL must contain a host")
    try:
        explicit_port = parsed.port
    except ValueError as exc:
        raise ApiError(422, "invalid_url", "URL contains an invalid port") from exc
    try:
        host = parsed.hostname.encode("idna").decode("ascii")
    except (UnicodeError, ValueError):
        host = parsed.hostname
    port = explicit_port or (443 if parsed.scheme == "https" else 80)
    return _ParsedUrl(
        scheme=parsed.scheme,
        host=host,
        port=port,
        explicit_port=explicit_port is not None,
        path=parsed.path or "/",
        query=parsed.query,
        params=parsed.params,
    )


def _pinned_url(parsed: _ParsedUrl, ip: str) -> str:
    """URL with the host replaced by a validated IP (hostname kept via
    the Host header and TLS SNI, set by the caller)."""
    netloc_host = f"[{ip}]" if ":" in ip else ip
    netloc = f"{netloc_host}:{parsed.port}" if parsed.explicit_port else netloc_host
    return urlunparse((parsed.scheme, netloc, parsed.path, parsed.params, parsed.query, ""))


def _charset_from_content_type(content_type: str) -> str | None:
    for part in content_type.split(";"):
        part = part.strip()
        if part.lower().startswith("charset="):
            return part.split("=", 1)[1].strip().strip('"') or None
    return None


async def fetch_public_bytes(
    raw_url: str,
    *,
    max_bytes: int | None = None,
    timeout_seconds: float | None = None,
    transport: httpx.AsyncBaseTransport | None = None,
    resolver: Resolver | None = None,
) -> FetchResult:
    """Fetch a URL under the SSRF rules in the module docstring."""
    limit = MAX_FETCH_BYTES if max_bytes is None else max_bytes
    timeout = FETCH_TIMEOUT_SECONDS if timeout_seconds is None else timeout_seconds
    resolve = resolver or _default_resolve
    loop = asyncio.get_running_loop()
    deadline = loop.time() + timeout
    current_url = raw_url

    async with httpx.AsyncClient(
        follow_redirects=False,
        transport=transport,
        timeout=httpx.Timeout(timeout),
        headers={"User-Agent": USER_AGENT},
    ) as client:
        redirects = 0
        while True:
            parsed = _parse_url(current_url)
            addresses = await asyncio.to_thread(
                resolve_public_addresses, parsed.host, parsed.port, resolve
            )
            remaining = deadline - loop.time()
            if remaining <= 0:
                raise ApiError(504, "fetch_timeout", "timed out fetching URL")
            pinned_url = _pinned_url(parsed, addresses[0])
            extensions: dict[str, object] = {}
            if parsed.is_https:
                extensions["sni_hostname"] = parsed.host
            redirect_target: str | None = None
            try:
                async with client.stream(
                    "GET",
                    pinned_url,
                    headers={"Host": parsed.host_header},
                    extensions=extensions,
                    timeout=httpx.Timeout(remaining),
                ) as response:
                    if response.status_code in REDIRECT_STATUSES:
                        location = response.headers.get("location")
                        if not location:
                            raise ApiError(
                                502,
                                "fetch_failed",
                                "upstream redirect without a Location header",
                            )
                        if redirects >= MAX_REDIRECTS:
                            raise ApiError(
                                502,
                                "too_many_redirects",
                                f"URL redirected more than {MAX_REDIRECTS} times",
                            )
                        redirects += 1
                        redirect_target = urljoin(current_url, location)
                    elif response.status_code != 200:
                        raise ApiError(
                            502,
                            "fetch_failed",
                            f"upstream returned HTTP {response.status_code}",
                        )
                    else:
                        content_length = response.headers.get("content-length")
                        if content_length is not None:
                            try:
                                declared = int(content_length)
                            except ValueError:
                                declared = 0
                            if declared > limit:
                                raise ApiError(
                                    413,
                                    "too_large",
                                    "URL content exceeds the size limit",
                                )
                        body = bytearray()
                        async for chunk in response.aiter_bytes():
                            if loop.time() > deadline:
                                raise ApiError(504, "fetch_timeout", "timed out fetching URL")
                            body.extend(chunk)
                            if len(body) > limit:
                                raise ApiError(
                                    413, "too_large", "URL content exceeds the size limit"
                                )
                        content_type = response.headers.get("content-type", "")
                        return FetchResult(
                            body=bytes(body),
                            final_url=current_url,
                            content_type=content_type,
                            encoding=response.encoding or _charset_from_content_type(content_type),
                        )
            except ApiError:
                raise
            except httpx.TimeoutException as exc:
                raise ApiError(504, "fetch_timeout", "timed out fetching URL") from exc
            except httpx.HTTPError as exc:
                raise ApiError(502, "fetch_failed", "failed to fetch URL") from exc
            if redirect_target is None:  # pragma: no cover - loop always returns/raises
                raise ApiError(502, "fetch_failed", "failed to fetch URL")
            current_url = redirect_target
