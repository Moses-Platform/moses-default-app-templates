package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Contract tests for the Moses plumbing surface (health + openapi + index
// templating + embedding CSP + tenant contract + the spec↔mux lock). They
// pass with ZERO application routes; as you add real endpoints, extend them
// (see the deleted demo's tests in git history for route-probing examples).

func TestHealthEndpoint(t *testing.T) {
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()

	handleHealth(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("GET /health: expected 200, got %d", w.Code)
	}
	if !strings.Contains(w.Body.String(), "healthy") {
		t.Errorf("GET /health: expected body with 'healthy', got %q", w.Body.String())
	}
}

// CHAT-8qiu0: /health answers at BOTH the canonical path (kubelet probe,
// bypasses ingress) AND the base-path-prefixed path (sub-path callers).
func TestRoutes_SubPath_HealthAtBothPaths(t *testing.T) {
	mux := http.NewServeMux()
	registerAPIRoutes(mux, "/apps/t/x")
	for _, path := range []string{"/health", "/apps/t/x/health"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s: expected 200, got %d", path, rec.Code)
		}
	}
}

// CHAT-8qiu0: /api/openapi.json stays canonical (platform discovery hook).
func TestRoutes_OpenAPICanonical(t *testing.T) {
	mux := http.NewServeMux()
	registerAPIRoutes(mux, "/apps/t/x")
	req := httptest.NewRequest("GET", "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /api/openapi.json: expected 200, got %d", rec.Code)
	}
}

// CHAT-yfmwv: /api/openapi.json ALSO answers at the base-path-prefixed path.
func TestRoutes_OpenAPIAtBasePath(t *testing.T) {
	mux := http.NewServeMux()
	registerAPIRoutes(mux, "/apps/t/x")
	req := httptest.NewRequest("GET", "/apps/t/x/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("GET /apps/t/x/api/openapi.json: expected 200, got %d", rec.Code)
	}
}

// CHAT-8qiu0 acceptance check: the OpenAPI spec's servers[] (if present)
// MUST stay base-path-free — the platform's openapi_parser folds
// servers[0].url into endpoint.Path and the proxy prepends MOSES_BASE_PATH;
// a base-path-aware servers[] would double-prefix.
func TestOpenAPISpec_ServersBasePathFree(t *testing.T) {
	spec := loadOpenAPISpec(t, openAPISpecPath())
	for _, s := range spec.Servers {
		if strings.Contains(s.URL, "/apps/") {
			t.Errorf("servers[].url %q must not contain a /apps/ base-path prefix", s.URL)
		}
	}
}

// TestRenderIndex_SubstitutesMosesConfig verifies the BLF-J server-side
// substitution: chart/deployment/api-base values are interpolated into the
// <meta name="moses-config"> tag the browser-logger snippet reads.
func TestRenderIndex_SubstitutesMosesConfig(t *testing.T) {
	loadIndexTemplate()
	if indexTemplate == nil {
		t.Fatal("indexTemplate is nil after loadIndexTemplate; embedded index.html missing or unparseable")
	}

	w := httptest.NewRecorder()
	if !renderIndex(w, indexContext{
		ChartID:      "chart-123",
		DeploymentID: "dep-abc",
		APIBase:      "http://moses.local",
	}) {
		t.Fatal("renderIndex returned false despite indexTemplate being set")
	}

	body := w.Body.String()
	for _, want := range []string{
		`name="moses-config"`,
		`data-chart-id="chart-123"`,
		`data-deployment-id="dep-abc"`,
		`data-api-base="http://moses.local"`,
		`moses-browser-logger.js`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("rendered index missing %q\n--- body ---\n%s", want, body)
		}
	}
}

