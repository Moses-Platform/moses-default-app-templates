#!/bin/sh
set -eu

# CHAT-pbup: smoke test for the Moses-aware nginx entrypoint scripts.
# Renders each template's nginx.conf under several MOSES_EMBEDDING_FRAMING
# combinations and grep-asserts the output. Run with:
#
#   ./tests/test_nginx_entrypoint.sh
#
# Exits non-zero on any failure.

REPO_ROOT="$(cd "$(dirname "$0")"/.. && pwd)"
PASS=0
FAIL=0

if ! command -v envsubst >/dev/null 2>&1; then
  echo "SKIP: envsubst not installed (install gettext: brew install gettext / apt-get install gettext)"
  exit 0
fi

# Execute each real entrypoint, with immutable image inputs and only nginx stubbed.
render_template() {
  python3 "${REPO_ROOT}/tests/run_nginx_entrypoint.py" "$1" "$2" "$3" "$4" "$5" "${6:-/}" "${7:-}" "${8:-}"
}

assert() {
  template_dir="$1"
  framing="$2"
  ancestors="$3"
  report="$4"
  expectation="$5"
  must_not="$6"
  base_path="${7:-/}"
  moses_domain="${8:-}"

  out="$(mktemp)"
  render_template "${REPO_ROOT}/${template_dir}/nginx.conf" "$framing" "$ancestors" "$report" "$out" "$base_path" "$moses_domain"
  if ! grep -qE "$expectation" "$out"; then
    echo "FAIL: ${template_dir} framing=${framing} base=${base_path} domain=${moses_domain} expected: ${expectation}"
    echo "--- rendered ---"
    head -80 "$out"
    FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
  if [ -n "$must_not" ] && grep -qE "$must_not" "$out"; then
    echo "FAIL: ${template_dir} framing=${framing} base=${base_path} domain=${moses_domain} must-not matched: ${must_not}"
    head -80 "$out"
    FAIL=$((FAIL + 1))
  fi
  rm -f "$out" "$out.log"
}

# frontend-template
assert "frontend-template"           "public"     ""                                "" \
  "frame-ancestors \\*"                              "^[^#]*add_header X-Frame-Options"
assert "frontend-template"           "denied"     ""                                "" \
  "frame-ancestors 'none'"                           ""
assert "frontend-template"           "moses-only" "https://moses.example.com"       "" \
  "frame-ancestors https://moses.example.com"        ""
assert "frontend-template"           "moses-only" "'self'"                          "/csp" \
  "report-uri /csp;"                                 ""

# fullstack-simple frontend
assert "fullstack-simple/frontend"   "public"     ""                                "" \
  "frame-ancestors \\*"                              "^[^#]*add_header X-Frame-Options"
assert "fullstack-simple/frontend"   "denied"     ""                                "" \
  "frame-ancestors 'none'"                           ""

# fullstack-showcase frontend
assert "fullstack-showcase/frontend" "moses-only" "https://moses.example.com"       "" \
  "frame-ancestors https://moses.example.com"        ""

# CHAT-pbup Bug 2: at a non-root MOSES_BASE_PATH the rendered config must
# include a `location ^~ /apps/<tenant>/<slug>/` rewrite block so asset
# requests resolve. The `^~` modifier wins priority over the regex
# asset-cache location below; without it nginx 404s on
# /apps/x/y/assets/index-*.js (regex location matches first and try_files
# looks at the literal sub-path under html/).
assert "frontend-template"           "moses-only" ""                                "" \
  "location \\^~ /apps/test/x/ \\{"                  ""                                 "/apps/test/x/"
assert "fullstack-simple/frontend"   "moses-only" ""                                "" \
  "location \\^~ /apps/test/x/ \\{"                  ""                                 "/apps/test/x/"
assert "fullstack-showcase/frontend" "moses-only" ""                                "" \
  "location \\^~ /apps/test/x/ \\{"                  ""                                 "/apps/test/x/"

