package v2rayxhttp

// End-to-end integration tests: a real XHTTP client and a real XHTTP server,
// both built through the package constructors, exchange data over a loopback
// TCP listener (QUIC is covered in integration_quic_test.go). The upper layer
// is a trivial echo protocol, so every byte that returns was carried by the
// transport. Only public transport behaviour, the server session accounting and
// the number of accepted TCP connections are asserted.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	boxtls "github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// integrationTimeout bounds every wait: a broken transport must fail the test
// instead of hanging it.
const integrationTimeout = 30 * time.Second

// echoHandler is the smallest possible upper layer: every byte read from the
// tunnel is written back. It also counts the tunnels the transport delivered so
// a test can prove that the round trip really reached the server.
type echoHandler struct {
	tunnels atomic.Int64
	// readErrors, when set, receives the error a tunnel's copy loop ended with,
	// so a test can assert on the server-side failure the transport reported.
	readErrors chan error
}

func (h *echoHandler) NewConnectionEx(ctx context.Context, conn net.Conn, source M.Socksaddr, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	h.tunnels.Add(1)
	go func() {
		defer onClose(nil)
		_, copyErr := io.Copy(conn, conn)
		if copyErr != nil && h.readErrors != nil {
			select {
			case h.readErrors <- copyErr:
			default:
			}
		}
		_ = conn.Close()
	}()
}

func (h *echoHandler) count() int { return int(h.tunnels.Load()) }

// countingListener records how many TCP connections the server accepted, which
// is how the XMUX tests observe connection reuse.
type countingListener struct {
	net.Listener
	accepted atomic.Int64
}

func (l *countingListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.accepted.Add(1)
	return conn, nil
}

func (l *countingListener) count() int { return int(l.accepted.Load()) }

type testXHTTPServer struct {
	transport adapter.V2RayServerTransport
	server    *Server
	handler   *echoHandler
	listener  *countingListener
	addr      M.Socksaddr
}

func (s *testXHTTPServer) sessionIDs() []string {
	var ids []string
	s.server.sessions.Range(func(key, value any) bool {
		ids = append(ids, key.(string))
		return true
	})
	return ids
}

func testServerTLSOptions(alpn ...string) *option.InboundTLSOptions {
	return &option.InboundTLSOptions{
		Enabled:  true,
		Insecure: true,
		ALPN:     alpn,
	}
}

func testClientTLSOptions(alpn ...string) *option.OutboundTLSOptions {
	return &option.OutboundTLSOptions{
		Enabled:    true,
		Insecure:   true,
		ServerName: "localhost",
		ALPN:       alpn,
	}
}

// startTestServer serves a real XHTTP inbound on a loopback TCP listener. With
// TLS options the listener is wrapped exactly like production: the transport
// constructor owns the TLS config and wraps the listener in Serve.
func startTestServer(t *testing.T, xhttpOptions *option.V2RayXHTTPOptions, tlsOptions *option.InboundTLSOptions) *testXHTTPServer {
	t.Helper()
	return startTestServerWithHandler(t, xhttpOptions, tlsOptions, &echoHandler{})
}

