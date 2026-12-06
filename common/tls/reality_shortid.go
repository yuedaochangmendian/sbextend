//go:build with_utls

// SPDX-License-Identifier: GPL-3.0-or-later

package tls

import (
	"encoding/hex"

	E "github.com/sagernet/sing/common/exceptions"
)

// parseRealityShortID decodes the optional REALITY short_id: at most 8 bytes
// (16 hex characters) and an even number of digits. hex.Decode panics when the
// destination is too small, so the length is validated before decoding.
func parseRealityShortID(value string) ([8]byte, error) {
	var shortID [8]byte
	if len(value) > len(shortID)*2 || len(value)%2 != 0 {
		return shortID, E.New("invalid short_id")
	}
	if _, err := hex.Decode(shortID[:], []byte(value)); err != nil {
		return shortID, E.Cause(err, "decode short_id")
	}
	return shortID, nil
}
