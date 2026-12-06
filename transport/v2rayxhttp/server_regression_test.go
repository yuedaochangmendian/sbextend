package v2rayxhttp

import (
	"context"
	"net/netip"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"
)

func newTestSessionServer() *Server {
	return &Server{
		cfg:                  &config{scMaxBufferedPosts: 1},
		maxSessions:          2,
		maxSessionsPerSource: 1,
	}
}

func TestSessionCapIsGlobalAndPerSource(t *testing.T) {
	server := newTestSessionServer()
	sourceA := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.1"), 1000)
	sourceB := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.2"), 1000)
	sourceC := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.3"), 1000)

	first := server.upsertSession("session-a", sourceA)
	if first == nil {
		t.Fatal("first session for source A must be accepted")
	}
	if session := server.upsertSession("session-b", sourceA); session != nil {
		t.Fatal("second session for the same source must hit the per-source cap")
	}
	if session := server.upsertSession("session-c", sourceB); session == nil {
		t.Fatal("a session for a new source must be accepted")
	}
	if session := server.upsertSession("session-d", sourceC); session != nil {
		t.Fatal("a session beyond the global cap must be rejected")
	}
	// An existing session stays reachable even when the caps are full.
	if session := server.upsertSession("session-a", sourceA); session != first {
		t.Fatal("an existing session must be returned unchanged")
	}
	server.deleteSession("session-a", first)
	if session := server.upsertSession("session-d", sourceC); session == nil {
		t.Fatal("a released global slot must be usable again")
	}
}

func TestUploadQueuePushHonorsContext(t *testing.T) {
	queue := newUploadQueue(1)
	defer queue.Close()
	if err := queue.push(context.Background(), packet{payload: []byte("first")}); err != nil {
		t.Fatalf("first push failed: %v", err)
	}

	blockedCtx, cancelBlocked := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelBlocked()
	start := time.Now()
	if err := queue.push(blockedCtx, packet{payload: []byte("second")}); err == nil {
		t.Fatal("a push into a full queue must fail when the context expires")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("push blocked for %v; the context escape did not work", elapsed)
	}

	canceledCtx, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if err := queue.push(canceledCtx, packet{payload: []byte("third")}); err == nil {
		t.Fatal("a push with an already canceled context must fail")
	}
}
