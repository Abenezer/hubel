package admin

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// MaxManualRangeWidth mirrors the etrade default for ETRADE_MAX_RANGE_WIDTH.
// The API passes the configured value; this constant is the fallback.
const MaxManualRangeWidth int64 = 1_000_000

const maxTINValue int64 = 9_999_999_999

var (
	// ErrInvalidRange is returned when range bounds or a prefix cannot be used.
	ErrInvalidRange = errors.New("admin: invalid range")
	// ErrRangeExists is returned when a range with the same name already exists.
	ErrRangeExists = errors.New("admin: range already exists")
)

// RangeSpec is a validated inclusive TIN interval.
type RangeSpec struct {
	StartTIN int64
	EndTIN   int64
}

// ParseRangeSpec expands a TIN prefix or validates explicit bounds. A prefix of
// L digits (4-9) covers prefix*10^(10-L) through the end of that block; explicit
// bounds must be ten-digit TINs. Both paths enforce the width cap.
func ParseRangeSpec(prefix string, startTIN, endTIN *int64, maxWidth int64) (RangeSpec, error) {
	if maxWidth <= 0 {
		maxWidth = MaxManualRangeWidth
	}

	prefix = strings.TrimSpace(prefix)
	if prefix != "" {
		if startTIN != nil || endTIN != nil {
			return RangeSpec{}, fmt.Errorf("%w: give a prefix or start/end, not both", ErrInvalidRange)
		}
		return parseTINPrefix(prefix, maxWidth)
	}
	if startTIN == nil || endTIN == nil {
		return RangeSpec{}, fmt.Errorf("%w: start_tin and end_tin are required", ErrInvalidRange)
	}

	spec := RangeSpec{StartTIN: *startTIN, EndTIN: *endTIN}
	if err := validateRangeSpec(spec, maxWidth); err != nil {
		return RangeSpec{}, err
	}
	return spec, nil
}

// ClampCursor keeps a range cursor inside new bounds after an edit.
func ClampCursor(last, start, end int64) int64 {
	switch {
	case last < start:
		return start
	case last > end:
		return end
	default:
		return last
	}
}

// ManualRangeName is the deterministic name used when an operator omits one.
func ManualRangeName(start, end int64) string {
	return fmt.Sprintf("manual-%010d-%010d", start, end)
}

func parseTINPrefix(prefix string, maxWidth int64) (RangeSpec, error) {
	if len(prefix) < 1 || len(prefix) > 9 {
		return RangeSpec{}, fmt.Errorf("%w: prefix must be 1-9 digits", ErrInvalidRange)
	}
	for _, ch := range prefix {
		if ch < '0' || ch > '9' {
			return RangeSpec{}, fmt.Errorf("%w: prefix must be digits", ErrInvalidRange)
		}
	}

	value, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil {
		return RangeSpec{}, fmt.Errorf("%w: prefix %q: %v", ErrInvalidRange, prefix, err)
	}

	step := int64(1)
	for i := len(prefix); i < 10; i++ {
		step *= 10
	}

	spec := RangeSpec{StartTIN: value * step, EndTIN: value*step + step - 1}
	if spec.EndTIN-spec.StartTIN+1 > maxWidth {
		return RangeSpec{}, fmt.Errorf(
			"%w: prefix %q covers %d TINs, above the %d limit; use at least four digits",
			ErrInvalidRange, prefix, spec.EndTIN-spec.StartTIN+1, maxWidth)
	}
	if err := validateRangeSpec(spec, maxWidth); err != nil {
		return RangeSpec{}, err
	}
	return spec, nil
}

func validateRangeSpec(spec RangeSpec, maxWidth int64) error {
	if spec.StartTIN < 0 || spec.EndTIN > maxTINValue {
		return fmt.Errorf("%w: TINs must be between 0 and %d", ErrInvalidRange, maxTINValue)
	}
	if spec.StartTIN > spec.EndTIN {
		return fmt.Errorf("%w: start_tin must not exceed end_tin", ErrInvalidRange)
	}
	if spec.EndTIN-spec.StartTIN+1 > maxWidth {
		return fmt.Errorf("%w: range is wider than %d TINs", ErrInvalidRange, maxWidth)
	}
	return nil
}
