package v2raykcp

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

func TestConfigClampsKeepArithmeticSafe(t *testing.T) {
	config := NewConfig(option.V2RayKCPOptions{TTI: 5000, MTU: 1, WriteBufferSize: 4096, ReadBufferSize: 4096})
	if got := config.GetTTIValue(); got != maxTTIValue {
		t.Fatalf("tti must clamp to %d, got %d", maxTTIValue, got)
	}
	if got := config.GetMTUValue(); got != minMTUValue {
		t.Fatalf("mtu must clamp to %d, got %d", minMTUValue, got)
	}
	if config.GetSendingInFlightSize() == 0 || config.GetReceivingInFlightSize() == 0 {
		t.Fatal("in-flight size must stay positive")
	}
	if got := config.GetWriteBufferSize(); got == 0 || got > maxBufferMiB*1024*1024 {
		t.Fatalf("write buffer must be non-zero and capped, got %d", got)
	}
	if got := config.GetSendingBufferSize(); got == 0 {
		t.Fatal("sending buffer size must stay positive")
	}
}
