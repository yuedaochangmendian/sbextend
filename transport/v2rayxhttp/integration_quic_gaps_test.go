//go:build with_quic

package v2rayxhttp

// HTTP/3 variants of the remaining XHTTP gaps: stream-up over QUIC and every
// quic_congestion value applied on both ends of the connection.

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

// TestQUICHTTP3StreamUpEcho covers stream-up over HTTP/3: a stream-down GET
// plus a long-lived stream-up POST, each on its own QUIC stream.
func TestQUICHTTP3StreamUpEcho(t *testing.T) {
	if err := checkH3Available(); err != nil {
		t.Skipf("HTTP/3 is not available in this build: %v", err)
	}
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Mode: ModeStreamUp,
	}
	server := startTestQUICServer(t, xhttpOptions)
	client := newTestClient(t, xhttpOptions, testClientTLSOptions("h3"), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(2048))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel over HTTP/3, got %d", count)
	}
}

// TestQUICHTTP3CongestionVariants: every quic_congestion value is applied on
// both ends of the QUIC connection without breaking the HTTP/3 round trip.
func TestQUICHTTP3CongestionVariants(t *testing.T) {
	testCases := []struct {
		name       string
		congestion string
	}{
		{name: "default", congestion: ""},
		{name: "bbr", congestion: "bbr"},
		{name: "reno", congestion: "reno"},
		{name: "force-brutal", congestion: "force-brutal"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			if err := checkH3Available(); err != nil {
				t.Skipf("HTTP/3 is not available in this build: %v", err)
			}
			xhttpOptions := &option.V2RayXHTTPOptions{
				Path:               "/xhttp",
				ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
				QuicCongestion:     testCase.congestion,
				QuicUp:             1 << 20,
			}
			server := startTestQUICServer(t, xhttpOptions)
			client := newTestClient(t, xhttpOptions, testClientTLSOptions("h3"), server.addr)
			conn := client.dial(t)
			echoRoundTrip(t, conn, testPayload(1024))
			if count := server.handler.count(); count != 1 {
				t.Fatalf("expected 1 tunnel over HTTP/3 with quic_congestion=%q, got %d", testCase.congestion, count)
			}
		})
	}
}
