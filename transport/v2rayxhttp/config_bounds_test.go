//go:build with_xhttp

package v2rayxhttp

import (
	"math/big"
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestDefaultOptionsStayValid(t *testing.T) {
	if _, err := newConfig(&option.V2RayXHTTPOptions{}); err != nil {
		t.Fatalf("default xhttp options must be accepted: %v", err)
	}
}

func TestSessionIDLengthRange(t *testing.T) {
	if _, err := newConfig(&option.V2RayXHTTPOptions{SessionIDLength: option.XHTTPRange{From: 0, To: 16}}); err != nil {
		t.Fatalf("zero-start range must be accepted: %v", err)
	}
	if _, err := newConfig(&option.V2RayXHTTPOptions{SessionIDLength: option.XHTTPRange{From: 1, To: 500}}); err == nil {
		t.Fatal("oversized session_id_length range must be rejected")
	}
}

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