// TestRenderIndex_EmptyContextStillRendersTag verifies that when the env
// vars are absent the meta tag is still emitted (with empty data-* values).
// The snippet then falls back to a location-derived `loc` param (the
// platform resolves identity server-side) — empty values must therefore
// still render as a well-formed tag, not vanish.
func TestRenderIndex_EmptyContextStillRendersTag(t *testing.T) {
	loadIndexTemplate()
	if indexTemplate == nil {
		t.Fatal("indexTemplate is nil after loadIndexTemplate")
	}

	w := httptest.NewRecorder()
	if !renderIndex(w, indexContext{}) {
		t.Fatal("renderIndex returned false despite indexTemplate being set")
	}

	body := w.Body.String()
	if !strings.Contains(body, `name="moses-config"`) {
		t.Errorf("expected <meta name=\"moses-config\"> tag even with empty context\n--- body ---\n%s", body)
	}
	if !strings.Contains(body, `data-chart-id=""`) {
		t.Errorf("expected empty data-chart-id when env var missing\n--- body ---\n%s", body)
	}
}

// CHAT-pxeo.12 acceptance (cross-check, tested directly on the helper — it
// guards every write handler you add): a caller-supplied X-Moses-Tenant-ID
// that disagrees with the deploy-pinned MOSES_TENANT_ID env is rejected
// with 403 + the canonical error envelope. The body must NOT echo any UUID.
func TestEnforceTenantMatch_Mismatch403(t *testing.T) {
	t.Setenv("MOSES_TENANT_ID", "self-tenant-uuid-deploy-pinned")
	t.Setenv("MOSES_DEPLOYED", "")
	t.Setenv("MOSES_STRICT_TENANT_CHECK", "true")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
	req.Header.Set("X-Moses-Tenant-ID", "caller-tenant-uuid-different")
	rec := httptest.NewRecorder()

	if !enforceTenantMatch(rec, req) {
		t.Fatal("expected enforceTenantMatch to write the 403 and return true")
	}
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d body=%q", rec.Code, rec.Body.String())
	}
	got := rec.Body.String()
	if !strings.Contains(got, `"error":"tenant_mismatch"`) {
		t.Errorf("expected tenant_mismatch error, got %q", got)
	}
	if !strings.Contains(got, `"code":"E_TENANT_MISMATCH"`) {
		t.Errorf("expected E_TENANT_MISMATCH code, got %q", got)
	}
	if strings.Contains(got, "caller-tenant-uuid-different") || strings.Contains(got, "self-tenant-uuid-deploy-pinned") {
		t.Errorf("body must NOT echo any tenant UUID; got %q", got)
	}
}

// CHAT-pxeo.12: with the strict check disabled the cross-check is skipped.
func TestEnforceTenantMatch_StrictCheckDisabled(t *testing.T) {
	t.Setenv("MOSES_STRICT_TENANT_CHECK", "false")

	req := httptest.NewRequest(http.MethodGet, "/api/v1/anything", nil)
	req.Header.Set("X-Moses-Tenant-ID", "caller-different")
	rec := httptest.NewRecorder()
	if enforceTenantMatch(rec, req) {
		t.Errorf("cross-check should be skipped, got 403")
	}
}

const wantDefaultCSPPrefix = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data: blob:; " +
	"font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; "

// MOSES_CSP_EXTRA_CONNECT_SRC adds origins to connect-src only, and only when
// each entry is a plain scheme://host[:port] origin — nothing else may reach a
// header value.
func TestBuildCSPExtraConnectSources(t *testing.T) {
	got := buildCSP("'none'", "", "https://api.example.com 'unsafe-inline' https://x.example;evil ftp://nope wss://ws.example.com:8443")
	if !strings.Contains(got, "connect-src 'self' https://api.example.com wss://ws.example.com:8443;") {
		t.Errorf("valid origins missing from connect-src: %q", got)
	}
	if strings.Contains(strings.Split(strings.SplitAfter(got, "connect-src")[1], ";")[0], "unsafe-inline") {
		t.Errorf("unsafe-inline reached connect-src: %q", got)
	}
	for _, bad := range []string{"evil", "ftp://"} {
		if strings.Contains(got, bad) {
			t.Errorf("invalid entry %q reached the policy: %q", bad, got)
		}
	}
}