// startTestServerWithHandler is startTestServer with a caller-supplied echo
// handler, for tests that need to observe what the transport handed up.
func startTestServerWithHandler(t *testing.T, xhttpOptions *option.V2RayXHTTPOptions, tlsOptions *option.InboundTLSOptions, handler *echoHandler) *testXHTTPServer {
	t.Helper()
	serverCtx, cancelServer := context.WithCancel(context.Background())
	t.Cleanup(cancelServer)
	var serverTLS boxtls.ServerConfig
	if tlsOptions != nil {
		createdTLS, err := boxtls.NewServer(serverCtx, logger.NOP(), *tlsOptions)
		if err != nil {
			t.Fatalf("create server TLS config: %v", err)
		}
		serverTLS = createdTLS
		if serverTLS != nil {
			if err = serverTLS.Start(); err != nil {
				t.Fatalf("start server TLS config: %v", err)
			}
			t.Cleanup(func() { _ = serverTLS.Close() })
		}
	}
	transport, err := NewServer(serverCtx, logger.NOP(), xhttpOptions, serverTLS, handler)
	if err != nil {
		t.Fatalf("create xhttp server: %v", err)
	}
	server, ok := transport.(*Server)
	if !ok {
		t.Fatalf("unexpected xhttp server type %T", transport)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	counting := &countingListener{Listener: listener}
	serveDone := make(chan error, 1)
	go func() { serveDone <- transport.Serve(counting) }()
	created := &testXHTTPServer{
		transport: transport,
		server:    server,
		handler:   handler,
		listener:  counting,
		addr:      M.SocksaddrFromNet(counting.Addr()),
	}
	t.Cleanup(func() { created.close(t, serveDone) })
	return created
}

func (s *testXHTTPServer) close(t *testing.T, serveDone <-chan error) {
	t.Helper()
	_ = s.transport.Close()
	_ = s.listener.Close()
	select {
	case err := <-serveDone:
		if err != nil && !errors.Is(err, http.ErrServerClosed) && !strings.Contains(err.Error(), "closed") {
			t.Errorf("xhttp server stopped with error: %v", err)
		}
	case <-time.After(integrationTimeout):
		t.Errorf("xhttp server did not stop")
	}
}

type testXHTTPClient struct {
	transport adapter.V2RayClientTransport
}

func newTestClient(t *testing.T, xhttpOptions *option.V2RayXHTTPOptions, tlsOptions *option.OutboundTLSOptions, serverAddr M.Socksaddr) *testXHTTPClient {
	t.Helper()
	clientCtx, cancelClient := context.WithCancel(context.Background())
	t.Cleanup(cancelClient)
	var clientTLS boxtls.Config
	if tlsOptions != nil {
		createdTLS, err := boxtls.NewClient(clientCtx, logger.NOP(), tlsOptions.ServerName, *tlsOptions)
		if err != nil {
			t.Fatalf("create client TLS config: %v", err)
		}
		clientTLS = createdTLS
	}
	transport, err := NewClient(clientCtx, N.SystemDialer, serverAddr, xhttpOptions, clientTLS)
	if err != nil {
		t.Fatalf("create xhttp client: %v", err)
	}
	t.Cleanup(func() { _ = transport.Close() })
	return &testXHTTPClient{transport: transport}
}

func (c *testXHTTPClient) dial(t *testing.T) net.Conn {
	t.Helper()
	dialCtx, cancelDial := context.WithTimeout(context.Background(), integrationTimeout)
	defer cancelDial()
	conn, err := c.transport.DialContext(dialCtx)
	if err != nil {
		t.Fatalf("xhttp dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func testPayload(size int) []byte {
	alphabet := "abcdefghijklmnopqrstuvwxyz"
	payload := make([]byte, size)
	for index := range payload {
		payload[index] = alphabet[index%len(alphabet)]
	}
	return payload
}

// echoRoundTrip writes the payload while reading the echo concurrently, so a
// full duplex tunnel cannot deadlock on a large payload.
func echoRoundTrip(t *testing.T, conn net.Conn, payload []byte) {
	t.Helper()
	if err := conn.SetDeadline(time.Now().Add(integrationTimeout)); err != nil {
		t.Fatalf("set deadline: %v", err)
	}
	writeDone := make(chan error, 1)
	go func() {
		_, writeErr := conn.Write(payload)
		writeDone <- writeErr
	}()
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, echoed); err != nil {
		t.Fatalf("read %d echoed bytes: %v", len(payload), err)
	}
	if err := <-writeDone; err != nil {
		t.Fatalf("write %d bytes: %v", len(payload), err)
	}
	for index := range echoed {
		if echoed[index] != payload[index] {
			t.Fatalf("echo mismatch at byte %d: sent %q, received %q", index, payload[index], echoed[index])
		}
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		t.Fatalf("clear deadline: %v", err)
	}
}

func waitForCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(integrationTimeout)
	for {
		if condition() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func rawBaseURL(server *testXHTTPServer) string {
	return "http://" + server.listener.Addr().String() + "/xhttp/"
}

func testPaddingValue(size int) string {
	return strings.Repeat("X", size)
}

func mustStatusOK(t *testing.T, response *http.Response, request string) {
	t.Helper()
	if response.StatusCode != http.StatusOK {
		_ = response.Body.Close()
		t.Fatalf("%s: unexpected status %s", request, response.Status)
	}
}

// TestHTTP1PacketUpEcho covers the plaintext HTTP/1.1 packet-up path: the GET
// downlink uses a fresh connection per tunnel, the POST uplink uses the
// hand-written HTTP/1.1 upload pool, and the server reassembles the packets.
func TestHTTP1PacketUpEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:                 "/xhttp",
		ScMaxEachPostBytes:   option.XHTTPRange{From: 1024, To: 1024},
		ScMinPostsIntervalMs: option.XHTTPRange{From: 1, To: 1},
	}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	// Two batches, each larger than sc_max_each_post_bytes, so every batch is
	// split into several POST requests.
	echoRoundTrip(t, conn, testPayload(4096))
	echoRoundTrip(t, conn, testPayload(1536))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	ids := server.sessionIDs()
	if len(ids) != 1 {
		t.Fatalf("expected 1 server session, got %d (%v)", len(ids), ids)
	}
	// The default session id is a UUIDv4 string chosen by the client and used
	// by both directions to find the same server session.
	if id := ids[0]; len(id) != 36 || strings.Count(id, "-") != 4 {
		t.Fatalf("unexpected UUID session id %q", id)
	}
	if count := server.listener.count(); count < 2 {
		t.Fatalf("HTTP/1.1 must use separate connections for the downlink and the uploads, accepted %d", count)
	}
}

// TestHTTP1PacketUpObfsPaddingSessionTableEcho covers x_padding_obfs_mode with a
// tokenish padding at the header placement and a custom session id alphabet:
// the server rejects any request without valid padding, so a completed echo
// means the client generated padding the server accepted, and the session id in
// the path was generated from the configured table.
func TestHTTP1PacketUpObfsPaddingSessionTableEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		XPaddingObfsMode:   true,
		XPaddingPlacement:  PlacementHeader,
		XPaddingMethod:     string(PaddingMethodTokenish),
		XPaddingBytes:      option.XHTTPRange{From: 128, To: 256},
		SessionIDTable:     "hex",
		SessionIDLength:    option.XHTTPRange{From: 16, To: 24},
		ScMaxEachPostBytes: option.XHTTPRange{From: 512, To: 512},
	}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(3000))
	ids := server.sessionIDs()
	if len(ids) != 1 {
		t.Fatalf("expected 1 server session, got %d (%v)", len(ids), ids)
	}
	id := ids[0]
	if len(id) < 16 || len(id) > 24 {
		t.Fatalf("session id %q has length %d, expected 16..24 from session_id_length", id, len(id))
	}
	for _, character := range id {
		if !strings.ContainsRune("0123456789abcdef", character) {
			t.Fatalf("session id %q contains %q, expected the hex alphabet", id, character)
		}
	}
}

