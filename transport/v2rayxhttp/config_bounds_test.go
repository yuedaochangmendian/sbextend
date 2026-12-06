//go:build with_xhttp

package v2rayxhttp

import (
	"math/big"
	"testing"
)

func TestSessionIDRoomSizeBounds(t *testing.T) {
	if got := sessionIDRoomSize(0, 1, 16); got.Cmp(big.NewInt(0)) != 0 {
		t.Fatalf("empty table must yield an empty room, got %s", got)
	}
	if got := sessionIDRoomSize(2, -1, 16); got.Cmp(big.NewInt(0)) != 0 {
		t.Fatalf("negative from must yield an empty room, got %s", got)
	}
	if got := sessionIDRoomSize(2, 1, 1000); got.Cmp(big.NewInt(0)) != 0 {
		t.Fatalf("oversized range must yield an empty room, got %s", got)
	}
	if got := sessionIDRoomSize(2, 1, 16); got.Sign() <= 0 {
		t.Fatalf("valid range must be positive, got %s", got)
	}
}