# CHAT-pbup Bug 4: at a non-root MOSES_BASE_PATH the multi-service
# templates must also emit `location ^~ /apps/<tenant>/<slug>/api/` proxy
# block so SPA fetches reach the backend instead of returning index.html.
assert "fullstack-simple/frontend"   "moses-only" ""                                "" \
  "location \\^~ /apps/test/x/api/ \\{"              ""                                 "/apps/test/x/"
assert "fullstack-showcase/frontend" "moses-only" ""                                "" \
  "location \\^~ /apps/test/x/api/ \\{"              ""                                 "/apps/test/x/"

# Root case must NOT emit a sub-path location block — the existing
# `location /` and `location /api/` already handle root deploys.
assert "frontend-template"           "moses-only" ""                                "" \
  "frame-ancestors 'self'"                           "location \\^~"                    "/"

# CHAT-pbup.16: standalone-deploy parity with the platform resolver. When
# framing=moses-only and ALLOWED_ANCESTORS is empty, the rendered CSP must
# include 'self' + the three Tauri origins so Moses Manager (which can run
# as a Tauri shell from the installer) can frame the deployed app even when
# the chart is helm-installed outside the platform.
#
# Source of truth: backend/internal/services/embedding_policy_resolver.go
# (defaultDesktopEmbedOrigins). KEEP IN SYNC.

# Case 1: moses-only + no ancestors + no MOSES_DOMAIN → four-origin default.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "frame-ancestors 'self' tauri://localhost http://tauri.localhost https://tauri.localhost" \
    "https://\\*\\." "/" ""
done

# Case 2: moses-only + no ancestors + MOSES_DOMAIN=example.com → four-origin
# default PLUS https://example.com and the https://*.example.com wildcard
# subdomain (mirrors the resolver's mosesDomain branch for non-localhost
# domains; a CSP wildcard host never matches the apex itself).
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "frame-ancestors 'self' tauri://localhost http://tauri.localhost https://tauri.localhost https://example\\.com https://\\*\\.example\\.com" \
    "" "/" "example.com"
done

# Case 3: moses-only + explicit ALLOWED_ANCESTORS → that exact list, NO
# auto-merge with the chart-parity default. Explicit means explicit.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "https://other.com" "" \
    "frame-ancestors https://other\\.com;" \
    "tauri://localhost" "/" ""
done

# Case 4: moses-only + no ancestors + MOSES_DOMAIN=localhost → four-origin
# default PLUS http://localhost:* https://localhost:* (CSP3 port-wildcard,
# required because the desktop install reaches Moses through a kubectl
# port-forward on a dynamic non-default port; bare-host CSP entries match
# only the scheme's default port and would block the iframe under
# strict engines: Chromium, WebView2, macOS-Chrome). KEEP IN SYNC with
# backend/internal/services/embedding_policy_resolver.go isLocalhostDomain.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "frame-ancestors 'self' tauri://localhost http://tauri.localhost https://tauri.localhost http://localhost:\\* https://localhost:\\*" \
    " https://localhost[^:]" "/" "localhost"
done

# Case 5: localhost FQDN form (trailing dot). Same shape as Case 4.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "http://localhost\\.:\\* https://localhost\\.:\\*" \
    "" "/" "localhost."
done

# Case 6: *.localhost subdomain form (e.g. moses.localhost). Treated as
# localhost-y per the resolver's isLocalhostDomain match-suffix rule.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "http://moses\\.localhost:\\* https://moses\\.localhost:\\*" \
    "" "/" "moses.localhost"
done

# CHAT-pbup.16: each entrypoint must reference MOSES_DOMAIN in the
# moses-only default branch. Guards against someone reverting the
# chart-parity default without the rendered-template tests above also
# tripping (e.g. by hardcoding the four-origin list back to 'self').
for ep in frontend-template/entrypoint.sh fullstack-simple/frontend/entrypoint.sh fullstack-showcase/frontend/entrypoint.sh; do
  if grep -q "MOSES_DOMAIN" "${REPO_ROOT}/${ep}" && \
     grep -q "tauri://localhost" "${REPO_ROOT}/${ep}"; then
    PASS=$((PASS + 1))
  else
    echo "FAIL: ${ep} missing CHAT-pbup.16 chart-parity default (MOSES_DOMAIN + tauri://localhost)"
    FAIL=$((FAIL + 1))
  fi
