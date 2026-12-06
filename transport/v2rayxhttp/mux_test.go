package v2rayxhttp

import "testing"

type testXmuxConn struct {
	closed bool
}

func (c *testXmuxConn) IsClosed() bool { return c.closed }
func (c *testXmuxConn) Close() error {
	c.closed = true
	return nil
}

func TestXmuxManagerConnectionBounds(t *testing.T) {
	created := 0
	manager := newXmuxManager(xmuxConfig{
		maxConnections: rangeConfig{From: 1, To: 1},
	}, func() xmuxConn {
		created++
		return &testXmuxConn{}
	})
	first := manager.getXmuxClient()
	if first == nil || created != 1 {
		t.Fatalf("first client: created %d", created)
	}
	// max_connections=1 must reuse the only connection.
	if second := manager.getXmuxClient(); second != first {
		t.Fatal("max_connections=1 must reuse the existing connection")
	}
	if created != 1 {
		t.Fatalf("max_connections=1 created %d connections", created)
	}
	manager.close()
	if !first.conn.IsClosed() {
		t.Fatal("close must close the underlying connection")
	}

	created = 0
	manager = newXmuxManager(xmuxConfig{
		maxConnections: rangeConfig{From: 2, To: 2},
	}, func() xmuxConn {
		created++
		return &testXmuxConn{}
	})
	manager.getXmuxClient()
	manager.getXmuxClient()
	if created != 2 {
		t.Fatalf("max_connections=2 must create 2 connections, created %d", created)
	}
	manager.getXmuxClient()
	if created != 2 {
		t.Fatalf("max_connections=2 must not exceed 2 connections, created %d", created)
	}
	manager.close()

	created = 0
	manager = newXmuxManager(xmuxConfig{
		maxConcurrency: rangeConfig{From: 1, To: 1},
	}, func() xmuxConn {
		created++
		return &testXmuxConn{}
	})
	client := manager.getXmuxClient()
	client.addRunning()
	manager.getXmuxClient()
	if created != 2 {
		t.Fatalf("max_concurrency=1 must open a new connection when the first is busy, created %d", created)
	}
	manager.close()
}
