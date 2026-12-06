package v2raykcp

import (
	"crypto/rand"
	"encoding/binary"

	E "github.com/sagernet/sing/common/exceptions"
)

// used only by KCP to add an obfuscating header before encrypted payload.
type PacketHeader interface {
	Size() int
	Serialize([]byte)
}

// NewPacketHeader creates a new PacketHeader instance for the given header type.
// Supported values: none, srtp, utp, wechat-video,
// dtls, wireguard. Unknown types fall back to no header.
//
// The obfuscation headers carry freshly generated crypto/rand identifiers, so a
// random source failure is reported instead of silently serializing zeros.
func NewPacketHeader(headerType string) (PacketHeader, error) {
	switch headerType {
	case "srtp":
		number, err := randomUint16()
		if err != nil {
			return nil, E.Cause(err, "generate srtp header")
		}
		return &srtpHeader{header: 0xB5E8, number: number}, nil
	case "utp":
		connectionID, err := randomUint16()
		if err != nil {
			return nil, E.Cause(err, "generate utp header")
		}
		return &utpHeader{header: 1, extension: 0, connectionID: connectionID}, nil
	case "wechat-video":
		sn, err := randomUint32()
		if err != nil {
			return nil, E.Cause(err, "generate wechat video header")
		}
		return &wechatVideoHeader{sn: sn}, nil
	case "dtls":
		epoch, err := randomUint16()
		if err != nil {
			return nil, E.Cause(err, "generate dtls header")
		}
		return &dtlsHeader{epoch: epoch, sequence: 0, length: 17}, nil
	case "wireguard":
		return newWireguardHeader(), nil
	default:
		return nil, nil
	}
}

// HeaderSize returns the byte size of the header for the given type.
func HeaderSize(headerType string) int {
	switch headerType {
	case "srtp", "utp", "wireguard":
		return 4
	case "wechat-video", "dtls":
		return 13
	default:
		return 0
	}
}

// ----- SRTP -----

type srtpHeader struct {
	header uint16
	number uint16
}

func (*srtpHeader) Size() int {
	return 4
}

func (s *srtpHeader) Serialize(b []byte) {
	s.number++
	binary.BigEndian.PutUint16(b, s.header)
	binary.BigEndian.PutUint16(b[2:], s.number)
}

// ----- UTP -----

type utpHeader struct {
	header       byte
	extension    byte
	connectionID uint16
}

func (*utpHeader) Size() int {
	return 4
}

func (u *utpHeader) Serialize(b []byte) {
	binary.BigEndian.PutUint16(b, u.connectionID)
	b[2] = u.header
	b[3] = u.extension
}

// ----- WeChat Video -----

type wechatVideoHeader struct {
	sn uint32
}

func (*wechatVideoHeader) Size() int {
	return 13
}

func (vc *wechatVideoHeader) Serialize(b []byte) {
	vc.sn++
	b[0] = 0xa1
	b[1] = 0x08
	binary.BigEndian.PutUint32(b[2:], vc.sn)
	b[6] = 0x00
	b[7] = 0x10
	b[8] = 0x11
	b[9] = 0x18
	b[10] = 0x30
	b[11] = 0x22
	b[12] = 0x30
}

// ----- DTLS -----

type dtlsHeader struct {
	epoch    uint16
	length   uint16
	sequence uint32
}

func (*dtlsHeader) Size() int {
	return 13
}

func (d *dtlsHeader) Serialize(b []byte) {
	b[0] = 23 // application data
	b[1] = 254
	b[2] = 253
	b[3] = byte(d.epoch >> 8)
	b[4] = byte(d.epoch)
	b[5] = 0
	b[6] = 0
	b[7] = byte(d.sequence >> 24)
	b[8] = byte(d.sequence >> 16)
	b[9] = byte(d.sequence >> 8)
	b[10] = byte(d.sequence)
	d.sequence++
	b[11] = byte(d.length >> 8)
	b[12] = byte(d.length)
	d.length += 17
	if d.length > 100 {
		d.length -= 50
	}
}

// ----- WireGuard -----

type wireguardHeader struct{}

func newWireguardHeader() *wireguardHeader {
	return &wireguardHeader{}
}

func (*wireguardHeader) Size() int {
	return 4
}

func (*wireguardHeader) Serialize(b []byte) {
	b[0] = 0x04
	b[1] = 0x00
	b[2] = 0x00
	b[3] = 0x00
}

// ----- helpers -----

func randomUint16() (uint16, error) {
	var b [2]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint16(b[:]), nil
}

func randomUint32() (uint32, error) {
	var b [4]byte
	_, err := rand.Read(b[:])
	if err != nil {
		return 0, err
	}
	return binary.BigEndian.Uint32(b[:]), nil
}
