//go:build with_utls

package tls

import "testing"

func TestParseRealityShortID(t *testing.T) {
	for _, value := range []string{"", "00", "0123456789abcdef"} {
		if _, err := parseRealityShortID(value); err != nil {
			t.Fatalf("valid short_id %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"0", "zz", "0123456789abcdef00"} {
		if _, err := parseRealityShortID(value); err == nil {
			t.Fatalf("invalid short_id %q accepted", value)
		}
	}
}