// TestTLSHTTP2PacketUpEcho covers the TLS + HTTP/2 path. The single accepted TCP
// connection proves that the stream-down GET and all packet-up POSTs really were
// multiplexed as HTTP/2 streams instead of falling back to HTTP/1.1.
func TestTLSHTTP2PacketUpEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:                 "/xhttp",
		ScMaxEachPostBytes:   option.XHTTPRange{From: 1024, To: 1024},
		ScMinPostsIntervalMs: option.XHTTPRange{From: 1, To: 1},
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions())
	client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(4096))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	if count := server.listener.count(); count != 1 {
		t.Fatalf("HTTP/2 must carry the downlink and every upload on one TCP connection, accepted %d", count)
	}
}

// TestTLSHTTP2StreamUpEcho covers stream-up over HTTP/2: a stream-down GET and a
// long-lived stream-up POST that carry one direction each.
func TestTLSHTTP2StreamUpEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Mode: ModeStreamUp,
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions())
	client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(2048))
	echoRoundTrip(t, conn, testPayload(512))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	if count := server.listener.count(); count != 1 {
		t.Fatalf("stream-up over HTTP/2 must use one TCP connection, accepted %d", count)
	}
}

// TestTLSHTTP2StreamOneEcho covers stream-one over HTTP/2: one request carries
// both directions.
func TestTLSHTTP2StreamOneEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Mode: ModeStreamOne,
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions())
	client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(2048))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	if count := server.listener.count(); count != 1 {
		t.Fatalf("stream-one over HTTP/2 must use one TCP connection, accepted %d", count)
	}
}