// Default mode is report-only: frame-ancestors (+ report-uri) stays in an ENFORCED
// header (it is ignored in report-only); the rest of the policy goes in
// Content-Security-Policy-Report-Only, with the same report target.
func TestCSPModeReportOnlyIsDefault(t *testing.T) {
	saved := resolvedEmbeddingPolicy
	t.Cleanup(func() { resolvedEmbeddingPolicy = saved })
	for _, mode := range []string{"", "report-only", "bogus"} {
		resolvedEmbeddingPolicy = embeddingPolicy{cspFrameAncestors: "https://moses.example.com", reportURI: "/csp-report", cspMode: mode}
		w := httptest.NewRecorder()
		withEmbeddingHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if got, want := w.Header().Get("Content-Security-Policy"), "frame-ancestors https://moses.example.com; report-uri /csp-report"; got != want {
			t.Errorf("mode %q enforced CSP = %q, want %q", mode, got, want)
		}
		ro := w.Header().Get("Content-Security-Policy-Report-Only")
		if !strings.HasPrefix(ro, wantDefaultCSPPrefix) || !strings.HasSuffix(ro, "report-uri /csp-report") || strings.Contains(ro, "frame-ancestors") {
			t.Errorf("mode %q report-only CSP = %q", mode, ro)
		}
	}
	resolvedEmbeddingPolicy = embeddingPolicy{cspFrameAncestors: "'self'", cspMode: "enforce"}
	w := httptest.NewRecorder()
	withEmbeddingHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Error("enforce mode must not also send a report-only header")
	}
}

// CHAT-pbup: TestEmbeddingHeadersMiddleware verifies that withEmbeddingHeaders
// emits Content-Security-Policy: frame-ancestors per the resolved policy
// AND that X-Frame-Options is only emitted for "denied". The package-level
// resolvedEmbeddingPolicy is set once at init from env vars; we override it
// for each subtest so the assertions are deterministic.
func TestEmbeddingHeadersMiddleware(t *testing.T) {
	saved := resolvedEmbeddingPolicy
	t.Cleanup(func() { resolvedEmbeddingPolicy = saved })

	cases := []struct {
		name           string
		policy         embeddingPolicy
		wantCSP        string
		wantXFOpresent bool
	}{
		{
			name:           "public",
			policy:         embeddingPolicy{cspFrameAncestors: "*"},
			wantCSP:        "frame-ancestors *",
			wantXFOpresent: false,
		},
		{
			name:           "moses-only with multi-origin",
			policy:         embeddingPolicy{cspFrameAncestors: "https://moses.example.com tauri://localhost"},
			wantCSP:        "frame-ancestors https://moses.example.com tauri://localhost",
			wantXFOpresent: false,
		},
		{
			name:           "denied",
			policy:         embeddingPolicy{cspFrameAncestors: "'none'", xFrameOptions: "DENY"},
			wantCSP:        "frame-ancestors 'none'",
			wantXFOpresent: true,
		},
		{
			name:           "with reportUri appended",
			policy:         embeddingPolicy{cspFrameAncestors: "*", reportURI: "/csp-report"},
			wantCSP:        "frame-ancestors *; report-uri /csp-report",
			wantXFOpresent: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolvedEmbeddingPolicy = tc.policy
			resolvedEmbeddingPolicy.cspMode = "enforce"
			h := withEmbeddingHeaders(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				_, _ = io.WriteString(w, "<html></html>")
			}))
			r := httptest.NewRequest("GET", "/", nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			gotCSP := w.Header().Get("Content-Security-Policy")
			// Default policy (same-origin only, no inline script) first, then the
			// MOSES_EMBEDDING_*-driven frame-ancestors (+ report-uri) last.
			if !strings.HasPrefix(gotCSP, wantDefaultCSPPrefix) {
				t.Errorf("CSP missing the default policy: %q", gotCSP)
			}
			if !strings.HasSuffix(gotCSP, tc.wantCSP) {
				t.Errorf("CSP got=%q want suffix=%q", gotCSP, tc.wantCSP)
			}
			if strings.Contains(strings.ReplaceAll(gotCSP, "style-src-attr 'unsafe-inline'", ""), "unsafe-") {
				t.Errorf("CSP must not allow unsafe-inline/unsafe-eval: %q", gotCSP)
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Errorf("X-Content-Type-Options = %q, want nosniff", w.Header().Get("X-Content-Type-Options"))
			}
			if w.Header().Get("Referrer-Policy") != "strict-origin-when-cross-origin" {
				t.Errorf("Referrer-Policy = %q", w.Header().Get("Referrer-Policy"))
			}
			gotXFO := w.Header().Get("X-Frame-Options")
			if tc.wantXFOpresent && gotXFO == "" {
				t.Errorf("X-Frame-Options expected non-empty for %s", tc.name)
			}
			if !tc.wantXFOpresent && gotXFO != "" {
				t.Errorf("X-Frame-Options expected empty for %s, got %q", tc.name, gotXFO)
			}
		})
	}
}

