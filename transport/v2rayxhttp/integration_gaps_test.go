package v2rayxhttp

// Integration tests for the XHTTP gaps that need a real peer: split up/down
// endpoints (download_settings), non-path session/seq placements and the
// server-side upload limits (sc_max_each_post_bytes, sc_max_buffered_posts and
// the session caps). The HTTP/3 stream-up and congestion-control variants live
// in integration_quic_gaps_test.go.

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/option"
)

// serveExtraListener serves the same XHTTP server (and therefore the same
// session table) on a second loopback listener. The split-endpoint tests use it
// as the download_settings address: the downlink GET dials it, while the uplink
// POSTs keep using the primary listener.
func serveExtraListener(t *testing.T, server *testXHTTPServer) *countingListener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	counting := &countingListener{Listener: listener}
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.transport.Serve(counting) }()
	t.Cleanup(func() {
		_ = server.transport.Close()
		_ = counting.Close()
		select {
		case serveErr := <-serveDone:
			if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) && !strings.Contains(serveErr.Error(), "closed") {
				t.Errorf("xhttp extra listener stopped with error: %v", serveErr)
			}
		case <-time.After(integrationTimeout):
			t.Errorf("xhttp extra listener did not stop")
		}
	})
	return counting
}

func listenerPort(t *testing.T, listener *countingListener) uint16 {
	t.Helper()
	tcpAddr, isTCP := listener.Addr().(*net.TCPAddr)
	if !isTCP {
		t.Fatalf("unexpected listener address %T", listener.Addr())
	}
	return uint16(tcpAddr.Port)
}

func assertSingleTunnel(t *testing.T, server *testXHTTPServer) {
	t.Helper()
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	if ids := server.sessionIDs(); len(ids) != 1 {
		t.Fatalf("expected 1 server session, got %d (%v)", len(ids), ids)
	}
}

// TestDownloadSettingsSplitEndpoints: with download_settings the downlink GET is
// dialed to a different server (a second loopback listener of the same inbound),
// while the uplink POSTs keep using the outer server. Both directions still have
// to meet in the same session.
func TestDownloadSettingsSplitEndpoints(t *testing.T) {
	server := startTestServer(t, &option.V2RayXHTTPOptions{Path: "/xhttp"}, nil)
	downloadListener := serveExtraListener(t, server)
	clientOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		DownloadSettings: &option.V2RayXHTTPDownloadOptions{
			ServerOptions: option.ServerOptions{
				Server:     "127.0.0.1",
				ServerPort: listenerPort(t, downloadListener),
			},
			V2RayXHTTPOptions: option.V2RayXHTTPOptions{Path: "/xhttp"},
		},
	}
	client := newTestClient(t, clientOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(4096))
	assertSingleTunnel(t, server)
	if count := downloadListener.count(); count != 1 {
		t.Fatalf("the downlink GET must be dialed through download_settings, accepted %d connections", count)
	}
	if count := server.listener.count(); count < 1 {
		t.Fatalf("the uplink POSTs must keep using the outer server, accepted %d connections", count)
	}
}

// TestDownloadSettingsTLSHTTP2SplitEndpoints is the TLS/HTTP2 variant: both
// endpoints build their own TLS config, and each direction multiplexes its
// requests on a single TCP connection.
func TestDownloadSettingsTLSHTTP2SplitEndpoints(t *testing.T) {
	serverOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
	}
	server := startTestServer(t, serverOptions, testServerTLSOptions())
	downloadListener := serveExtraListener(t, server)
	clientOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
		DownloadSettings: &option.V2RayXHTTPDownloadOptions{
			ServerOptions: option.ServerOptions{
				Server:     "127.0.0.1",
				ServerPort: listenerPort(t, downloadListener),
			},
			V2RayXHTTPOptions: option.V2RayXHTTPOptions{Path: "/xhttp"},
		},
	}
	clientOptions.DownloadSettings.TLS = testClientTLSOptions()
	client := newTestClient(t, clientOptions, testClientTLSOptions(), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(4096))
	assertSingleTunnel(t, server)
	if count := downloadListener.count(); count != 1 {
		t.Fatalf("the downlink GET must be multiplexed on one HTTP/2 connection, accepted %d", count)
	}
	if count := server.listener.count(); count != 1 {
		t.Fatalf("the uplink POSTs must be multiplexed on one HTTP/2 connection, accepted %d", count)
	}
}

// TestDownloadSettingsInheritsUploadAddress: without server/server_port the
// download endpoint falls back to the outer upload address, but still builds its
// own endpoint and config.
func TestDownloadSettingsInheritsUploadAddress(t *testing.T) {
	server := startTestServer(t, &option.V2RayXHTTPOptions{Path: "/xhttp"}, nil)
	clientOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		DownloadSettings: &option.V2RayXHTTPDownloadOptions{
			V2RayXHTTPOptions: option.V2RayXHTTPOptions{Path: "/xhttp"},
		},
	}
	client := newTestClient(t, clientOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(1024))
	assertSingleTunnel(t, server)
}

