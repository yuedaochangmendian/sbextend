package v2rayxhttp

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

// A stalled peer must not pin the upload goroutine: closing the tunnel cancels
// the connection context, which has to abort the in-flight POST.
func TestH1UploadCancelStopsInFlightPost(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			// Never write a response: the POST stays blocked on ReadResponse.
			_ = conn
		}
	}()
	pool := newH1UploadPool(func(ctx context.Context) (net.Conn, error) {
		var dialer net.Dialer
		return dialer.DialContext(ctx, "tcp", listener.Addr().String())
	})
	request, err := http.NewRequest(http.MethodPost, "http://example.com/"+PlacementPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.ContentLength = 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- pool.postPacket(ctx, request, func() {})
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err = <-done:
		if err == nil {
			t.Fatal("cancelled upload must return an error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("postPacket ignored the connection context cancellation")
	}
	pool.close()
}
