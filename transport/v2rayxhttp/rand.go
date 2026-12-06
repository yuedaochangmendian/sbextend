package v2rayxhttp

import (
	"crypto/rand"
	"encoding/binary"
	"math"

	"github.com/sagernet/sing/common"
)

// cryptoRandInt32 returns a uniformly distributed value in [from, to].
// Session IDs and padding lengths are observable on the wire, so they must
// not be drawn from math/rand.
func cryptoRandInt32(from, to int32) int32 {
	if to <= from {
		return from
	}
	span := uint64(int64(to)-int64(from)) + 1
	// Rejection sampling keeps the distribution uniform (no modulo bias).
	limit := math.MaxUint64 - math.MaxUint64%span
	var buffer [8]byte
	for {
		common.Must1(rand.Read(buffer[:]))
		value := binary.BigEndian.Uint64(buffer[:])
		if value < limit {
			return int32(int64(from) + int64(value%span))
		}
	}
}