// TestSessionSeqPlacementsEcho: session_placement / seq_placement other than
// "path" are carried in cookies, headers or the query string; a completed echo
// proves the client and the server agreed on the configured key and placement,
// and that exactly one server session was created from the extracted id.
func TestSessionSeqPlacementsEcho(t *testing.T) {
	testCases := []struct {
		name             string
		mode             string
		sessionPlacement string
		sessionKey       string
		seqPlacement     string
		seqKey           string
		tls              bool
	}{
		{name: "cookie-session-path-seq", mode: ModePacketUp, sessionPlacement: PlacementCookie, seqPlacement: PlacementPath},
		{name: "header-session-header-seq", mode: ModePacketUp, sessionPlacement: PlacementHeader, seqPlacement: PlacementHeader},
		{name: "query-session-query-seq", mode: ModePacketUp, sessionPlacement: PlacementQuery, seqPlacement: PlacementQuery},
		{name: "custom-keys-query-cookie", mode: ModePacketUp, sessionPlacement: PlacementQuery, sessionKey: "x_sid", seqPlacement: PlacementCookie, seqKey: "x_seq_no"},
		{name: "stream-up-header-session", mode: ModeStreamUp, sessionPlacement: PlacementHeader},
		{name: "tls-header-session-query-seq", mode: ModePacketUp, sessionPlacement: PlacementHeader, seqPlacement: PlacementQuery, tls: true},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			xhttpOptions := &option.V2RayXHTTPOptions{
				Path:               "/xhttp",
				Mode:               testCase.mode,
				SessionPlacement:   testCase.sessionPlacement,
				SessionKey:         testCase.sessionKey,
				SeqPlacement:       testCase.seqPlacement,
				SeqKey:             testCase.seqKey,
				ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
			}
			var serverTLS *option.InboundTLSOptions
			var clientTLS *option.OutboundTLSOptions
			if testCase.tls {
				serverTLS = testServerTLSOptions()
				clientTLS = testClientTLSOptions()
			}
			server := startTestServer(t, xhttpOptions, serverTLS)
			client := newTestClient(t, xhttpOptions, clientTLS, server.addr)
			conn := client.dial(t)
			echoRoundTrip(t, conn, testPayload(2048))
			if count := server.handler.count(); count != 1 {
				t.Fatalf("expected 1 tunnel, got %d", count)
			}
			ids := server.sessionIDs()
			if len(ids) != 1 {
				t.Fatalf("expected 1 server session, got %d (%v)", len(ids), ids)
			}
			// The default session id is a UUIDv4 string: the server must have
			// extracted exactly the id the client generated.
			if id := ids[0]; len(id) != 36 || strings.Count(id, "-") != 4 {
				t.Fatalf("unexpected UUID session id %q", id)
			}
		})
	}
}

// TestPacketUpPostBytesLimit: the server bounds every packet-up POST by
// sc_max_each_post_bytes, both for a known Content-Length and for a chunked
// body, and keeps the session usable for well-sized requests afterwards.
func TestPacketUpPostBytesLimit(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		Mode:               ModePacketUp,
		XPaddingBytes:      option.XHTTPRange{From: 64, To: 64},
		ScMaxEachPostBytes: option.XHTTPRange{From: 64, To: 64},
	}
	server := startTestServer(t, xhttpOptions, nil)
	rawClient := &http.Client{Timeout: integrationTimeout}
	t.Cleanup(rawClient.CloseIdleConnections)
	baseURL := rawBaseURL(server)
	padding := testPaddingValue(64)

	downlink, err := rawClient.Get(baseURL + "post-limit?x_padding=" + padding)
	if err != nil {
		t.Fatalf("open downlink: %v", err)
	}
	mustStatusOK(t, downlink, "open downlink")
	t.Cleanup(func() { _ = downlink.Body.Close() })

	post := func(seq int, body io.Reader) *http.Response {
		t.Helper()
		requestURL := fmt.Sprintf("%spost-limit/%d?x_padding=%s", baseURL, seq, padding)
		request, requestErr := http.NewRequest(http.MethodPost, requestURL, body)
		if requestErr != nil {
			t.Fatalf("build upload request %d: %v", seq, requestErr)
		}
		response, requestErr := rawClient.Do(request)
		if requestErr != nil {
			t.Fatalf("upload seq %d: %v", seq, requestErr)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		return response
	}

	if response := post(0, strings.NewReader(strings.Repeat("a", 64))); response.StatusCode != http.StatusOK {
		t.Fatalf("a 64-byte upload must be accepted, got %s", response.Status)
	}
	// Known Content-Length above the limit.
	if response := post(1, strings.NewReader(strings.Repeat("b", 65))); response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("an oversized upload must be rejected with 413, got %s", response.Status)
	}
	// Unknown (chunked) Content-Length: the body has to be bounded while reading.
	if response := post(2, io.NopCloser(strings.NewReader(strings.Repeat("c", 65)))); response.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("an oversized chunked upload must be rejected with 413, got %s", response.Status)
	}
	// The rejected requests must not have torn the session down.
	if response := post(3, strings.NewReader(strings.Repeat("d", 64))); response.StatusCode != http.StatusOK {
		t.Fatalf("the session must survive a rejected upload, got %s", response.Status)
	}
	if ids := server.sessionIDs(); len(ids) != 1 {
		t.Fatalf("expected 1 server session, got %d (%v)", len(ids), ids)
	}
	_ = downlink.Body.Close()
	waitForCondition(t, "the server to release the session", func() bool {
		return len(server.sessionIDs()) == 0
	})
}

