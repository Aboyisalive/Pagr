# SPDX-License-Identifier: AGPL-3.0-only
"""Error shape shared by all sidecar endpoints.

Every error response is JSON: ``{"error": "<code>", "detail": "<message>"}``
where ``code`` is a stable, machine-readable string the Go ingestion worker
(Phase 4B) can branch on (retryable vs not) and ``detail`` is a short
human-readable explanation safe to show/log. Never put secrets, local paths,
or raw upstream exception text in ``detail``.
"""


class ApiError(Exception):
    """An error that maps directly onto an HTTP response."""

    def __init__(self, status_code: int, code: str, detail: str) -> None:
        super().__init__(detail)
        self.status_code = status_code
        self.code = code
        self.detail = detail