// TestTLSHTTP1PacketUpEcho covers HTTP/1.1 negotiated through TLS ALPN, which is
// the only way to reach the HTTP/1.1 upload pool on a TLS inbound.
func TestTLSHTTP1PacketUpEcho(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions("http/1.1"))
	client := newTestClient(t, xhttpOptions, testClientTLSOptions("http/1.1"), server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(3000))
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected 1 tunnel, got %d", count)
	}
	if count := server.listener.count(); count < 2 {
		t.Fatalf("HTTP/1.1 over TLS must use separate connections for the downlink and the uploads, accepted %d", count)
	}
}

// TestXPaddingObfsPlacementsEcho runs a full round trip for every placement the
// padding obfuscation supports. The server validates the padding of every
// single request, so a completed echo proves that the client put a correctly
// sized padding at the configured position using the configured method.
func TestXPaddingObfsPlacementsEcho(t *testing.T) {
	placements := []string{PlacementHeader, PlacementCookie, PlacementQuery}
	methods := []string{string(PaddingMethodRepeatX), string(PaddingMethodTokenish)}
	for _, placement := range placements {
		for _, method := range methods {
			t.Run(placement+"-"+method, func(t *testing.T) {
				xhttpOptions := &option.V2RayXHTTPOptions{
					Path:              "/xhttp",
					XPaddingObfsMode:  true,
					XPaddingPlacement: placement,
					XPaddingMethod:    method,
					XPaddingBytes:     option.XHTTPRange{From: 64, To: 64},
				}
				server := startTestServer(t, xhttpOptions, nil)
				client := newTestClient(t, xhttpOptions, nil, server.addr)
				conn := client.dial(t)
				echoRoundTrip(t, conn, testPayload(1024))
			})
		}
	}
}

