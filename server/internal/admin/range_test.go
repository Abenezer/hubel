package admin

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseRangeSpec(t *testing.T) {
	i64 := func(v int64) *int64 { return &v }

	tests := []struct {
		name    string
		prefix  string
		start   *int64
		end     *int64
		max     int64
		want    RangeSpec
		wantErr bool
	}{
		{name: "prefix 0067", prefix: "0067", max: 1_000_000, want: RangeSpec{67_000_000, 67_999_999}},
		{name: "prefix 0044", prefix: "0044", max: 1_000_000, want: RangeSpec{44_000_000, 44_999_999}},
		{name: "prefix trims space", prefix: " 0068 ", max: 1_000_000, want: RangeSpec{68_000_000, 68_999_999}},
		{name: "three digit prefix too wide", prefix: "067", max: 1_000_000, wantErr: true},
		{name: "prefix too long", prefix: "0067000000", max: 1_000_000, wantErr: true},
		{name: "prefix non numeric", prefix: "00x7", max: 1_000_000, wantErr: true},
		{name: "explicit bounds", start: i64(44_000_000), end: i64(44_999_999), max: 1_000_000,
			want: RangeSpec{44_000_000, 44_999_999}},
		{name: "explicit inverted", start: i64(10), end: i64(5), max: 1_000_000, wantErr: true},
		{name: "explicit too wide", start: i64(0), end: i64(1_000_001), max: 1_000_000, wantErr: true},
		{name: "explicit negative", start: i64(-1), end: i64(5), max: 1_000_000, wantErr: true},
		{name: "explicit above max tin", start: i64(9_999_999_999), end: i64(10_000_000_000), max: 1_000_000, wantErr: true},
		{name: "prefix mixed with bounds", prefix: "0067", start: i64(1), end: i64(2), max: 1_000_000, wantErr: true},
		{name: "missing bounds", max: 1_000_000, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRangeSpec(tc.prefix, tc.start, tc.end, tc.max)
			if tc.wantErr {
				require.Error(t, err)
				assert.True(t, errors.Is(err, ErrInvalidRange), "got %v", err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestClampCursor(t *testing.T) {
	assert.Equal(t, int64(67_000_000), ClampCursor(66_000_000, 67_000_000, 67_999_999))
	assert.Equal(t, int64(67_999_999), ClampCursor(68_500_000, 67_000_000, 67_999_999))
	assert.Equal(t, int64(67_500_000), ClampCursor(67_500_000, 67_000_000, 67_999_999))
}

func TestShortPrefixExplainsWidthLimit(t *testing.T) {
	_, err := ParseRangeSpec("067", nil, nil, 1_000_000)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "at least four digits")
}

func TestManualRangeName(t *testing.T) {
	assert.Equal(t, "manual-0067000000-0067999999", ManualRangeName(67_000_000, 67_999_999))
}
