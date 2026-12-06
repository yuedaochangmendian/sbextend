//go:build with_utls

package tls

import (
	"context"
	"testing"

	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/logger"
	"github.com/stretchr/testify/require"
)

// QUIC (HTTP/3) always handshakes with crypto/tls, so a uTLS client config must
// downgrade to an equivalent standard-library config instead of failing with
// "unsupported usage for uTLS" inside newEndpoint.
func TestQUICClientConfigUTLS(t *testing.T) {
	config, err := NewUTLSClient(context.Background(), logger.NOP(), "example.com", option.OutboundTLSOptions{
		ServerName: "example.com",
		ALPN:       []string{"h3"},
		UTLS:       &option.OutboundUTLSOptions{Enabled: true},
	})
	require.NoError(t, err)
	_, isUTLS := config.(*UTLSClientConfig)
	require.True(t, isUTLS, "with_utls enabled must build a uTLS client config")

	converted, err := QUICClientConfig(config)
	require.NoError(t, err)
	stdConfig, isSTD := converted.(*STDClientConfig)
	require.True(t, isSTD, "QUIC must downgrade a uTLS config to the standard library")
	require.Equal(t, []string{"h3"}, stdConfig.config.NextProtos)
	require.Equal(t, "example.com", stdConfig.config.ServerName)

	// The converted config must be independent from the uTLS one.
	stdConfig.config.ServerName = "mutated.example"
	require.Equal(t, "example.com", config.(*UTLSClientConfig).config.ServerName)
}

// disable_sni needs InsecureSkipVerify plus hostname verification in the
// standard library, exactly like newSTDClient.
func TestQUICClientConfigUTLSDisableSNI(t *testing.T) {
	config, err := NewUTLSClient(context.Background(), logger.NOP(), "example.com", option.OutboundTLSOptions{
		ServerName: "example.com",
		ALPN:       []string{"h3"},
		DisableSNI: true,
		UTLS:       &option.OutboundUTLSOptions{Enabled: true},
	})
	require.NoError(t, err)
	converted, err := QUICClientConfig(config)
	require.NoError(t, err)
	stdConfig := converted.(*STDClientConfig)
	require.True(t, stdConfig.config.InsecureSkipVerify)
	require.Equal(t, "", stdConfig.config.ServerName)
	require.NotNil(t, stdConfig.config.VerifyConnection)
}