// TestXPaddingRequiredForEveryRequest asserts the server side of the padding
// contract at the HTTP level: padding is mandatory and has to be inside
// x_padding_bytes, while a valid request gets a padded response.
func TestXPaddingRequiredForEveryRequest(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:          "/xhttp",
		XPaddingBytes: option.XHTTPRange{From: 48, To: 48},
	}
	server := startTestServer(t, xhttpOptions, nil)
	rawClient := &http.Client{Timeout: integrationTimeout}
	t.Cleanup(rawClient.CloseIdleConnections)
	baseURL := rawBaseURL(server)

	request, err := http.NewRequest(http.MethodGet, baseURL+"no-padding", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	response, err := rawClient.Do(request)
	if err != nil {
		t.Fatalf("request without padding: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("a request without padding must be rejected, got %s", response.Status)
	}

	request, err = http.NewRequest(http.MethodGet, baseURL+"short-padding?x_padding="+testPaddingValue(3), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	response, err = rawClient.Do(request)
	if err != nil {
		t.Fatalf("request with short padding: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("a request with out-of-range padding must be rejected, got %s", response.Status)
	}
	if ids := server.sessionIDs(); len(ids) != 0 {
		t.Fatalf("rejected requests must not allocate sessions, got %v", ids)
	}

	request, err = http.NewRequest(http.MethodGet, baseURL+"valid-padding?x_padding="+testPaddingValue(48), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	response, err = rawClient.Do(request)
	if err != nil {
		t.Fatalf("request with valid padding: %v", err)
	}
	mustStatusOK(t, response, "request with valid padding")
	if padding := response.Header.Get("X-Padding"); len(padding) != 48 {
		_ = response.Body.Close()
		t.Fatalf("response padding has length %d, expected 48", len(padding))
	}
	_ = response.Body.Close()
	waitForCondition(t, "the downlink session", func() bool {
		return len(server.sessionIDs()) == 1
	})
}

// TestPacketUpUploadQueueReordersRequests posts packet-up payloads out of order
// with plain HTTP requests and reads them back through the downlink: the server
// upload queue has to reassemble them by sequence number.
func TestPacketUpUploadQueueReordersRequests(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path:               "/xhttp",
		XPaddingBytes:      option.XHTTPRange{From: 64, To: 64},
		ScMaxBufferedPosts: 8,
	}
	server := startTestServer(t, xhttpOptions, nil)
	rawClient := &http.Client{Timeout: integrationTimeout}
	t.Cleanup(rawClient.CloseIdleConnections)
	baseURL := rawBaseURL(server)
	padding := testPaddingValue(64)

	packets := []struct {
		seq     int
		payload string
	}{
		{seq: 2, payload: "two"},
		{seq: 0, payload: "zero"},
		{seq: 1, payload: "one"},
	}
	for _, packetToSend := range packets {
		uploadURL := fmt.Sprintf("%supload-session/%d?x_padding=%s", baseURL, packetToSend.seq, padding)
		request, err := http.NewRequest(http.MethodPost, uploadURL, strings.NewReader(packetToSend.payload))
		if err != nil {
			t.Fatalf("build upload request: %v", err)
		}
		response, err := rawClient.Do(request)
		if err != nil {
			t.Fatalf("upload seq %d: %v", packetToSend.seq, err)
		}
		mustStatusOK(t, response, fmt.Sprintf("upload seq %d", packetToSend.seq))
		_, _ = io.Copy(io.Discard, response.Body)
		_ = response.Body.Close()
	}

	downlinkURL := baseURL + "upload-session?x_padding=" + padding
	response, err := rawClient.Get(downlinkURL)
	if err != nil {
		t.Fatalf("open downlink: %v", err)
	}
	defer response.Body.Close()
	mustStatusOK(t, response, "open downlink")
	reassembled := make([]byte, len("zeroonetwo"))
	if _, err = io.ReadFull(response.Body, reassembled); err != nil {
		t.Fatalf("read reassembled upload: %v", err)
	}
	if string(reassembled) != "zeroonetwo" {
		t.Fatalf("upload queue did not reorder packets by sequence: %q", reassembled)
	}
}

// TestXMUXMaxConnectionsReusesOneConnection: max_connections=1 has to keep all
// tunnel traffic on a single underlying HTTP/2 connection.
//
// The tunnels stay open on purpose: Close cancels the context of the last
// in-flight packet-up POST, and the client (like upstream Xray) marks the shared
// connection closed when a POST is canceled, so a close before the next dial
// would race the reuse assertion. Keeping every tunnel open observes the same
// bound without that race.
func TestXMUXMaxConnectionsReusesOneConnection(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Xmux: &option.V2RayXHTTPXmuxOptions{
			MaxConnections: option.XHTTPRange{From: 1, To: 1},
		},
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions())
	client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
	for round := 0; round < 3; round++ {
		conn := client.dial(t)
		echoRoundTrip(t, conn, testPayload(256))
		if count := server.listener.count(); count != 1 {
			t.Fatalf("max_connections=1 must multiplex %d tunnels on one TCP connection, accepted %d", round+1, count)
		}
	}
	if count := server.handler.count(); count != 3 {
		t.Fatalf("expected 3 tunnels, got %d", count)
	}
}

// TestXMUXMaxConcurrencyOpensSecondConnection: with max_concurrency=1 a busy
// underlying connection is not reused, and a released one is.
func TestXMUXMaxConcurrencyOpensSecondConnection(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Xmux: &option.V2RayXHTTPXmuxOptions{
			MaxConcurrency: option.XHTTPRange{From: 1, To: 1},
		},
	}
	server := startTestServer(t, xhttpOptions, testServerTLSOptions())
	client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
	firstConn := client.dial(t)
	echoRoundTrip(t, firstConn, testPayload(256))
	secondConn := client.dial(t)
	echoRoundTrip(t, secondConn, testPayload(256))
	if count := server.listener.count(); count != 2 {
		t.Fatalf("max_concurrency=1 with a busy connection must open a second one, accepted %d", count)
	}
	if err := firstConn.Close(); err != nil {
		t.Fatalf("close first tunnel: %v", err)
	}
	waitForCondition(t, "the server to release the first tunnel", func() bool {
		return len(server.sessionIDs()) == 1
	})
	thirdConn := client.dial(t)
	echoRoundTrip(t, thirdConn, testPayload(256))
	if count := server.listener.count(); count != 2 {
		t.Fatalf("a released connection must be reused instead of opening a third, accepted %d", count)
	}
}

// TestXMUXConnectionReuseLimits: c_max_reuse_times bounds the number of tunnels
// per connection, h_max_request_times bounds the number of HTTP requests.
func TestXMUXConnectionReuseLimits(t *testing.T) {
	t.Run("c_max_reuse_times", func(t *testing.T) {
		xhttpOptions := &option.V2RayXHTTPOptions{
			Path: "/xhttp",
			Xmux: &option.V2RayXHTTPXmuxOptions{
				CMaxReuseTimes: option.XHTTPRange{From: 1, To: 1},
			},
		}
		server := startTestServer(t, xhttpOptions, testServerTLSOptions())
		client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
		for round := 0; round < 2; round++ {
			conn := client.dial(t)
			echoRoundTrip(t, conn, testPayload(256))
			if err := conn.Close(); err != nil {
				t.Fatalf("close tunnel %d: %v", round, err)
			}
		}
		if count := server.listener.count(); count != 2 {
			t.Fatalf("c_max_reuse_times=1 must use a new connection for the second tunnel, accepted %d", count)
		}
	})
	t.Run("h_max_request_times", func(t *testing.T) {
		xhttpOptions := &option.V2RayXHTTPOptions{
			Path:               "/xhttp",
			ScMaxEachPostBytes: option.XHTTPRange{From: 1024, To: 1024},
			Xmux: &option.V2RayXHTTPXmuxOptions{
				MaxConnections:   option.XHTTPRange{From: 4, To: 4},
				HMaxRequestTimes: option.XHTTPRange{From: 1, To: 1},
			},
		}
		server := startTestServer(t, xhttpOptions, testServerTLSOptions())
		client := newTestClient(t, xhttpOptions, testClientTLSOptions(), server.addr)
		conn := client.dial(t)
		echoRoundTrip(t, conn, testPayload(3000))
		// One downlink plus at least two uploads, each bound to a new connection.
		if count := server.listener.count(); count < 2 {
			t.Fatalf("h_max_request_times=1 must rotate connections during the upload, accepted %d", count)
		}
	})
}

// TestCloseCancelsPendingRead: closing a tunnel has to unblock a pending Read and
// reject further writes instead of leaving the reader hanging on the HTTP body.
func TestCloseCancelsPendingRead(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{Path: "/xhttp"}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(512))

	readResult := make(chan error, 1)
	go func() {
		buffer := make([]byte, 32)
		_, readErr := conn.Read(buffer)
		readResult <- readErr
	}()
	time.Sleep(50 * time.Millisecond)
	if err := conn.Close(); err != nil {
		t.Logf("close tunnel: %v", err)
	}
	select {
	case err := <-readResult:
		if err == nil {
			t.Fatal("a pending read must fail once the tunnel is closed")
		}
	case <-time.After(integrationTimeout):
		t.Fatal("Close did not unblock the pending read")
	}
	if _, err := conn.Write([]byte("late")); err == nil {
		t.Fatal("a write on a closed tunnel must fail")
	}
}

