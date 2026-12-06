package v2rayxhttp

import (
	"net/http"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
)

func newPaddingTestConfig(t *testing.T, configure func(*option.V2RayXHTTPOptions)) *config {
	t.Helper()
	options := testXHTTPOptions()
	options.XPaddingObfsMode = true
	options.XPaddingBytes = option.XHTTPRange{From: 64, To: 128}
	options.XPaddingKey = "x_padding"
	options.XPaddingHeader = "X-Padding"
	if configure != nil {
		configure(options)
	}
	config, err := newConfig(options)
	if err != nil {
		t.Fatalf("padding config must parse: %v", err)
	}
	return config
}

func TestGeneratePaddingValueBounds(t *testing.T) {
	if value := generatePaddingValue(PaddingMethodRepeatX, 0); value != "" {
		t.Fatalf("zero length padding must be empty, got %q", value)
	}
	if value := generatePaddingValue(PaddingMethodRepeatX, -8); value != "" {
		t.Fatalf("negative length padding must be empty, got %q", value)
	}
	for _, length := range []int{1, 17, 256, 1000} {
		value := generatePaddingValue(PaddingMethodRepeatX, length)
		if len(value) != length {
			t.Fatalf("repeat-x padding length %d != %d", len(value), length)
		}
		if strings.Trim(value, "X") != "" {
			t.Fatalf("repeat-x padding must only contain X: %q", value)
		}
	}
	value := generatePaddingValue(PaddingMethodTokenish, 200)
	if value == "" {
		t.Fatal("tokenish padding must not be empty")
	}
	if strings.Trim(value, "XZ0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz") != "" {
		t.Fatalf("tokenish padding contains unexpected characters: %q", value)
	}
}

func TestXPaddingRequestRoundTrip(t *testing.T) {
	placements := []string{PlacementHeader, PlacementQueryInHeader, PlacementCookie, PlacementQuery}
	methods := []PaddingMethod{PaddingMethodRepeatX, PaddingMethodTokenish}
	for _, placement := range placements {
		for _, method := range methods {
			config := newPaddingTestConfig(t, func(options *option.V2RayXHTTPOptions) {
				options.XPaddingPlacement = placement
				options.XPaddingMethod = string(method)
			})
			request, err := http.NewRequest(http.MethodPost, "https://example.com/upload?foo=bar", nil)
			if err != nil {
				t.Fatal(err)
			}
			applyXPaddingToRequest(request, config.requestPaddingConfig(request))
			paddingValue, placementDescription := config.extractXPaddingFromRequest(request)
			if paddingValue == "" {
				t.Fatalf("%s/%s: padding value was not transmitted (placement %q)", placement, method, placementDescription)
			}
			if !config.isPaddingValid(paddingValue) {
				t.Fatalf("%s/%s: generated padding %q is outside the configured range", placement, method, paddingValue)
			}
		}
	}
}

func TestXPaddingLegacyRefererRoundTrip(t *testing.T) {
	config, err := newConfig(testXHTTPOptions())
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, "https://example.com/upload", nil)
	if err != nil {
		t.Fatal(err)
	}
	applyXPaddingToRequest(request, config.requestPaddingConfig(request))
	if request.Header.Get("Referer") == "" {
		t.Fatal("legacy padding must be carried in the Referer header")
	}
	paddingValue, _ := config.extractXPaddingFromRequest(request)
	if paddingValue == "" {
		t.Fatal("legacy padding was not extracted from the Referer header")
	}
	if !config.isPaddingValid(paddingValue) {
		t.Fatalf("legacy padding %q is outside the configured range", paddingValue)
	}
}

func TestIsPaddingValidBounds(t *testing.T) {
	config := newPaddingTestConfig(t, func(options *option.V2RayXHTTPOptions) {
		options.XPaddingBytes = option.XHTTPRange{From: 32, To: 64}
		options.XPaddingMethod = string(PaddingMethodRepeatX)
	})
	for _, length := range []int{32, 48, 64} {
		if !config.isPaddingValid(strings.Repeat("X", length)) {
			t.Fatalf("padding length %d must be valid", length)
		}
	}
	for _, length := range []int{0, 31, 65, 4096} {
		if config.isPaddingValid(strings.Repeat("X", length)) {
			t.Fatalf("padding length %d must be invalid", length)
		}
	}
	if config.isPaddingValid("") {
		t.Fatal("empty padding must be invalid")
	}

	config = newPaddingTestConfig(t, func(options *option.V2RayXHTTPOptions) {
		options.XPaddingBytes = option.XHTTPRange{From: 32, To: 64}
		options.XPaddingMethod = string(PaddingMethodTokenish)
	})
	tokenishPadding := generatePaddingValue(PaddingMethodTokenish, 48)
	if tokenishPadding == "" || !config.isPaddingValid(tokenishPadding) {
		t.Fatalf("tokenish padding %q with huffman length %d must be valid", tokenishPadding, len(tokenishPadding))
	}
	if config.isPaddingValid(strings.Repeat("X", 4096)) {
		t.Fatal("oversized tokenish padding must be invalid")
	}
}
