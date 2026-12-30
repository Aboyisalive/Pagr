// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

// Pagination bounds for list endpoints (Phase 12). The OpenAPI
// parameters declare default 200 / max 500, but the generated binder
// only parses integers (it does not enforce minimum/maximum), so the
// resolved values are clamped here before slicing.
const (
	defaultListLimit = 200
	maxListLimit     = 500
)

// listPage resolves generated limit/offset query params to a concrete
// page. A nil or non-positive limit means the default page size (an
// explicit limit=0 is outside the OpenAPI minimum of 1, so it is
// treated like an omitted limit rather than an empty page); a limit
// above maxListLimit clamps to the max. A nil or negative offset is 0.
func listPage(limit, offset *int) (int, int) {
	lim := defaultListLimit
	if limit != nil && *limit > 0 {
		lim = *limit
		if lim > maxListLimit {
			lim = maxListLimit
		}
	}
	off := 0
	if offset != nil && *offset > 0 {
		off = *offset
	}
	return lim, off
}

// paginate returns the limit/offset window of items, preserving the
// caller's ordering. The sqlc list queries return deterministically
// ordered rows with no LIMIT support (and ListNotebooks needs
// per-row role filtering before paging, ListConnections goes through
// the provider service layer), so handlers slice the fetched,
// ordered items here. Out-of-range windows return a non-nil empty
// slice so responses keep encoding as {"items":[]}, never null.
func paginate[T any](items []T, limit, offset *int) []T {
	lim, off := listPage(limit, offset)
	if off >= len(items) {
		return []T{}
	}
	if remaining := len(items) - off; lim > remaining {
		lim = remaining
	}
	return items[off : off+lim]
}