// TestCloseReleasesServerSession: the server keeps a session per tunnel, and the
// session must be released as soon as the client closes the tunnel.
func TestCloseReleasesServerSession(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{Path: "/xhttp"}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(512))
	waitForCondition(t, "the server session", func() bool {
		return len(server.sessionIDs()) == 1
	})
	if err := conn.Close(); err != nil {
		t.Logf("close tunnel: %v", err)
	}
	waitForCondition(t, "the server to release the session", func() bool {
		return len(server.sessionIDs()) == 0
	})
	if count := server.handler.count(); count != 1 {
		t.Fatalf("expected exactly 1 tunnel, got %d", count)
	}
}

// TestPacketUpUplinkDataPlacementsEcho covers the three packet-up uplink data
// placements: the payload travels in the request body (auto), in X-Data-N
// headers, or in x_data_N cookies, base64 encoded in chunks and reassembled by
// the server.
func TestPacketUpUplinkDataPlacementsEcho(t *testing.T) {
	for _, placement := range []string{PlacementAuto, PlacementHeader, PlacementCookie} {
		t.Run(placement, func(t *testing.T) {
			xhttpOptions := &option.V2RayXHTTPOptions{
				Path:                "/xhttp",
				Mode:                ModePacketUp,
				UplinkDataPlacement: placement,
				ScMaxEachPostBytes:  option.XHTTPRange{From: 1024, To: 1024},
				ScMinPostsIntervalMs: option.XHTTPRange{
					From: 1,
					To:   1,
				},
			}
			server := startTestServer(t, xhttpOptions, nil)
			client := newTestClient(t, xhttpOptions, nil, server.addr)
			conn := client.dial(t)
			echoRoundTrip(t, conn, testPayload(2048))
			if count := server.handler.count(); count != 1 {
				t.Fatalf("expected 1 tunnel, got %d", count)
			}
		})
	}
}

