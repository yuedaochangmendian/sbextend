package v2rayxhttp

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/option"
)

// FuzzDecodeChunkedPayload covers the packet-up header/cookie chunk decoder:
// arbitrary chunk strings and chunk counts must never panic or over-allocate.
func FuzzDecodeChunkedPayload(f *testing.F) {
	f.Add("")
	f.Add("AAAA")
	f.Add("AAAA\x00BBBB")
	f.Add("\x00\x00\xff")
	f.Fuzz(func(t *testing.T, encoded string) {
		chunks := strings.Split(encoded, "\x00")
		_, _ = decodeChunkedPayload(func(index int) (string, bool) {
			if index >= len(chunks) {
				return "", false
			}
			return chunks[index], true
		})
	})
}

// FuzzPaddingParser covers the attacker-facing padding and session/seq metadata
// parsers shared by every XHTTP request.
func FuzzPaddingParser(f *testing.F) {
	f.Add("/", "x_padding=AAAA", "AAAA", "AAAA")
	f.Add("/session/1", "", "", "")
	f.Add("/", "x_padding="+strings.Repeat("X", 4096), strings.Repeat("X", 4096), "")
	f.Fuzz(func(t *testing.T, path, rawQuery, headerValue, cookieValue string) {
		options := testXHTTPOptions()
		options.XPaddingObfsMode = true
		options.XPaddingBytes = option.XHTTPRange{From: 1, To: 4096}
		options.XPaddingPlacement = PlacementQueryInHeader
		config, err := newConfig(options)
		if err != nil {
			t.Fatalf("fixed fuzz config must parse: %v", err)
		}
		request := &http.Request{
			Method: http.MethodPost,
			URL:    &url.URL{Path: path, RawQuery: rawQuery},
			Header: http.Header{},
		}
		request.Header.Set(config.xPaddingHeader, headerValue)
		if cookieValue != "" {
			request.AddCookie(&http.Cookie{Name: config.xPaddingKey, Value: cookieValue})
		}
		paddingValue, _ := config.extractXPaddingFromRequest(request)
		_ = config.isPaddingValid(paddingValue)
		_, _ = config.extractMetaFromRequest(request, "/")
	})
}
