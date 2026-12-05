// SPDX-License-Identifier: GPL-3.0-or-later
//
// Robustness + Vision registry guard tests for VLESS Encryption (ported adaptation).

package encryption

import (
	"net"
	"testing"
)

func TestParsePaddingRejectsInvalid(t *testing.T) {
	for _, s := range []string{"abc", "100-35", "100-35-35.50-100000-100000"} {
		var lens, gaps [][3]int
		if err := parsePadding(s, &lens, &gaps); err == nil {
			t.Fatalf("padding %q must be rejected", s)
		}
	}
	var lens, gaps [][3]int
	if err := parsePadding("100-35-1111.50-0-3333.75-0-111", &lens, &gaps); err != nil {
		t.Fatalf("valid padding rejected: %v", err)
	}
}

func TestRandBetweenBounds(t *testing.T) {
	for i := 0; i < 1000; i++ {
		v := randBetween(10, 20)
		if v < 10 || v >= 20 {
			t.Fatalf("randBetween(10,20) = %d out of range", v)
		}
	}
}

func TestVisionRegistryGuard(t *testing.T) {
	if len(visionTLSRegistry) == 0 {
		t.Fatal("sing-vmess vless.tlsRegistry linkname symbol is missing: Vision would fail to link/register")
	}
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	// A plain net.Conn must not be recognized as a CommonConn.
	if loaded, _, _, _ := visionTLSRegistry[0](a); loaded {
		t.Fatal("vision registry recognized a non-CommonConn")
	}
	// Constructing a CommonConn must not panic (guards the input/rawInput layout).
	_ = newCommonConn(a, false)
}