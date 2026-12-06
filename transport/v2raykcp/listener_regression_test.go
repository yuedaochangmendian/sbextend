package v2raykcp

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	aTLS "github.com/sagernet/sing/common/tls"
)

// recordingHandler accepts handshaken connections without consuming them.
type recordingHandler struct {
	access  sync.Mutex
	conns   []net.Conn
	started chan struct{}
}

func newRecordingHandler() *recordingHandler {
	return &recordingHandler{started: make(chan struct{}, 16)}
}

func (h *recordingHandler) NewConnectionEx(ctx context.Context, conn net.Conn, source M.Socksaddr, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	h.access.Lock()
	h.conns = append(h.conns, conn)
	h.access.Unlock()
	select {
	case h.started <- struct{}{}:
	default:
	}
}

func newTestKCPServer(t *testing.T, tlsConfig aTLS.ServerConfig, handler *recordingHandler) (*Server, *net.UDPConn) {
	t.Helper()
	udpConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	transport, err := NewServer(context.Background(), logger.NOP(), option.V2RayKCPOptions{}, tlsConfig, handler)
	if err != nil {
		udpConn.Close()
		t.Fatal(err)
	}
	server := transport.(*Server)
	server.listener = udpConn
	// Tests craft raw segments; disable the default obfuscation layer so the
	// datagrams can be built without duplicating the authenticator.
	server.security = nil
	t.Cleanup(func() { _ = server.Close() })
	return server, udpConn
}

func buildDataPacket(conv uint16, number uint32, payload []byte) []byte {
	segment := NewDataSegment()
	segment.Conv = conv
	segment.Number = number
	segment.Data().Write(payload)
	packet := make([]byte, segment.ByteSize())
	segment.Serialize(packet)
	segment.Release()
	return packet
}

// sentinelServerConfig fakes just enough of a TLS server config: the
// "handshake" reads the ClientHello bytes straight from the connection.
type sentinelServerConfig struct {
	payload []byte
	seen    chan []byte
	timeout time.Duration
}

func (c *sentinelServerConfig) ServerName() string                        { return "" }
func (c *sentinelServerConfig) SetServerName(string)                      {}
func (c *sentinelServerConfig) NextProtos() []string                      { return nil }
func (c *sentinelServerConfig) SetNextProtos([]string)                    {}
func (c *sentinelServerConfig) HandshakeTimeout() time.Duration           { return c.timeout }
func (c *sentinelServerConfig) SetHandshakeTimeout(timeout time.Duration) { c.timeout = timeout }
func (c *sentinelServerConfig) STDConfig() (*aTLS.STDConfig, error)       { return nil, os.ErrInvalid }
func (c *sentinelServerConfig) Client(net.Conn) (aTLS.Conn, error)        { return nil, os.ErrInvalid }
func (c *sentinelServerConfig) Clone() aTLS.Config                        { return c }
func (c *sentinelServerConfig) Start() error                              { return nil }
func (c *sentinelServerConfig) Close() error                              { return nil }

func (c *sentinelServerConfig) Server(conn net.Conn) (aTLS.Conn, error) {
	return &sentinelConn{Conn: conn, config: c}, nil
}

type sentinelConn struct {
	net.Conn
	config *sentinelServerConfig
}

func (c *sentinelConn) NetConn() net.Conn                     { return c.Conn }
func (c *sentinelConn) ConnectionState() aTLS.ConnectionState { return aTLS.ConnectionState{} }

func (c *sentinelConn) HandshakeContext(ctx context.Context) error {
	buffer := make([]byte, len(c.config.payload))
	_, err := io.ReadFull(c.Conn, buffer)
	if err != nil {
		return err
	}
	c.config.seen <- buffer
	return nil
}

