package option

import (
	stdjson "encoding/json"
	"testing"

	C "github.com/sagernet/sing-box/constant"
	"github.com/stretchr/testify/require"
)

const testPluginTransportType = "test_plugin"

type testPluginTransportOptions struct {
	Value string `json:"value,omitempty"`
}

func (o testPluginTransportOptions) TransportType() string {
	return testPluginTransportType
}

func registerTestPluginTransport(t *testing.T) {
	t.Helper()
	RegisterV2RayTransportOptions(testPluginTransportType, func() V2RayTransportPluginOptions {
		return new(testPluginTransportOptions)
	})
	t.Cleanup(func() {
		v2rayTransportOptionFactoryAccess.Lock()
		delete(v2rayTransportOptionFactoryMap, testPluginTransportType)
		v2rayTransportOptionFactoryAccess.Unlock()
	})
}

// A registered plugin transport whose Extra was never allocated (options built in
// code, config downgrade, format path) must still round-trip instead of failing
// with "unknown transport type".
func TestV2RayTransportOptionsMarshalPluginWithoutExtra(t *testing.T) {
	registerTestPluginTransport(t)
	content, err := stdjson.Marshal(V2RayTransportOptions{Type: testPluginTransportType})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"test_plugin"}`, string(content))

	var decoded V2RayTransportOptions
	require.NoError(t, stdjson.Unmarshal(content, &decoded))
	require.Equal(t, testPluginTransportType, decoded.Type)
	require.IsType(t, new(testPluginTransportOptions), decoded.Extra)
}

func TestV2RayTransportOptionsMarshalPluginWithExtra(t *testing.T) {
	registerTestPluginTransport(t)
	content, err := stdjson.Marshal(V2RayTransportOptions{
		Type:  testPluginTransportType,
		Extra: testPluginTransportOptions{Value: "kept"},
	})
	require.NoError(t, err)
	require.JSONEq(t, `{"type":"test_plugin","value":"kept"}`, string(content))
}

// Registered plugin types must be listed (sorted) and must match the type name
// reported by the options value.
func TestV2RayTransportPluginTypes(t *testing.T) {
	require.False(t, V2RayTransportPluginRegistered(testPluginTransportType))
	registerTestPluginTransport(t)
	require.True(t, V2RayTransportPluginRegistered(testPluginTransportType))
	require.Contains(t, V2RayTransportPluginTypes(), testPluginTransportType)
	optionsType, loaded := V2RayTransportPluginOptionsType(testPluginTransportType)
	require.True(t, loaded)
	require.Equal(t, "*option.testPluginTransportOptions", optionsType.String())
}

func TestRegisterV2RayTransportOptionsRejectsInvalid(t *testing.T) {
	registerTestPluginTransport(t)
	require.Panics(t, func() {
		RegisterV2RayTransportOptions(testPluginTransportType, func() V2RayTransportPluginOptions {
			return new(testPluginTransportOptions)
		})
	}, "duplicate registration must fail loudly")
	require.Panics(t, func() {
		RegisterV2RayTransportOptions("mismatched_type", func() V2RayTransportPluginOptions {
			return new(testPluginTransportOptions)
		})
	}, "TransportType mismatch must fail loudly")
	require.Panics(t, func() {
		RegisterV2RayTransportOptions("nil_value", func() V2RayTransportPluginOptions {
			return nil
		})
	})
	require.Panics(t, func() {
		RegisterV2RayTransportOptions("typed_nil", func() V2RayTransportPluginOptions {
			var typedNil *testPluginTransportOptions
			return typedNil
		})
	})
}

// The default-on xhttp transport must round-trip through the plugin registry
// used by include/xhttp.go (registered here because option tests build without
// the with_xhttp tag).
func TestV2RayXHTTPTransportOptionsRoundTrip(t *testing.T) {
	RegisterV2RayTransportOptions(C.V2RayTransportTypeXHTTP, func() V2RayTransportPluginOptions {
		return new(V2RayXHTTPOptions)
	})
	t.Cleanup(func() {
		v2rayTransportOptionFactoryAccess.Lock()
		delete(v2rayTransportOptionFactoryMap, C.V2RayTransportTypeXHTTP)
		v2rayTransportOptionFactoryAccess.Unlock()
	})
	var decoded V2RayTransportOptions
	content := `{"type":"xhttp","mode":"packet-up"}`
	require.NoError(t, stdjson.Unmarshal([]byte(content), &decoded))
	require.Equal(t, C.V2RayTransportTypeXHTTP, decoded.Type)
	require.IsType(t, new(V2RayXHTTPOptions), decoded.Extra)
	require.Equal(t, "packet-up", decoded.Extra.(*V2RayXHTTPOptions).Mode)

	marshaled, err := stdjson.Marshal(decoded)
	require.NoError(t, err)
	require.JSONEq(t, content, string(marshaled))
}
