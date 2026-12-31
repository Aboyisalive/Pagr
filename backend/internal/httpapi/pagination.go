// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import "math"

// Pagination bounds for list endpoints (Phase 12). The OpenAPI
// parameters declare default 200 / max 500, but the generated binder
// only parses integers (it does not enforce minimum/maximum), so the
// resolved values are clamped here before they reach SQL or slicing.
const (
	defaultListLimit = 200
	maxListLimit     = 500
)

// listPage resolves generated limit/offset query params to a concrete
// page. A nil or non-positive limit means the default page size (an
// explicit limit=0 is outside the OpenAPI minimum of 1, so it is
// treated like an omitted limit rather than an empty page); a limit
// above maxListLimit clamps to the max. A nil or negative offset is 0;
// an offset above math.MaxInt32 clamps to math.MaxInt32, the widest
// value the sqlc LIMIT/OFFSET parameters (int32) can carry, so a huge
// offset yields an empty page instead of overflowing into a negative
// OFFSET (a Postgres error) on conversion.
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
		if off > math.MaxInt32 {
			off = math.MaxInt32
		}
	}
	return lim, off
}

// listPage32 is listPage in the int32 shape sqlc generates for
// LIMIT/OFFSET parameters. listPage has already clamped both values
// into int32 range, so the conversions cannot overflow.
func listPage32(limit, offset *int) (int32, int32) {
	lim, off := listPage(limit, offset)
	return int32(lim), int32(off)
}

// paginate returns the limit/offset window of items, preserving the
// caller's ordering. Database-backed list endpoints page in SQL via
// the *Page sqlc queries; this remains for lists with no SQL behind
// them (the upstream provider model catalogue, fetched whole by the
// service layer). Out-of-range windows return a non-nil empty slice
// so responses keep encoding as {"items":[]}, never null.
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