// The datagram that creates a session must feed the TLS handshake: the
// handshake reads the ClientHello from the same KCP connection.
func TestHandlePacketDeliversFirstDatagramBeforeTLSHandshake(t *testing.T) {
	payload := []byte("client-hello-in-first-datagram")
	tlsConfig := &sentinelServerConfig{
		payload: payload,
		seen:    make(chan []byte, 1),
		timeout: 3 * time.Second,
	}
	handler := newRecordingHandler()
	server, _ := newTestKCPServer(t, tlsConfig, handler)
	go server.handlePacket(buildDataPacket(9, 0, payload), &net.UDPAddr{IP: net.IPv4(192, 0, 2, 2), Port: 40001})
	select {
	case got := <-tlsConfig.seen:
		if !bytes.Equal(got, payload) {
			t.Fatalf("handshake read %q, want %q", got, payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("TLS handshake could not read the first datagram: Input must run before ServerHandshake")
	}
	select {
	case <-handler.started:
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not started after a successful handshake")
	}
}

func TestDuplicateSessionLoserDoesNotDestroyWinner(t *testing.T) {
	server, udpConn := newTestKCPServer(t, nil, newRecordingHandler())
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()

	connID := ConnectionID{Remote: "192.0.2.10", Port: 40000, Conv: 77}
	remoteAddr := peer.LocalAddr().(*net.UDPAddr)
	meta := ConnMetadata{LocalAddr: udpConn.LocalAddr(), RemoteAddr: remoteAddr, Conversation: connID.Conv}

	newWriter := func() *serverPacketWriter {
		header, headerErr := server.config.GetPacketHeader()
		if headerErr != nil {
			t.Fatal(headerErr)
		}
		return &serverPacketWriter{
			conn:       udpConn,
			remoteAddr: remoteAddr,
			server:     server,
			connID:     connID,
			header:     header,
		}
	}

	winnerWriter := newWriter()
	winner := NewConnection(meta, winnerWriter, winnerWriter, server.config)
	winnerWriter.kcpConn = winner
	winnerWriter.registered.Store(true)
	server.sessions.Store(connID, winner)
	server.sessionCount.Store(1)

	// This is what handlePacket does with the loser of a registration race:
	// close it without ever starting its keepalive.
	loserWriter := newWriter()
	loser := NewConnection(meta, loserWriter, loserWriter, server.config)
	_ = loser.Close()
	_ = loserWriter.Close()

	if _, loaded := server.sessions.Load(connID); !loaded {
		t.Fatal("the duplicate-session loser removed the winner session")
	}
	if len(loser.pingUpdater.notifier) != 0 {
		t.Fatal("the loser keepalive was started; it would emit CommandTerminate")
	}
	_ = peer.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
	buffer := make([]byte, 64)
	if n, _, err := peer.ReadFrom(buffer); err == nil {
		t.Fatalf("the loser sent a %d-byte datagram to the peer", n)
	}

	_ = winnerWriter.Close()
	if _, loaded := server.sessions.Load(connID); loaded {
		t.Fatal("the registered session was not removed by its own writer")
	}
	if count := server.sessionCount.Load(); count != 0 {
		t.Fatalf("session quota = %d after release, want 0", count)
	}
}

func TestSessionWriterOnlyDeletesItsOwnEntry(t *testing.T) {
	server, udpConn := newTestKCPServer(t, nil, newRecordingHandler())
	connID := ConnectionID{Remote: "192.0.2.11", Port: 40001, Conv: 78}
	remoteAddr := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 9}
	meta := ConnMetadata{LocalAddr: udpConn.LocalAddr(), RemoteAddr: remoteAddr, Conversation: connID.Conv}
	winnerWriter := &serverPacketWriter{conn: udpConn, remoteAddr: remoteAddr, server: server, connID: connID}
	winner := NewConnection(meta, winnerWriter, winnerWriter, server.config)
	winnerWriter.kcpConn = winner
	winnerWriter.registered.Store(true)
	server.sessions.Store(connID, winner)
	server.sessionCount.Store(1)

	staleWriter := &serverPacketWriter{conn: udpConn, remoteAddr: remoteAddr, server: server, connID: connID}
	staleWriter.kcpConn = NewConnection(meta, staleWriter, staleWriter, server.config)
	staleWriter.registered.Store(true)
	_ = staleWriter.Close()
	if _, loaded := server.sessions.Load(connID); !loaded {
		t.Fatal("a stale writer deleted the registered winner")
	}
}

func TestHandlePacketEnforcesSessionCap(t *testing.T) {
	server, _ := newTestKCPServer(t, nil, newRecordingHandler())
	server.maxSessions = 2
	for conv := uint16(1); conv <= 5; conv++ {
		remoteAddr := &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 10000 + int(conv)}
		server.handlePacket(buildDataPacket(conv, 0, []byte("payload")), remoteAddr)
	}
	if count := server.sessionCount.Load(); count != 2 {
		t.Fatalf("session quota = %d, want 2", count)
	}
	sessions := 0
	server.sessions.Range(func(_, _ any) bool {
		sessions++
		return true
	})
	if sessions != 2 {
		t.Fatalf("stored sessions = %d, want 2", sessions)
	}
}
