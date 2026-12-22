package types

import (
	"math"
	"testing"
)

func TestNewDecimalExponentOverflowWrap(t *testing.T) {
	cases := []struct {
		name string
		i    int64
		exp  int
	}{
		{"positive_wrap_exp10", 1844674408, 10},
		{"negative_wrap_exp10", -1844674408, 10},
		{"positive_max_plus_one_exp14", 10, 14},
		{"negative_min_minus_one_exp14", -10, 14},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewDecimal(tc.i, tc.exp)
			if err == nil {
				t.Fatalf("NewDecimal(%d, %d) succeeded with %s; expected overflow/underflow error", tc.i, tc.exp, got)
			}
		})
	}
}

func TestNewDecimalFromFloatMaxBoundary(t *testing.T) {
	// float64(math.MaxInt64) rounds up to 2^63, so 2^63 / 10000 produces
	// f == float64(math.MaxInt64) after scaling, bypassing f > math.MaxInt64
	// and wrapping int64(f) to math.MinInt64.
	pos := math.Ldexp(1, 63) / float64(decimalPrecision)
	got, err := NewDecimalFromFloat(pos)
	if err == nil {
		t.Fatalf("NewDecimalFromFloat(%g) succeeded with %s; expected overflow error", pos, got)
	}
}
