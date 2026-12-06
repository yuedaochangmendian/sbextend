//go:build with_quic

package v2rayxhttp

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	boxtls "github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
)

// startTestQUICServer is the ServePacket counterpart of startTestServer: the
// inbound listens on a loopback UDP socket and clients reach it over HTTP/3.
func startTestQUICServer(t *testing.T, xhttpOptions *option.V2RayXHTTPOptions) *testXHTTPServer {
	t.Helper()
	serverCtx, cancelServer := context.WithCancel(context.Background())
	t.Cleanup(cancelServer)
	serverTLS, err := boxtls.NewServer(serverCtx, logger.NOP(), option.InboundTLSOptions{
		Enabled:  true,
		Insecure: true,
		ALPN:     []string{"h3"},
	})
	if err != nil {
		t.Fatalf("create server TLS config: %v", err)
	}
	if err = serverTLS.Start(); err != nil {
		t.Fatalf("start server TLS config: %v", err)
	}
	t.Cleanup(func() { _ = serverTLS.Close() })
	handler := &echoHandler{}
	transport, err := NewServer(serverCtx, logger.NOP(), xhttpOptions, serverTLS, handler)
	if err != nil {
		t.Fatalf("create xhttp server: %v", err)
	}
	server, ok := transport.(*Server)
	if !ok {
		t.Fatalf("unexpected xhttp server type %T", transport)
	}
	networks := server.Network()
	if len(networks) != 1 || networks[0] != "udp" {
		t.Skipf("HTTP/3 inbound is not enabled in this build: networks %v", networks)
	}
	packetConn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback UDP: %v", err)
	}
	serveDone := make(chan error, 1)
	go func() { serveDone <- transport.ServePacket(packetConn) }()
	created := &testXHTTPServer{
		transport: transport,
		server:    server,
		handler:   handler,
		addr:      M.SocksaddrFromNet(packetConn.LocalAddr()),
	}
	t.Cleanup(func() {
		_ = transport.Close()
		_ = packetConn.Close()
		select {
		case serveErr := <-serveDone:
			if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) {
				t.Errorf("xhttp HTTP/3 server stopped with error: %v", serveErr)
			}
		case <-time.After(integrationTimeout):
			t.Errorf("xhttp HTTP/3 server did not stop")
		}
	})
	return created
}

// TestQUICHTTP3PacketUpEcho covers the same packet-up round trip over HTTP/3 on
// loopback UDP, including the xmux/tunnel teardown.
func TestQUICHTTP3PacketUpEcho(t *testing.T) {
	if err := checkH3Available(); err != nil {
		t.Skipf("HTTP/3 is not available in this build: %v", err)
	}
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
	}
	server := startTestQUICServer(t, xhttpOptions)
	client := newTestClient(t, xhttpOptions, testClientTLSOptions("h3"), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(4096))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel over HTTP/3, got %d", count)
	}
	if err := conn.Close(); err != nil {
		t.Logf("close tunnel: %v", err)
	}
}

// TestQUICHTTP3StreamOneEcho covers stream-one over HTTP/3: QUIC streams are
// full duplex, so one request carries both directions.
func TestQUICHTTP3StreamOneEcho(t *testing.T) {
	if err := checkH3Available(); err != nil {
		t.Skipf("HTTP/3 is not available in this build: %v", err)
	}
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Mode: ModeStreamOne,
	}
	server := startTestQUICServer(t, xhttpOptions)
	client := newTestClient(t, xhttpOptions, testClientTLSOptions("h3"), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(2048))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel over HTTP/3, got %d", count)
	}
}