done

# CHAT-t5d1u.24 (WS-F F0c): apex/custom-hostname forwarding. Custom-hostname
# routes serve the app at the HOST ROOT with no rewrite while the pod env
# keeps the canonical MOSES_BASE_PATH, so root-relative /api/ requests must
# be forwarded onto the backend's MOSES_BASE_PATH-prefixed routes. The ROOT
# `location /api/` block therefore carries ${MOSES_BASE_PATH_PREFIX}/api/ as
# its proxy_pass URI. At a non-root base path the rendered root block must
# point at /apps/<t>/<s>/api/ (and /apps/<t>/<s>/__moses/ for fullstack-chat,
# whose backend mounts the mosesproxy InvokePath under basePath too).
for tmpl in fullstack-oidc/frontend fullstack-simple/frontend fullstack-chat/frontend fullstack-showcase/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "proxy_pass http://example-backend:8080/apps/t/x/api/;" \
    "" "/apps/t/x/"
done
assert "fullstack-chat/frontend" "moses-only" "" "" \
  "proxy_pass http://example-backend:8080/apps/t/x/__moses/;" \
  "" "/apps/t/x/"

# Regression: at the root base path the prefix is empty and the rendered
# root block must be byte-identical to the historical plain pass-through.
for tmpl in fullstack-oidc/frontend fullstack-simple/frontend fullstack-chat/frontend fullstack-showcase/frontend; do
  assert "$tmpl" "moses-only" "" "" \
    "proxy_pass http://example-backend:8080/api/;" \
    "proxy_pass http://example-backend:8080/apps" "/"
done
assert "fullstack-chat/frontend" "moses-only" "" "" \
  "proxy_pass http://example-backend:8080/__moses/;" \
  "" "/"

# CHAT-yfmwv: the sub-path API proxy MUST forward the prefix UNCHANGED. The
# backend registers its API + the mosesproxy InvokePath under MOSES_BASE_PATH
# (buildMux), so a `proxy_pass .../api/;` URI part — which makes nginx strip
# the matched location prefix — would 404 every API call through the ingress.
# Assert each real entrypoint carries the no-URI pass-through form.
for ep in fullstack-simple/frontend/entrypoint.sh fullstack-showcase/frontend/entrypoint.sh fullstack-chat/frontend/entrypoint.sh; do
  if grep -qF 'proxy_pass http://${BACKEND_SERVICE_HOST}:${BACKEND_SERVICE_PORT}/' "${REPO_ROOT}/${ep}"; then
    echo "FAIL: ${ep} sub-path proxy_pass carries a URI part — it strips MOSES_BASE_PATH and the backend 404s (CHAT-yfmwv)"
    FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
done

# Exercise real startup validation, including the malformed-value fallback branch.
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  for value in default 52428800 '+00052428800' '1m; injected on;' 0 -1 9223372036854775808; do
    expected=1048576
    invalid=yes
    case "$value" in
      default) value=""; invalid=no ;;
      52428800|+00052428800) expected=52428800; invalid=no ;;
    esac
    out=$(mktemp)
    render_template "${REPO_ROOT}/${tmpl}/nginx.conf" moses-only '' '' "$out" / '' "$value"
    if grep -qxE "[[:space:]]*client_max_body_size ${expected};" "$out" &&
       ! grep -q 'injected on' "$out"; then
      PASS=$((PASS + 1))
    else
      echo "FAIL: $tmpl body limit '$value' expected $expected"; FAIL=$((FAIL + 1))
    fi
    if [ "$invalid" = yes ]; then
      if grep -qF 'Invalid MOSES_MAX_BODY_BYTES; using default 1048576' "$out.log"; then
        PASS=$((PASS + 1))
      else
        echo "FAIL: $tmpl malformed body limit did not log fallback"; FAIL=$((FAIL + 1))
      fi
    elif grep -qF 'Invalid MOSES_MAX_BODY_BYTES' "$out.log"; then
      echo "FAIL: $tmpl valid body limit logged fallback"; FAIL=$((FAIL + 1))
    fi
    rm -f "$out" "$out.log"
  done
