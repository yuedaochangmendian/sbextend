package juicity

import (
	"bytes"
	"encoding/binary"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing/common/buf"
	M "github.com/sagernet/sing/common/metadata"
)

type memoryAddr struct{}

func (memoryAddr) Network() string { return "memory" }
func (memoryAddr) String() string  { return "memory" }

// memoryConn is a net.Conn backed by byte buffers, so the packet framing can be
// tested without sockets.
type memoryConn struct {
	reader *bytes.Reader
	writer *bytes.Buffer
}

func newMemoryWriter() *memoryConn {
	return &memoryConn{reader: bytes.NewReader(nil), writer: &bytes.Buffer{}}
}

func newMemoryReader(payload []byte) *memoryConn {
	return &memoryConn{reader: bytes.NewReader(payload), writer: &bytes.Buffer{}}
}

func (c *memoryConn) Read(payload []byte) (int, error)  { return c.reader.Read(payload) }
func (c *memoryConn) Write(payload []byte) (int, error) { return c.writer.Write(payload) }
func (c *memoryConn) Close() error                      { return nil }
func (c *memoryConn) LocalAddr() net.Addr               { return memoryAddr{} }
func (c *memoryConn) RemoteAddr() net.Addr              { return memoryAddr{} }
func (c *memoryConn) SetDeadline(time.Time) error       { return nil }
func (c *memoryConn) SetReadDeadline(time.Time) error   { return nil }
func (c *memoryConn) SetWriteDeadline(time.Time) error  { return nil }

func writePacketFrame(t *testing.T, destination M.Socksaddr, payload []byte, declaredLength uint16) []byte {
	t.Helper()
	var frame bytes.Buffer
	err := M.SocksaddrSerializer.WriteAddrPort(&frame, destination)
	if err != nil {
		t.Fatalf("write destination: %v", err)
	}
	if err = binary.Write(&frame, binary.BigEndian, declaredLength); err != nil {
		t.Fatalf("write length: %v", err)
	}
	frame.Write(payload)
	return frame.Bytes()
}

func TestUDPPacketHeaderRoundTrip(t *testing.T) {
	destinations := []M.Socksaddr{
		M.SocksaddrFrom(netip.MustParseAddr("192.0.2.1"), 5353),
		M.SocksaddrFrom(netip.MustParseAddr("2001:db8::1"), 443),
		{Fqdn: "example.com", Port: 53},
	}
	for _, destination := range destinations {
		writer := newMemoryWriter()
		client := &udpPacketConn{Conn: writer}
		payload := []byte("udp payload")
		// The writer extends the buffer backwards to prepend the header.
		headroom := M.SocksaddrSerializer.AddrPortLen(destination) + 2
		packetBuffer := buf.NewSize(headroom + len(payload))
		packetBuffer.Resize(headroom, 0)
		if _, err := packetBuffer.Write(payload); err != nil {
			t.Fatal(err)
		}
		if err := client.WritePacket(packetBuffer, destination); err != nil {
			t.Fatalf("%s: write packet: %v", destination, err)
		}

		reader := &udpPacketConn{Conn: newMemoryReader(writer.writer.Bytes())}
		readBuffer := buf.New()
		gotDestination, err := reader.ReadPacket(readBuffer)
		if err != nil {
			readBuffer.Release()
			t.Fatalf("%s: read packet: %v", destination, err)
		}
		if gotDestination.String() != destination.String() {
			readBuffer.Release()
			t.Fatalf("destination mismatch: got %s, want %s", gotDestination, destination)
		}
		if !bytes.Equal(readBuffer.Bytes(), payload) {
			readBuffer.Release()
			t.Fatalf("payload mismatch: %x", readBuffer.Bytes())
		}
		readBuffer.Release()
	}
}

func TestUDPPacketHeaderRejectsMalformedFrames(t *testing.T) {
	frames := [][]byte{
		{},
		{0x01},
		{0x01, 192, 0, 2},
		{0x04, 0x20},
		{0x03, 5, 'e', 'x', 'a'},
		{0x7f, 0, 0, 0, 0},
	}
	for _, frame := range frames {
		reader := &udpPacketConn{Conn: newMemoryReader(frame)}
		readBuffer := buf.New()
		_, err := reader.ReadPacket(readBuffer)
		readBuffer.Release()
		if err == nil {
			t.Fatalf("malformed frame %x must be rejected", frame)
		}
	}

	// A valid header that declares more payload than was received.
	destination := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.1"), 53)
	frames = [][]byte{writePacketFrame(t, destination, []byte("abc"), 10)}
	for _, frame := range frames {
		reader := &udpPacketConn{Conn: newMemoryReader(frame)}
		readBuffer := buf.New()
		_, err := reader.ReadPacket(readBuffer)
		readBuffer.Release()
		if err == nil {
			t.Fatalf("frame with a short payload %x must be rejected", frame)
		}
	}
}

func TestUDPPacketReadFromSkipsOversizedDatagram(t *testing.T) {
	destination := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.1"), 53)
	frame := writePacketFrame(t, destination, []byte("0123456789"), 10)
	reader := &udpPacketConn{Conn: newMemoryReader(frame)}
	buffer := make([]byte, 4)
	n, address, err := reader.ReadFrom(buffer)
	if err != nil {
		t.Fatalf("read from: %v", err)
	}
	if n != len(buffer) || string(buffer) != "0123" {
		t.Fatalf("unexpected truncated datagram %q", buffer[:n])
	}
	if address.String() != destination.UDPAddr().String() {
		t.Fatalf("unexpected source address %s", address)
	}
	// The unread remainder must have been skipped: the frame is fully consumed.
	if _, _, err = reader.ReadFrom(buffer); err == nil {
		t.Fatal("the skipped payload must leave no trailing bytes")
	}
}

func TestUDPPacketWriteBounds(t *testing.T) {
	connection := &udpPacketConn{Conn: newMemoryWriter()}
	destination := M.SocksaddrFrom(netip.MustParseAddr("192.0.2.1"), 53)

	oversized := buf.NewSize(65536)
	oversized.Resize(0, 65536)
	if err := connection.WritePacket(oversized, destination); err == nil {
		t.Fatal("a payload larger than uint16 must be rejected")
	}

	tooLongDomain := buf.NewSize(1)
	_, _ = tooLongDomain.WriteString("x")
	if err := connection.WritePacket(tooLongDomain, M.Socksaddr{Fqdn: strings.Repeat("a", 256), Port: 53}); err == nil {
		t.Fatal("a domain name longer than 255 bytes must be rejected")
	}
}
