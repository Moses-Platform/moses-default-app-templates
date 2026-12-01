// CHAT-pbup Bug 3: regression tests for the embedding-headers middleware
// added to backend-template. The api appType defaults to "denied" — without
// the middleware, the backend-template emitted no CSP / X-Frame-Options
// headers despite declaring framing in moses-app.config.json.
package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWithEmbeddingHeaders_AlwaysEmitsCSP(t *testing.T) {
	handler := WithEmbeddingHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/api/v1/items", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	csp := rec.Header().Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("expected Content-Security-Policy header, got empty")
	}
	// An API serves JSON only: nothing it returns may load or run anything
	// (default-src 'none'), and the api default framing is "denied".
	want := "default-src 'none'; frame-ancestors 'none'"
	if csp != want {
		t.Errorf("CSP header = %q, want %q", csp, want)
	}
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestWithEmbeddingHeaders_DeniedSetsXFrameOptions(t *testing.T) {
	handler := WithEmbeddingHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequest("GET", "/health", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	xfo := rec.Header().Get("X-Frame-Options")
	if xfo != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY for the api default", xfo)
	}
}
