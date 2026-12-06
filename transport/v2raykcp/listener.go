package v2raykcp

import (
	"context"
	"crypto/cipher"
	"crypto/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/tls"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/buf"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

var _ adapter.V2RayServerTransport = (*Server)(nil)

type Server struct {
	ctx        context.Context
	logger     logger.ContextLogger
	config     *Config
	tlsConfig  tls.ServerConfig
	handler    adapter.V2RayServerTransportHandler
	listener   *net.UDPConn
	sessions   sync.Map // map[ConnectionID]*Connection
	security   cipher.AEAD
	headerSize int

	// Bounds on unauthenticated work: every datagram is attacker-controlled,
	// so goroutines, TLS handshakes and sessions all need a hard cap.
	sessionCount   atomic.Int64
	maxSessions    int64
	packetSlots    chan struct{}
	handshakeSlots chan struct{}
	lastLimitLog   atomic.Int64
}

type ConnectionID struct {
	Remote string
	Port   uint16
	Conv   uint16
}

const (
	// defaultMaxSessions bounds live KCP sessions (each holds two updater
	// goroutines) so an unauthenticated datagram flood cannot grow the map.
	defaultMaxSessions = 1024
	// defaultMaxHandshakes bounds concurrent TLS handshakes; a handshake can
	// take seconds and must not be started for every spoofed source.
	defaultMaxHandshakes = 64
	// defaultMaxPacketWorkers bounds per-datagram handler goroutines.
	defaultMaxPacketWorkers = 256
)

func NewServer(
	ctx context.Context,
	logger logger.ContextLogger,
	options option.V2RayKCPOptions,
	tlsConfig tls.ServerConfig,
	handler adapter.V2RayServerTransportHandler,
) (adapter.V2RayServerTransport, error) {
	config := NewConfig(options)
	security, err := config.GetSecurity()
	if err != nil {
		return nil, E.Cause(err, "get security")
	}

	return &Server{
		ctx:            ctx,
		logger:         logger,
		config:         config,
		tlsConfig:      tlsConfig,
		handler:        handler,
		security:       security,
		headerSize:     HeaderSize(config.GetHeaderType()),
		maxSessions:    defaultMaxSessions,
		packetSlots:    make(chan struct{}, defaultMaxPacketWorkers),
		handshakeSlots: make(chan struct{}, defaultMaxHandshakes),
	}, nil
}

func (s *Server) Network() []string {
	return []string{N.NetworkUDP}
}

func (s *Server) Serve(listener net.Listener) error {
	return E.New("KCP server requires ServePacket")
}

func (s *Server) ServePacket(listener net.PacketConn) error {
	udpConn, ok := listener.(*net.UDPConn)
	if !ok {
		return E.New("KCP requires UDP listener")
	}

	s.listener = udpConn
	s.logger.Info("KCP server started")
	if s.packetSlots == nil {
		s.packetSlots = make(chan struct{}, defaultMaxPacketWorkers)
	}

	buffer := make([]byte, 2048)
	for {
		n, remoteAddr, err := udpConn.ReadFrom(buffer)
		if err != nil {
			if E.IsClosed(err) {
				return nil
			}
			return err
		}

		// Each packet gets its own copy: ReadFrom reuses `buffer`, so a goroutine
		// holding buffer[:n] would race with the next read overwriting it.
		packet := append([]byte(nil), buffer[:n]...)
		// Bound the per-datagram goroutines without ever blocking the read loop.
		select {
		case s.packetSlots <- struct{}{}:
			go func(packet []byte, remoteAddr net.Addr) {
				defer func() { <-s.packetSlots }()
				s.handlePacket(packet, remoteAddr)
			}(packet, remoteAddr)
		default:
			s.logRateLimited("KCP server: too many concurrent packets, dropping datagram")
		}
	}
}

func (s *Server) handlePacket(data []byte, remoteAddr net.Addr) {
	reader := &kcpPacketReader{
		security:   s.security,
		headerSize: s.headerSize,
	}

	segments := reader.Read(data)
	if len(segments) == 0 {
		return
	}

	firstSeg := segments[0]
	conv := firstSeg.Conversation()
	cmd := firstSeg.Command()

	udpAddr, ok := remoteAddr.(*net.UDPAddr)
	if !ok {
		return
	}

	connID := ConnectionID{
		Remote: udpAddr.IP.String(),
		Port:   uint16(udpAddr.Port),
		Conv:   conv,
	}

	value, exists := s.sessions.Load(connID)
	if exists {
		value.(*Connection).Input(segments)
		return
	}

	if cmd == CommandTerminate {
		return
	}

	// Bound the number of live sessions: a spoofed unauthenticated datagram
	// could otherwise create a full connection (two updater goroutines) each.
	if !s.acquireSessionSlot() {
		s.logRateLimited("KCP server: session limit reached, dropping new session")
		return
	}

	// Create new connection
	header, err := s.config.GetPacketHeader()
	if err != nil {
		s.releaseSessionSlot()
		s.logRateLimited("KCP server: create packet header: " + err.Error())
		return
	}
	writer := &serverPacketWriter{
		conn:       s.listener,
		remoteAddr: udpAddr,
		server:     s,
		connID:     connID,
		header:     header,
		security:   s.security,
	}

	meta := ConnMetadata{
		LocalAddr:    s.listener.LocalAddr(),
		RemoteAddr:   udpAddr,
		Conversation: conv,
	}

	kcpConn := NewConnection(meta, writer, writer, s.config)

	// Only one goroutine may create the session; losers feed the winner and
	// drop their duplicate connection (avoids duplicate handlers and leaks).
	if existing, loaded := s.sessions.LoadOrStore(connID, kcpConn); loaded {
		s.releaseSessionSlot()
		// This connection was never registered: close it without starting its
		// keepalive, or its ping updater would emit CommandTerminate and tear
		// down the winner's healthy session.
		kcpConn.Close()
		existing.(*Connection).Input(segments)
		return
	}
	writer.registered.Store(true)
	writer.kcpConn = kcpConn

	// Deliver the segments of this datagram before the TLS handshake starts:
	// the handshake reads the ClientHello from this very connection, so a
	// session created by the first datagram could otherwise not start its
	// handshake until the client retransmits it.
	kcpConn.Input(segments)
	kcpConn.Start()

	source := M.SocksaddrFromNet(remoteAddr)
	if s.tlsConfig == nil {
		go s.handler.NewConnectionEx(s.ctx, kcpConn, source, M.Socksaddr{}, nil)
		return
	}

	// The handshake blocks reading the connection, so run it in its own
	// goroutine; the packet handler must return and keep feeding the session.
	select {
	case s.handshakeSlots <- struct{}{}:
	default:
		s.logRateLimited("KCP server: too many pending TLS handshakes, dropping session")
		writer.Close()
		kcpConn.Close()
		return
	}
	go func() {
		tlsConn, err := tls.ServerHandshake(s.ctx, kcpConn, s.tlsConfig)
		// Release the handshake slot before handing the connection over: some
		// handlers process the whole connection synchronously.
		<-s.handshakeSlots
		if err != nil {
			writer.Close()
			kcpConn.Close()
			return
		}
		s.handler.NewConnectionEx(s.ctx, tlsConn, source, M.Socksaddr{}, nil)
	}()
}

func (s *Server) Close() error {
	s.sessions.Range(func(key, value interface{}) bool {
		conn := value.(*Connection)
		conn.Close()
		return true
	})
	if s.listener != nil {
		return s.listener.Close()
	}
	return nil
}

func (s *Server) acquireSessionSlot() bool {
	limit := s.maxSessions
	if limit <= 0 {
		limit = defaultMaxSessions
	}
	for {
		current := s.sessionCount.Load()
		if current >= limit {
			return false
		}
		if s.sessionCount.CompareAndSwap(current, current+1) {
			return true
		}
	}
}

func (s *Server) releaseSessionSlot() {
	s.sessionCount.Add(-1)
}

// logRateLimited reports a dropped packet at most once per second: a flood
// must not turn every rejected datagram into a log line.
func (s *Server) logRateLimited(message string) {
	now := time.Now().Unix()
	if s.lastLimitLog.Swap(now) != now {
		s.logger.Warn(message)
	}
}

type serverPacketWriter struct {
	conn       *net.UDPConn
	remoteAddr *net.UDPAddr
	server     *Server
	connID     ConnectionID
	header     PacketHeader
	security   cipher.AEAD

	// registered is set only after this writer connection won LoadOrStore.
	registered atomic.Bool
	released   atomic.Bool
	kcpConn    *Connection
}

func (w *serverPacketWriter) Overhead() int {
	overhead := 0
	if w.header != nil {
		overhead += w.header.Size()
	}
	if w.security != nil {
		overhead += w.security.Overhead()
	}
	return overhead
}

func (w *serverPacketWriter) Write(b []byte) (int, error) {
	buffer := buf.New()
	defer buffer.Release()

	if w.header != nil {
		headerBytes := buffer.Extend(w.header.Size())
		w.header.Serialize(headerBytes)
	}

	if w.security != nil {
		nonceSize := w.security.NonceSize()
		nonce := buffer.Extend(nonceSize)
		if _, err := rand.Read(nonce); err != nil {
			return 0, E.Cause(err, "generate nonce")
		}

		encrypted := w.security.Seal(nil, nonce, b, nil)
		buffer.Write(encrypted)
	} else {
		buffer.Write(b)
	}

	_, err := w.conn.WriteTo(buffer.Bytes(), w.remoteAddr)
	return len(b), err
}

func (w *serverPacketWriter) Close() error {
	if !w.registered.Load() || !w.released.CompareAndSwap(false, true) {
		return nil
	}
	// Only delete the entry this writer stored: the loser of a registration
	// race must never unregister the winner.
	w.server.sessions.CompareAndDelete(w.connID, w.kcpConn)
	w.server.releaseSessionSlot()
	return nil
}
