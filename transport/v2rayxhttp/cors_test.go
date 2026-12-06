package v2rayxhttp

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func newCORSResponse(origin, host string, cfg *config) *httptest.ResponseRecorder {
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	if host != "" {
		header.Set("Host", host)
	}
	recorder := httptest.NewRecorder()
	cfg.writeResponseHeader(recorder, http.MethodPost, header)
	return recorder
}

func TestCORSSameOriginOnlyByDefault(t *testing.T) {
	cfg := &config{}
	response := newCORSResponse("https://app.example", "app.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("same-origin request must be allowed, got %q", got)
	}
	response = newCORSResponse("https://evil.example", "app.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("cross-origin request must not be reflected by default, got %q", got)
	}
}

func TestCORSCredentialsNeverReflectUnknownOrigin(t *testing.T) {
	cfg := &config{sessionPlacement: PlacementCookie}
	response := newCORSResponse("https://evil.example", "app.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("credentialed response must not reflect an unknown origin, got %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("credentialed grant must not be emitted without an allowed origin, got %q", got)
	}
	// An explicitly configured origin is echoed with credentials.
	cfg = &config{sessionPlacement: PlacementCookie, allowedOrigins: []string{"https://app.example"}}
	response = newCORSResponse("https://app.example", "inbound.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example" {
		t.Fatalf("configured origin must be allowed, got %q", got)
	}
	if got := response.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("credentials must be granted for a configured origin, got %q", got)
	}
}

func TestCORSWildcardWithoutCredentials(t *testing.T) {
	cfg := &config{allowedOrigins: []string{"*"}}
	response := newCORSResponse("https://any.example", "app.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("wildcard without credentials must be allowed, got %q", got)
	}
	cfg = &config{sessionPlacement: PlacementCookie, allowedOrigins: []string{"*"}}
	response = newCORSResponse("https://any.example", "app.example", cfg)
	if got := response.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("wildcard must not be granted with credentials, got %q", got)
	}
}
