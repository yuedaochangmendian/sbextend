//go:build with_utls

// SPDX-License-Identifier: GPL-3.0-or-later
//
// Robustness tests for the REALITY fallback parsers (ported adaptation).

package tls

import (
	"math"
	"testing"
)

func TestParseRealityFallbackBandwidthRejectsNonFinite(t *testing.T) {
	for _, s := range []string{"NaN", "nan", "+Inf", "-Inf", "Inf"} {
		if _, err := parseRealityFallbackBandwidth(s); err == nil {
			t.Fatalf("bandwidth %q must be rejected", s)
		}
	}
	if _, err := parseRealityFallbackBandwidth("1e20mb"); err == nil {
		t.Fatalf("oversized bandwidth must be rejected")
	}
	if v, err := parseRealityFallbackBandwidth("1mb/s"); err != nil || v != 1<<20 {
		t.Fatalf("1mb/s = %d, %v", v, err)
	}
}

func TestParseRealityFallbackRateRejectsNonFinite(t *testing.T) {
	for _, s := range []string{"NaN", "+Inf", "-Inf", "-5", "1e12/s"} {
		if _, err := parseRealityFallbackRate(s); err == nil {
			t.Fatalf("rate %q must be rejected", s)
		}
	}
	if v, err := parseRealityFallbackRate("600/m"); err != nil || math.Abs(v-10) > 1e-9 {
		t.Fatalf("600/m = %v, %v", v, err)
	}
	if v, err := parseRealityFallbackRate("10/s"); err != nil || v != 10 {
		t.Fatalf("10/s = %v, %v", v, err)
	}
}