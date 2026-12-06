package v2raykcp

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestNewPacketHeaderTypes(t *testing.T) {
	for _, headerType := range []string{"srtp", "utp", "wechat-video", "dtls", "wireguard"} {
		header, err := NewPacketHeader(headerType)
		if err != nil {
			t.Fatalf("%s: %v", headerType, err)
		}
		if header == nil {
			t.Fatalf("%s: nil header", headerType)
		}
		if header.Size() != HeaderSize(headerType) {
			t.Fatalf("%s: size %d != HeaderSize %d", headerType, header.Size(), HeaderSize(headerType))
		}
	}
	for _, headerType := range []string{"none", "", "unknown"} {
		header, err := NewPacketHeader(headerType)
		if err != nil {
			t.Fatalf("%s: %v", headerType, err)
		}
		if header != nil {
			t.Fatalf("%s: expected no header, got %T", headerType, header)
		}
	}
}

func TestConfigGetPacketHeader(t *testing.T) {
	config := NewConfig(option.V2RayKCPOptions{HeaderType: "srtp"})
	header, err := config.GetPacketHeader()
	if err != nil {
		t.Fatal(err)
	}
	if header == nil || header.Size() != 4 {
		t.Fatalf("unexpected srtp header: %v", header)
	}
	config = NewConfig(option.V2RayKCPOptions{})
	header, err = config.GetPacketHeader()
	if err != nil {
		t.Fatal(err)
	}
	if header != nil {
		t.Fatalf("default header type must be none, got %T", header)
	}
}
