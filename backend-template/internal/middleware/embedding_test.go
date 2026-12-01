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
	saved := resolvedEmbeddingPolicy
	t.Cleanup(func() { resolvedEmbeddingPolicy = saved })
	resolvedEmbeddingPolicy.cspMode = "enforce"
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

// MOSES_CSP_MODE defaults to report-only: frame-ancestors stays ENFORCED in its
// own header (ignored in report-only), default-src 'none' is reported only.
func TestWithEmbeddingHeaders_ReportOnlyByDefault(t *testing.T) {
	saved := resolvedEmbeddingPolicy
	t.Cleanup(func() { resolvedEmbeddingPolicy = saved })
	resolvedEmbeddingPolicy.cspMode = ""
	resolvedEmbeddingPolicy.reportURI = "/csp-report"
	rec := httptest.NewRecorder()
	WithEmbeddingHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if got, want := rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'; report-uri /csp-report"; got != want {
		t.Errorf("enforced CSP = %q, want %q", got, want)
	}
	if got, want := rec.Header().Get("Content-Security-Policy-Report-Only"), "default-src 'none'; report-uri /csp-report"; got != want {
		t.Errorf("report-only CSP = %q, want %q", got, want)
	}
}
