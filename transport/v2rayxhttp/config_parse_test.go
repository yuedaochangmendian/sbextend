package v2rayxhttp

import (
	"testing"

	"github.com/sagernet/sing-box/option"
)

// testXHTTPOptions returns options that pass the mandatory session-id validation.
func testXHTTPOptions() *option.V2RayXHTTPOptions {
	return &option.V2RayXHTTPOptions{
		SessionIDLength: option.XHTTPRange{From: 16, To: 16},
	}
}

func TestNewConfigSessionIDLengthBounds(t *testing.T) {
	for _, sessionIDLength := range []option.XHTTPRange{
		{From: 1, To: 1},
		{From: 16, To: 16},
		{From: 1, To: 256},
		{From: 256, To: 256},
	} {
		config, err := newConfig(&option.V2RayXHTTPOptions{SessionIDLength: sessionIDLength})
		if err != nil {
			t.Fatalf("session_id_length %d-%d must be accepted: %v", sessionIDLength.From, sessionIDLength.To, err)
		}
		if config.sessionIDLength.From != sessionIDLength.From || config.sessionIDLength.To != sessionIDLength.To {
			t.Fatalf("session_id_length %d-%d was not preserved: %d-%d", sessionIDLength.From, sessionIDLength.To, config.sessionIDLength.From, config.sessionIDLength.To)
		}
	}

	// 0-16 is the documented default-style range and is accepted (covered by
	// TestSessionIDLengthRange); these are the invalid shapes.
	for _, sessionIDLength := range []option.XHTTPRange{
		{From: -1, To: 16},
		{From: 17, To: 16},
		{From: 16, To: 257},
		{From: 1, To: 1<<31 - 1},
	} {
		if _, err := newConfig(&option.V2RayXHTTPOptions{SessionIDLength: sessionIDLength}); err == nil {
			t.Fatalf("session_id_length %d-%d must be rejected", sessionIDLength.From, sessionIDLength.To)
		}
	}
}

func TestNewConfigPaddingRangeBounds(t *testing.T) {
	options := testXHTTPOptions()
	options.XPaddingBytes = option.XHTTPRange{From: 64, To: 128}
	config, err := newConfig(options)
	if err != nil {
		t.Fatalf("a bounded padding range must be accepted: %v", err)
	}
	if config.xPaddingBytes != (rangeConfig{From: 64, To: 128}) {
		t.Fatalf("padding range was not preserved: %+v", config.xPaddingBytes)
	}

	for _, xPaddingBytes := range []option.XHTTPRange{
		{From: -1, To: 16},
		{From: 0, To: 16},
		{From: 16, To: 0},
		{From: -2, To: -1},
	} {
		options := testXHTTPOptions()
		options.XPaddingBytes = xPaddingBytes
		if _, err := newConfig(options); err == nil {
			t.Fatalf("x_padding_bytes %d-%d must be rejected", xPaddingBytes.From, xPaddingBytes.To)
		}
	}

	// The zero value keeps the documented 100-1000 default.
	config, err = newConfig(testXHTTPOptions())
	if err != nil {
		t.Fatalf("default padding must be accepted: %v", err)
	}
	if config.xPaddingBytes != (rangeConfig{From: defaultPaddingFrom, To: defaultPaddingTo}) {
		t.Fatalf("default padding range mismatch: %+v", config.xPaddingBytes)
	}
}

func TestNewConfigXmuxBounds(t *testing.T) {
	options := testXHTTPOptions()
	options.Xmux = &option.V2RayXHTTPXmuxOptions{
		MaxConnections: option.XHTTPRange{From: 1, To: 2},
		MaxConcurrency: option.XHTTPRange{From: 1, To: 2},
	}
	if _, err := newConfig(options); err == nil {
		t.Fatal("max_connections together with max_concurrency must be rejected")
	}

	options = testXHTTPOptions()
	options.Xmux = &option.V2RayXHTTPXmuxOptions{
		MaxConnections: option.XHTTPRange{From: 4, To: 4},
	}
	config, err := newConfig(options)
	if err != nil {
		t.Fatalf("an explicit connection bound must be accepted: %v", err)
	}
	if config.xmux.maxConnections != (rangeConfig{From: 4, To: 4}) {
		t.Fatalf("xmux max_connections mismatch: %+v", config.xmux.maxConnections)
	}
	if config.xmux.maxConcurrency != (rangeConfig{}) {
		t.Fatalf("xmux max_concurrency must stay unset: %+v", config.xmux.maxConcurrency)
	}

	config, err = newConfig(testXHTTPOptions())
	if err != nil {
		t.Fatalf("default xmux must be accepted: %v", err)
	}
	if config.xmux.maxConnections != (rangeConfig{From: 3, To: 3}) {
		t.Fatalf("default max_connections mismatch: %+v", config.xmux.maxConnections)
	}
	if config.xmux.hMaxRequestTimes != (rangeConfig{From: 600, To: 900}) {
		t.Fatalf("default h_max_request_times mismatch: %+v", config.xmux.hMaxRequestTimes)
	}
	if config.xmux.hMaxReusableSecs != (rangeConfig{From: 1800, To: 3000}) {
		t.Fatalf("default h_max_reusable_secs mismatch: %+v", config.xmux.hMaxReusableSecs)
	}
}