done

# ---------------------------------------------------------------------------
# Default Content-Security-Policy for the generated app. Every CSP header the
# rendered config emits (server level + the /assets/ block) must carry the full
# policy, no inline/eval allowances, nothing third-party, and frame-ancestors
# must stay driven by the MOSES_EMBEDDING_* variables.
# ---------------------------------------------------------------------------
csp_lines() { grep -E '^[[:space:]]*add_header Content-Security-Policy "' "$1"; }
report_only_lines() { grep -E '^[[:space:]]*add_header Content-Security-Policy-Report-Only "' "$1"; }

# The policy-content assertions below run in enforce mode (default is report-only).
export MOSES_CSP_MODE=enforce

for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  out=$(mktemp)
  render_template "${REPO_ROOT}/${tmpl}/nginx.conf" moses-only "https://moses.example.com" "/csp-report" "$out" / ''
  n_csp=$(csp_lines "$out" | wc -l | tr -d ' ')
  if [ "$n_csp" -lt 2 ]; then
    echo "FAIL: $tmpl renders $n_csp CSP headers (expected server + /assets/ blocks)"; FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
  for directive in "default-src 'self'" "script-src 'self'" "style-src 'self'" "img-src 'self' data: blob:" \
                   "font-src 'self'" "connect-src 'self'" "object-src 'none'" "base-uri 'self'" "form-action 'self'" "style-src-attr 'unsafe-inline'" \
                   "frame-ancestors https://moses.example.com" "report-uri /csp-report"; do
    missing=$(csp_lines "$out" | grep -vF "$directive" | wc -l | tr -d ' ')
    if [ "$missing" -ne 0 ]; then
      echo "FAIL: $tmpl has a CSP header without: $directive"; FAIL=$((FAIL + 1))
    else
      PASS=$((PASS + 1))
    fi
  done
  if csp_lines "$out" | sed "s/style-src-attr 'unsafe-inline'//" | grep -qE 'unsafe-inline|unsafe-eval'; then
    echo "FAIL: $tmpl CSP allows unsafe-inline/unsafe-eval"; FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
  # Nothing third-party by default: with frame-ancestors/report-uri removed, no scheme://host is left.
  if csp_lines "$out" | sed -E 's/frame-ancestors [^;]*;//; s/report-uri [^;]*;//' | grep -qE 'https?://'; then
    echo "FAIL: $tmpl default CSP names an external origin"; FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
  grep -q 'X-Content-Type-Options nosniff' "$out" && grep -q 'Referrer-Policy' "$out" && PASS=$((PASS + 1)) || { echo "FAIL: $tmpl missing nosniff/Referrer-Policy"; FAIL=$((FAIL + 1)); }
  rm -f "$out" "$out.log"
done

# The identity-provider origin comes from MOSES_OIDC_ISSUER (scheme://host[:port]
# only, never the path) and widens form-action / connect-src / frame-src.
out=$(mktemp)
MOSES_OIDC_ISSUER="https://login.example.com:8443/realms/moses" \
  render_template "${REPO_ROOT}/fullstack-oidc/frontend/nginx.conf" moses-only "" "" "$out" / ''
for directive in "form-action 'self' https://login.example.com:8443;" "connect-src 'self' https://login.example.com:8443;" "frame-src 'self' https://login.example.com:8443;"; do
  if csp_lines "$out" | grep -vqF "$directive"; then
    echo "FAIL: oidc CSP missing IdP in: $directive"; FAIL=$((FAIL + 1))
  else
    PASS=$((PASS + 1))
  fi