// TestUploadQueueOverflowTearsDownTunnel: a peer that never sends the missing
// sequence number must not grow the packet-reassembly heap without bound; the
// server tears the tunnel down with a "packet queue is too large" read error.
func TestUploadQueueOverflowTearsDownTunnel(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		Mode:               ModePacketUp,
		XPaddingBytes:      option.XHTTPRange{From: 64, To: 64},
		ScMaxBufferedPosts: 1,
	}
	handler := &echoHandler{readErrors: make(chan error, 4)}
	server := startTestServerWithHandler(t, xhttpOptions, nil, handler)
	rawClient := &http.Client{Timeout: integrationTimeout}
	t.Cleanup(rawClient.CloseIdleConnections)
	baseURL := rawBaseURL(server)
	padding := testPaddingValue(64)

	downlink, err := rawClient.Get(baseURL + "overflow-session?x_padding=" + padding)
	if err != nil {
		t.Fatalf("open downlink: %v", err)
	}
	mustStatusOK(t, downlink, "open downlink")
	t.Cleanup(func() { _ = downlink.Body.Close() })

	// Every packet is above the missing sequence 0, so it stays in the
	// reassembly heap; sc_max_buffered_posts=1 makes the third one overflow.
	for seq := 1; seq <= 3; seq++ {
		requestURL := fmt.Sprintf("%soverflow-session/%d?x_padding=%s", baseURL, seq, padding)
		request, requestErr := http.NewRequest(http.MethodPost, requestURL, strings.NewReader("x"))
		if requestErr != nil {
			t.Fatalf("build upload request %d: %v", seq, requestErr)
		}
		response, requestErr := rawClient.Do(request)
		if requestErr != nil {
			t.Fatalf("upload seq %d: %v", seq, requestErr)
		}
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("upload seq %d: unexpected status %s", seq, response.Status)
		}
	}

	select {
	case readErr := <-handler.readErrors:
		if !strings.Contains(readErr.Error(), "packet queue is too large") {
			t.Fatalf("unexpected reassembly error: %v", readErr)
		}
	case <-time.After(integrationTimeout):
		t.Fatal("the reassembly overflow did not tear down the tunnel")
	}

	// The downlink ends instead of hanging on the missing sequence number.
	downlinkDone := make(chan error, 1)
	go func() {
		_, copyErr := io.Copy(io.Discard, downlink.Body)
		downlinkDone <- copyErr
	}()
	select {
	case <-downlinkDone:
	case <-time.After(integrationTimeout):
		t.Fatal("the downlink did not end after the reassembly overflow")
	}
	waitForCondition(t, "the server to release the session", func() bool {
		return len(server.sessionIDs()) == 0
	})
}

// TestSessionCapsRejectOverTheWire: both session caps reject a new session with
// 429 while keeping the sessions that were already accepted.
func TestSessionCapsRejectOverTheWire(t *testing.T) {
	testCases := []struct {
		name      string
		configure func(server *Server)
	}{
		{
			name: "global",
			configure: func(server *Server) {
				server.maxSessions = 1
			},
		},
		{
			name: "per_source",
			configure: func(server *Server) {
				server.maxSessionsPerSource = 1
			},
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			xhttpOptions := &option.V2RayXHTTPOptions{
				Path:          "/xhttp",
				XPaddingBytes: option.XHTTPRange{From: 64, To: 64},
			}
			server := startTestServer(t, xhttpOptions, nil)
			testCase.configure(server.server)
			rawClient := &http.Client{Timeout: integrationTimeout}
			t.Cleanup(rawClient.CloseIdleConnections)
			baseURL := rawBaseURL(server)
			padding := testPaddingValue(64)

			first, err := rawClient.Get(baseURL + "session-one?x_padding=" + padding)
			if err != nil {
				t.Fatalf("open first downlink: %v", err)
			}
			mustStatusOK(t, first, "open first downlink")

			second, err := rawClient.Get(baseURL + "session-two?x_padding=" + padding)
			if err != nil {
				t.Fatalf("open second downlink: %v", err)
			}
			_ = second.Body.Close()
			if second.StatusCode != http.StatusTooManyRequests {
				t.Fatalf("a session beyond the cap must be rejected with 429, got %s", second.Status)
			}
			if ids := server.sessionIDs(); len(ids) != 1 {
				t.Fatalf("expected only the accepted session, got %d (%v)", len(ids), ids)
			}

			_ = first.Body.Close()
			waitForCondition(t, "the server to release the session", func() bool {
				return len(server.sessionIDs()) == 0
			})

			third, err := rawClient.Get(baseURL + "session-two?x_padding=" + padding)
			if err != nil {
				t.Fatalf("open downlink after release: %v", err)
			}
			mustStatusOK(t, third, "open downlink after release")
			_ = third.Body.Close()
		})
	}
}