// TestHostOptionIsSentAndValidated covers the host option on both ends: the
// client sends the configured Host header and the server only accepts requests
// for its configured hosts.
func TestHostOptionIsSentAndValidated(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{
		Path: "/xhttp",
		Host: []string{"example.com"},
	}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(512))

	rawClient := &http.Client{Timeout: integrationTimeout}
	t.Cleanup(rawClient.CloseIdleConnections)
	request, err := http.NewRequest(http.MethodGet, rawBaseURL(server)+"host-session?x_padding="+testPaddingValue(200), nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	request.Host = "other.example.com"
	response, err := rawClient.Do(request)
	if err != nil {
		t.Fatalf("request with a foreign Host: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("a request for a foreign Host must be rejected, got %s", response.Status)
	}
}

// TestReadDeadlineClosesTunnel: HTTP bodies have no native deadline, so the
// transport simulates one by closing the tunnel when it fires. A pending read
// must report a timeout, and the tunnel must stay unusable.
func TestReadDeadlineClosesTunnel(t *testing.T) {
	xhttpOptions := &option.V2RayXHTTPOptions{Path: "/xhttp"}
	server := startTestServer(t, xhttpOptions, nil)
	client := newTestClient(t, xhttpOptions, nil, server.addr)
	conn := client.dial(t)
	echoRoundTrip(t, conn, testPayload(256))
	if err := conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	readErr := make(chan error, 1)
	go func() {
		buffer := make([]byte, 16)
		_, err := conn.Read(buffer)
		readErr <- err
	}()
	select {
	case err := <-readErr:
		if err == nil {
			t.Fatal("a read after the deadline must fail")
		}
		timeoutErr, isTimeout := err.(interface{ Timeout() bool })
		if !isTimeout || !timeoutErr.Timeout() {
			t.Fatalf("read error %v does not report a timeout", err)
		}
		if !errors.Is(err, errDeadline) {
			t.Fatalf("read error %v does not wrap the deadline error", err)
		}
	case <-time.After(integrationTimeout):
		t.Fatal("the read deadline did not unblock the pending read")
	}
	if _, err := conn.Write([]byte("after")); err == nil {
		t.Fatal("the tunnel must be unusable after the deadline fired")
	}
}