done
if csp_lines "$out" | grep -q '/realms'; then
  echo "FAIL: oidc CSP leaked the issuer path"; FAIL=$((FAIL + 1))
else
  PASS=$((PASS + 1))
fi
rm -f "$out" "$out.log"

# A hostile / malformed issuer or extra origin must never reach the nginx config.
out=$(mktemp)
MOSES_OIDC_ISSUER='https://idp.example.com"; add_header X-Pwn 1; "' \
MOSES_CSP_EXTRA_CONNECT_SRC="https://api.example.com 'unsafe-inline' https://x.example;evil" \
  render_template "${REPO_ROOT}/fullstack-oidc/frontend/nginx.conf" moses-only "" "" "$out" / ''
if grep -q 'X-Pwn' "$out" || grep -qE "connect-src[^;]*unsafe-inline" "$out" || grep -q 'evil' "$out"; then
  echo "FAIL: hostile CSP input reached the rendered config"; FAIL=$((FAIL + 1))
else
  PASS=$((PASS + 1))
fi
if csp_lines "$out" | grep -qF "connect-src 'self' https://api.example.com;"; then
  PASS=$((PASS + 1))
else
  echo "FAIL: valid MOSES_CSP_EXTRA_CONNECT_SRC origin dropped (or invalid one kept)"; csp_lines "$out" | head -2; FAIL=$((FAIL + 1))
fi
rm -f "$out" "$out.log"

# ---------------------------------------------------------------------------
# MOSES_CSP_MODE: default report-only. frame-ancestors (+ report-uri) is ALWAYS
# in an enforced Content-Security-Policy header (it is ignored in report-only);
# the rest of the policy is enforced only with MOSES_CSP_MODE=enforce.
# ---------------------------------------------------------------------------
for tmpl in frontend-template fullstack-simple/frontend fullstack-showcase/frontend fullstack-chat/frontend fullstack-oidc/frontend; do
  for mode in default report-only enforce bogus; do
    out=$(mktemp)
    if [ "$mode" = default ]; then unset MOSES_CSP_MODE; else MOSES_CSP_MODE="$mode"; export MOSES_CSP_MODE; fi
    render_template "${REPO_ROOT}/${tmpl}/nginx.conf" moses-only "https://moses.example.com" "/csp-report" "$out" / ''
    n_enf=$(csp_lines "$out" | wc -l | tr -d ' ')
    n_ro=$(report_only_lines "$out" | wc -l | tr -d ' ')
    fa_bad=$(csp_lines "$out" | grep -vF "frame-ancestors https://moses.example.com; " | wc -l | tr -d ' ')
    if [ "$mode" = enforce ]; then
      ok=1
      [ "$n_ro" -eq 0 ] || ok=0
      csp_lines "$out" | grep -vqF "default-src 'self'" && ok=0
    else
      ok=1
      [ "$n_ro" -eq "$n_enf" ] || ok=0
      csp_lines "$out" | grep -qF "default-src" && ok=0
      report_only_lines "$out" | grep -vqF "default-src 'self'" && ok=0
      report_only_lines "$out" | grep -vqF "style-src-attr 'unsafe-inline'" && ok=0
      report_only_lines "$out" | grep -qF "frame-ancestors" && ok=0
      report_only_lines "$out" | grep -vqF "report-uri /csp-report" && ok=0
    fi
    [ "$n_enf" -ge 2 ] && [ "$fa_bad" -eq 0 ] || ok=0
    if [ "$ok" -eq 1 ]; then PASS=$((PASS + 1)); else echo "FAIL: $tmpl MOSES_CSP_MODE=$mode (enforced=$n_enf report-only=$n_ro)"; csp_lines "$out" | head -1; report_only_lines "$out" | head -1; FAIL=$((FAIL + 1)); fi
    rm -f "$out" "$out.log"
  done
done
export MOSES_CSP_MODE=enforce

echo
echo "Passed: $PASS  Failed: $FAIL"
[ "$FAIL" -eq 0 ]