// CHAT-il3y6: TestBrowserLoggerSyncCrashCapture is a STRUCTURAL guard on the
// embedded vanilla-JS browser-logger. The bug it locks down: the window
// 'error' / 'unhandledrejection' listeners used to be attached only INSIDE the
// bootstrap `.then(boot => …)` callback, so a render-time crash that fired
// window.onerror before the async bootstrap fetch resolved was lost. The fix
// moves the listener registration ABOVE the bootstrap `.then(` (so it runs
// synchronously when install() is called) and buffers events into a bounded
// pre-bootstrap queue that is drained (enabled) or dropped (disabled/error)
// once bootstrap resolves.
//
// We cannot execute the JS from Go, so this asserts the source ordering and
// the presence of the bounded-buffer / drop machinery — a cheap regression
// gate that fails loudly if someone re-introduces the late-attach bug.
func TestBrowserLoggerSyncCrashCapture(t *testing.T) {
	data, err := staticFiles.ReadFile("static/moses-browser-logger.js")
	if err != nil {
		t.Fatalf("read embedded static/moses-browser-logger.js: %v", err)
	}
	src := string(data)

	// 1. The window 'error' listener must be registered BEFORE the bootstrap
	//    promise .then() — that ordering is the whole fix. We locate the first
	//    addEventListener("error" and the bootstrap .then( and assert the
	//    listener comes first.
	errListenerIdx := strings.Index(src, `addEventListener("error"`)
	if errListenerIdx < 0 {
		t.Fatal(`expected window.addEventListener("error", …) in the snippet`)
	}
	rejListenerIdx := strings.Index(src, `addEventListener("unhandledrejection"`)
	if rejListenerIdx < 0 {
		t.Fatal(`expected window.addEventListener("unhandledrejection", …) in the snippet`)
	}
	thenIdx := strings.Index(src, `bootstrapPromise.then(`)
	if thenIdx < 0 {
		t.Fatal("expected bootstrapPromise.then( in the snippet")
	}
	if errListenerIdx > thenIdx {
		t.Errorf(`window 'error' listener (index %d) is attached AFTER bootstrapPromise.then( (index %d) — `+
			`it must be attached SYNCHRONOUSLY before the bootstrap await or pre-bootstrap crashes are lost`,
			errListenerIdx, thenIdx)
	}
	if rejListenerIdx > thenIdx {
		t.Errorf(`window 'unhandledrejection' listener (index %d) is attached AFTER bootstrapPromise.then( (index %d) — `+
			`it must be attached SYNCHRONOUSLY before the bootstrap await`,
			rejListenerIdx, thenIdx)
	}

	// 2. The console.error/.warn patch must stay POST-bootstrap (it depends on
	//    the fetched patchConsole flag). Its CALL site (not the function
	//    definition near the top of the file) must appear AFTER the .then(.
	consolePatchIdx := strings.Index(src, "= readPatchConsoleFlag()")
	if consolePatchIdx < 0 {
		t.Fatal("expected a `= readPatchConsoleFlag()` call site in the snippet")
	}
	if consolePatchIdx < thenIdx {
		t.Errorf("console patch call (readPatchConsoleFlag, index %d) must stay inside/after the bootstrap .then( (index %d)",
			consolePatchIdx, thenIdx)
	}

	// 3. Bounded pre-bootstrap buffer + drop-on-disabled machinery must exist.
	for _, want := range []string{
		"PREBOOTSTRAP_BUFFER_CAP",
		"flushReady",
		"dropped",
		"queue.length = 0",  // buffer cleared on disabled/error
		"queue.length > PREBOOTSTRAP_BUFFER_CAP", // drop-oldest bound
	} {
		if !strings.Contains(src, want) {
			t.Errorf("browser-logger snippet missing expected crash-capture token %q", want)
		}
	}

	// 4. There must be exactly ONE window 'error' listener registration — a
	//    second one (re-introduced after bootstrap) would double-count events.
	if n := strings.Count(src, `addEventListener("error"`); n != 1 {
		t.Errorf(`expected exactly one window 'error' listener registration, found %d (a second set double-counts)`, n)
	}
	if n := strings.Count(src, `addEventListener("unhandledrejection"`); n != 1 {
		t.Errorf(`expected exactly one 'unhandledrejection' listener registration, found %d`, n)
	}
}

