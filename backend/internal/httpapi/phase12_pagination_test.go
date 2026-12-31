// SPDX-License-Identifier: AGPL-3.0-only

package httpapi

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func intPtr(v int) *int { return &v }

func TestListPageClamps(t *testing.T) {
	cases := []struct {
		name       string
		limit      *int
		offset     *int
		wantLimit  int
		wantOffset int
	}{
		{"no params defaults", nil, nil, 200, 0},
		{"zero limit is default", intPtr(0), nil, 200, 0},
		{"negative limit is default", intPtr(-5), intPtr(0), 200, 0},
		{"negative offset is zero", intPtr(10), intPtr(-3), 10, 0},
		{"zero offset", intPtr(10), intPtr(0), 10, 0},
		{"limit one", intPtr(1), nil, 1, 0},
		{"limit at max", intPtr(500), nil, 500, 0},
		{"limit above max clamps", intPtr(501), nil, 500, 0},
		{"huge limit clamps", intPtr(100000), intPtr(7), 500, 7},
		{"offset at MaxInt32", intPtr(10), intPtr(math.MaxInt32), 10, math.MaxInt32},
		{"offset above MaxInt32 clamps", intPtr(10), intPtr(math.MaxInt32 + 1), 10, math.MaxInt32},
		{"huge offset clamps", nil, intPtr(1 << 62), 200, math.MaxInt32},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limit, offset := listPage(tc.limit, tc.offset)
			assert.Equal(t, tc.wantLimit, limit)
			assert.Equal(t, tc.wantOffset, offset)
		})
	}
}

func TestPaginateBoundaries(t *testing.T) {
	items := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}

	assert.Equal(t, items, paginate(items, nil, nil), "no params returns the default page (all 10)")
	assert.Equal(t, items, paginate(items, intPtr(0), intPtr(0)), "limit 0 behaves as omitted")
	assert.Equal(t, []int{0, 1, 2}, paginate(items, intPtr(3), intPtr(0)))
	assert.Equal(t, []int{3, 4, 5}, paginate(items, intPtr(3), intPtr(3)))
	assert.Equal(t, []int{5, 6, 7, 8, 9}, paginate(items, intPtr(5), intPtr(5)), "exact final page")
	assert.Equal(t, []int{9}, paginate(items, intPtr(3), intPtr(9)), "partial final page")
	assert.Equal(t, items, paginate(items, intPtr(-1), intPtr(-1)), "negatives clamp to defaults")

	for _, tc := range []struct {
		name   string
		limit  *int
		offset *int
	}{
		{"offset at end", intPtr(3), intPtr(10)},
		{"offset beyond end", intPtr(3), intPtr(99)},
		{"huge offset", nil, intPtr(1 << 30)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := paginate(items, tc.limit, tc.offset)
			assert.NotNil(t, got, "empty page must not be nil")
			assert.Empty(t, got)
			raw, err := json.Marshal(map[string]any{"items": got})
			require.NoError(t, err)
			assert.JSONEq(t, `{"items":[]}`, string(raw))
		})
	}

	empty := paginate([]int{}, nil, nil)
	assert.NotNil(t, empty)
	assert.Empty(t, empty)
}

func TestPaginateDefaultAndClampCounts(t *testing.T) {
	items := make([]int, 600)
	for i := range items {
		items[i] = i
	}
	assert.Len(t, paginate(items, nil, nil), 200, "default page is 200")
	assert.Len(t, paginate(items, intPtr(0), nil), 200, "limit 0 is the default page, not empty")
	assert.Len(t, paginate(items, intPtr(10000), nil), 500, "limit clamps to 500")
	assert.Len(t, paginate(items, nil, intPtr(500)), 100, "offset into the tail")
	assert.Empty(t, paginate(items, nil, intPtr(600)), "offset exactly at end is empty")
}

func TestListPage32(t *testing.T) {
	limit, offset := listPage32(nil, nil)
	assert.Equal(t, int32(200), limit)
	assert.Equal(t, int32(0), offset)

	limit, offset = listPage32(intPtr(10000), intPtr(1<<62))
	assert.Equal(t, int32(500), limit, "limit clamps to max")
	assert.Equal(t, int32(math.MaxInt32), offset,
		"offset clamps to MaxInt32 instead of overflowing negative")

	limit, offset = listPage32(intPtr(-1), intPtr(-1))
	assert.Equal(t, int32(200), limit)
	assert.Equal(t, int32(0), offset)
}