// WS-F F1: the served spec is normalized to the canonical pattern —
// servers exactly [{url:"/api/v1"}] with all paths RELATIVE to that base.
// The platform's openapi_parser folds servers[0].url + path into the
// registered endpoint path, so given servers[0].url == "/api/v1" a paths
// key that itself starts with /api/ would double-prefix, and /health must
// not be listed (it would register a phantom tool at /api/v1/health).
func TestOpenAPISpec_CanonicalServersAndRelativePaths(t *testing.T) {
	spec := loadOpenAPISpec(t, openAPISpecPath())
	if len(spec.Servers) != 1 || spec.Servers[0].URL != "/api/v1" {
		t.Fatalf("servers must be exactly [{url:\"/api/v1\"}], got %+v", spec.Servers)
	}
	for p := range spec.Paths {
		if !strings.HasPrefix(p, "/") {
			t.Errorf("paths key %q must start with /", p)
		}
		if strings.HasPrefix(p, "/api/") {
			t.Errorf("paths key %q must be relative to servers[0].url (/api/v1) — an /api/-rooted key double-prefixes", p)
		}
		if p == "/health" {
			t.Errorf("/health must not be listed in the served spec — it would register a phantom workspace tool")
		}
	}
}

// WS-F F1 spec↔mux consistency lock: every spec path, folded with
// servers[0].url ("/api/v1") and mounted under MOSES_BASE_PATH, must
// resolve to a registered mux route. This is exactly the address the
// platform's workspace-tool proxy requests (openapi_parser.go folds
// servers[0].url + path; apppath prepends MOSES_BASE_PATH). We resolve
// via mux.Handler (pattern non-empty == route exists) instead of
// ServeHTTP status codes because a registered {id} route legitimately
// answers 404 for a missing resource.
func TestOpenAPISpec_MuxConsistency(t *testing.T) {
	spec := loadOpenAPISpec(t, openAPISpecPath())
	mux := http.NewServeMux()
	registerAPIRoutes(mux, "/apps/t/x")
	param := regexp.MustCompile(`\{[^}]+\}`)
	for p := range spec.Paths {
		urlPath := "/apps/t/x/api/v1" + param.ReplaceAllString(p, "1")
		req := httptest.NewRequest("GET", urlPath, nil)
		if _, pattern := mux.Handler(req); pattern == "" {
			t.Errorf("spec path %q → GET %s does not resolve to any registered route (spec↔mux drift)", p, urlPath)
		}
	}
}

func openAPISpecPath() string {
	return filepath.Join("api", "openapi.json")
}

type openAPISpec struct {
	Servers []struct {
		URL string `json:"url"`
	} `json:"servers"`
	Paths map[string]json.RawMessage `json:"paths"`
}

func loadOpenAPISpec(t *testing.T, specPath string) openAPISpec {
	t.Helper()
	raw, err := os.ReadFile(specPath)
	if err != nil {
		t.Fatalf("read OpenAPI spec %s: %v", specPath, err)
	}
	var spec openAPISpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("parse OpenAPI spec %s: %v", specPath, err)
	}
	return spec
}
