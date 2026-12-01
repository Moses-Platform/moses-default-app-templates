# Moses Fullstack Template (`fullstack-showcase`)

**Go + React + PostgreSQL scaffold with the full Moses platform integration pre-wired**

A multi-service fullstack scaffold: nginx-served React 19 frontend + Go backend + per-app Postgres, deployed as a single multi-service Helm chart. Every Moses platform contract (sub-path routing, tenant pinning, OpenAPI discovery → MCP tool generation, CSP/embedding, browser-log forwarding) is wired and tested — the application code is yours to write.

## What ships wired

### Moses platform integration
- **OpenAPI Discovery**: the backend serves `api/openapi.json`; the platform probes it after deploy and generates one MCP tool per `operationId`
- **Multi-Tenancy**: deploy-pinned tenant identity + a 403 caller cross-check on writes
- **Sub-path routing**: routes registered once under `MOSES_BASE_PATH`; nginx + Vite base + router basename all agree
- **Deployment Pipelines**: agent-execution and App Store (marketplace) install pipelines with in-cluster image builds

### Technical implementation
- **Multi-Service Deployment**: Frontend (nginx+React) + Backend (Go) in single Helm chart
- **Moses Integration**: Header extraction, tenant scoping, context awareness
- **K8s Service Mesh**: Frontend→Backend communication via DNS
- **Production-Ready**: Health checks, CORS, structured logging, graceful shutdown

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                      Kubernetes Cluster                      │
├─────────────────────────────────────────────────────────────┤
│                                                               │
│  ┌──────────────────────┐      ┌──────────────────────┐    │
│  │  Frontend Service    │      │  Backend Service     │    │
│  │  (nginx:alpine)      │─────▶│  (Go + pgx v5)       │    │
│  │  Port: 8080           │      │  Port: 8080          │    │
│  │  - React 19 SPA      │      │  - OpenAPI endpoints │    │
│  │  - nginx proxy       │      │  - Moses headers     │    │
│  │  - Health: /health   │      │  - Health: /health   │    │
│  └──────────────────────┘      └──────────────────────┘    │
│           │                              │                   │
│           │ K8s Service DNS              │                   │
│           │ agent-deployed-app-backend   │                   │
│           └──────────────────────────────┘                   │
│                                                               │
│  Environment Variables (Runtime Injection):                  │
│  - BACKEND_SERVICE_HOST: "agent-deployed-app-backend"       │
│  - BACKEND_SERVICE_PORT: "8080"                             │
│                                                               │
└─────────────────────────────────────────────────────────────┘
```

### Frontend Stack
- **Framework**: React 19 + TypeScript (React Compiler enabled via `babel-plugin-react-compiler`)
- **Build**: Vite 7
- **Data layer**: TanStack Query (`src/api/` — client + hooks + queryKeys factory)
- **Routing**: react-router-dom (a placeholder home page + a 404 route — add yours under `src/pages/`)
- **Server**: nginx with runtime env var substitution
- **Styling**: Moses design tokens (4px grid, system font stack, indigo primary)

### Backend Stack
- **Language**: Go 1.27 (go.mod `1.27.4`)
- **Dependencies**: net/http mux + pgx v5 (`jackc/pgx/v5/stdlib`) for PostgreSQL
- **Runtime**: alpine:3.24.4
- **Middleware**: Moses headers, CSRF rejection, CORS allowlist (off by default), logging
- **API**: OpenAPI 3.0.3 spec at `/api/openapi.json`

### Communication Pattern
```
Browser → Frontend nginx:8080 → Proxy /api/* → Backend:8080
                                      ↓
                        Moses Headers (X-Moses-Tenant-ID, etc.)
                        — caller-context only post-CHAT-pxeo.12 —
```

**Tenant identity (CHAT-pxeo.12).** The backend reads its self-tenant
from the `MOSES_TENANT_ID` env var (via `internal/config.SelfTenantID()`)
and uses it as the authoritative storage/lookup key for every
tenant-scoped table you add. The `X-Moses-Tenant-ID` header is preserved as caller context
(`MosesContext.CallerTenantID`) for audit and the 403 cross-check on
writes — `{"error":"tenant_mismatch","code":"E_TENANT_MISMATCH"}` is
returned when a request supplies a non-empty header that disagrees with
the deploy-pinned env. Toggle the cross-check via
`MOSES_STRICT_TENANT_CHECK=false`. On a deployed pod (`MOSES_DEPLOYED=1`)
the server fail-fast panics if `MOSES_TENANT_ID` is unset; in local dev
it falls back to the sentinel `local-dev`.

**Tenant column typing (CHAT-suvi).** Declare the `tenant_id` column on the
tables you add as `TEXT NOT NULL DEFAULT ''`, not `UUID` — the local-dev
sentinel string `local-dev` is not a UUID and a `UUID NOT NULL` column
rejects it. If you later tighten a column to `UUID NOT NULL`, any rows
written under the sentinel must first be re-tenanted (or purged) — otherwise
the type cast rejects them. The boot-time `MigrateTenant` hook in
`internal/database/migrate_demo.go`, which rewrites legacy
`'local-dev' | 'default' | ''` rows to the deploy-pinned tenant, is where
that migration goes.

## Running Locally

### Option 1: Docker Compose (Recommended)

```bash
# Frontend
cd frontend
docker build -t showcase-frontend .
docker run -p 3000:8080 \
  -e BACKEND_SERVICE_HOST=host.docker.internal \
  -e BACKEND_SERVICE_PORT=8080 \
  showcase-frontend

# Backend (separate terminal)
cd backend
docker build -t showcase-backend .
docker run -p 8080:8080 \
  -e DB_HOST=host.docker.internal \
  -e DB_PASSWORD="${DB_PASSWORD:?Supply the local PostgreSQL credential}" \
  showcase-backend

# Access: http://localhost:3000
```

### Option 2: Development Mode

```bash
# Backend (terminal 1)
cd backend
DB_PASSWORD="${DB_PASSWORD:?Supply the local PostgreSQL credential}" go run cmd/server/main.go
# Listening on :8080

# Frontend (terminal 2)
cd frontend
npm install
npm run dev
# Access: http://localhost:3000 (Vite proxy configured)
```

## Moses Deployment

### Via Agent Execution Pipeline

When an agent pushes `agent/{ticket-id}` and calls `moses_notify_push`:

1. **Config Detection**: `moses-app.config.json` parsed
2. **Image Builds** (in-cluster, Buildah):
   - `agent-<execID[:8]>-frontend:exec-<execID[:8]>`
   - `agent-<execID[:8]>-backend:exec-<execID[:8]>`
3. **Helm Deploy**: Multi-service chart with:
   - Frontend deployment + service (port 8080)
   - Backend deployment + service (port 8080)
   - Environment variable injection
4. **Health Verification**: Both services must pass probes
5. **OpenAPI Discovery**: Backend endpoints probed
6. **MCP Tools Generated** — one per OpenAPI `operationId`, named
   `workspace_<toolKey>_<operationId>`. `backend/api/openapi.json` ships with
   `"paths": {}`, so no tools are registered until you add paths. `/health` is
   deliberately NOT in the spec, so no phantom health tool is ever registered.

### Via App Store (marketplace) install

If listed in the app catalog:

1. **Git Clone**: Shallow clone at the listing's pinned commit
2. **Config Validation**: `moses-app.config.json` required
3. **Shared release pipeline**: in-cluster image build
4. **Helm Deploy**: Services deployed to tenant namespace
5. **OpenAPI Discovery**: 11 standard paths probed
6. **Dynamic MCP Tools**: WorkspaceToolProxy routes calls

### Accessing Deployed App

```bash
# Get ingress URL
kubectl get ingress -n {tenant-namespace}

# Example URL
https://<moses-domain>/apps/{tenant-slug}/{app-slug}/

# Moses gateway headers on authenticated browser requests:
# X-Moses-Tenant-ID: {tenant-uuid}
# X-Moses-User-ID: {user-uuid}
# X-Moses-App-Role: {role or "none"}
# X-Moses-Viewer-Assertion: {short-lived token or "none"}
```

## File Structure

```
fullstack-showcase/
├── moses-app.config.json          # V2 config: hybrid app, 2 docker files, postgres dep
├── moses-app.config.with-secrets.example.json  # secrets.external[] example
├── backend/
│   ├── Dockerfile                 # Multi-stage Go build (golang:1.27.4-alpine3.24 → alpine:3.24.4)
│   ├── go.mod                     # Go 1.27.4, pgx v5
│   ├── cmd/server/
│   │   ├── main.go                # Server entry + buildMux (health/openapi dual-mount)
│   │   ├── demo_routes.go         # Your API route registration hook
│   │   ├── example_test.go        # Worked `things` route example (compiled by CI, never shipped)
│   │   └── main_test.go           # Path-contract + spec↔mux consistency tests
│   ├── internal/
│   │   ├── config/moses.go        # MOSES_TENANT_ID deploy-pin (CHAT-pxeo.12)
│   │   ├── database/
│   │   │   ├── db.go              # Connect/retry/28P01 fail-fast plumbing
│   │   │   └── migrate_demo.go    # Your schema + the tenant-rewrite hook
│   │   ├── handler/               # HTTP handlers — add yours here
│   │   │   ├── health.go          # /health (dual-mounted)
│   │   │   ├── openapi.go         # Serves embedded spec
│   │   │   └── tenant.go          # enforceTenantMatch 403 cross-check (plumbing)
│   │   └── middleware/            # Moses headers, CSRF (vendored), CORS, logging
│   └── api/openapi.json           # OpenAPI 3.0.3 spec, "paths": {} (embedded via api/api.go)
├── frontend/
│   ├── Dockerfile                 # Multi-stage React build (deps layer cached)
│   ├── nginx.conf                 # Template with ${ENV_VARS} + CSP
│   ├── entrypoint.sh              # Renders CSP + sub-path blocks at start
│   ├── package.json
│   ├── vite.config.ts             # React Compiler enabled
│   ├── index.html                 # moses-base-path meta + theme init
│   ├── src/
│   │   ├── main.tsx               # Router basename + browser logger install
│   │   ├── moses-browser-logger.ts  # Vendored BLF-B reporter
│   │   ├── App.tsx                # Router + routes (MOSES ROUTING contract)
│   │   ├── App.test.tsx           # Routing/render smoke test
│   │   ├── App.css                # Moses design tokens
│   │   ├── styles/theme.css
│   │   ├── api/                   # TanStack Query data layer
│   │   │   ├── client.ts          # Typed fetch transport (+ getErrorMessage)
│   │   │   ├── hooks.ts           # useQuery/useMutation hooks (add yours)
│   │   │   ├── queryKeys.ts       # Central query-key factory
│   │   │   ├── example.ts         # Worked `things` client+keys+hooks (type-checked, tree-shaken)
│   │   │   └── queryClient.ts     # Shared client (staleTime/retry defaults)
│   │   ├── utils/baseUrl.ts
│   │   └── components/
│   │       ├── Layout.tsx         # App shell + sidebar nav
│   │       ├── Layout.css
│   │       └── ThemeToggle.tsx
│   └── public/favicon.svg
├── helm/
│   ├── Chart.yaml
│   ├── values.yaml               # Multi-service + postgresql block
│   └── templates/
│       ├── _helpers.tpl
│       ├── deployment.yaml       # Loop over services + env auto-injection
│       ├── service.yaml          # ClusterIP per service
│       └── postgresql.yaml       # Per-app Postgres (emptyDir — ephemeral!)
├── skills/
│   ├── usage.md                 # START HERE: env contract + patterns
│   ├── api-integration.md       # Agent skill: Moses integration patterns
│   └── secrets-tutorial.md      # Runtime secrets declaration
└── README.md                     # This file
```

## Customization Guide

### Adding a New Page

1. **Create Page Component**: `frontend/src/pages/NewPage.tsx`
2. **Add Route**: Update `App.tsx` routes
3. **Add Navigation**: Update `Layout.tsx` navItems
4. **Create Styles**: `frontend/src/pages/NewPage.css`

### Adding a Backend Endpoint

1. **Create Handler**: `backend/internal/handler/things.go` — the worked
   `ThingsHandler` example ships as real, CI-compiled code in
   `backend/internal/handler/example_test.go` (a `_test.go` file so it can
   never reach the binary); move it into its own file
2. **Register Route**: `backend/cmd/server/demo_routes.go` → `registerDemoRoutes`,
   ALWAYS under the `basePath` prefix and exactly ONCE
   (`mux.HandleFunc(basePath+"/api/v1/things", h)`) — a second bare-path
   mount breaks the sub-path deploy contract and fails `cmd/server/main_test.go`
3. **Update OpenAPI**: Add to `backend/api/openapi.json` with an `operationId`,
   using a path key RELATIVE to `servers[0].url` (`/things`, never
   `/api/v1/things`)
4. **Add Data Hook**: `frontend/src/api/hooks.ts` (via `client.ts` + `queryKeys.ts`)

### Changing Resource Limits

Update `helm/values.yaml`:
```yaml
services:
  - name: backend
    resources:
      limits:
        cpu: "500m"      # Increase CPU
        memory: "512Mi"  # Increase memory
```

### Adding Environment Variables

1. **Backend**: Add to `helm/values.yaml` under service env
2. **Frontend**: Add to env and update `entrypoint.sh` envsubst
3. **Access**: `os.Getenv("VAR_NAME")` (Go) or `import.meta.env` (Vite)

Declaring runtime secrets — see [skills/secrets-tutorial.md](skills/secrets-tutorial.md).

## Moses Integration Patterns

### Moses Headers Middleware

```go
// internal/middleware/moses_headers.go — SelfTenantID is env-pinned,
// CallerTenantID comes from the header (audit + 403 cross-check ONLY).
type MosesContext struct {
    SelfTenantID   string
    CallerTenantID string
    UserID         string
    ChartID        string
    // ... more fields
}
```

### Tenant-Scoped Queries

```go
// Always filter by the deploy-pinned self tenant — NEVER by the header value
query := `SELECT * FROM resources WHERE id = $1 AND tenant_id = $2`
db.Query(ctx, query, resourceID, mosesCtx.SelfTenantID)
```

### OpenAPI → MCP Tools

```json
// api/openapi.json — servers[0].url is "/api/v1", so path keys are
// RELATIVE to it. "/api/v1/things" here would double-prefix.
{
  "paths": {
    "/things": {
      "get": {
        "operationId": "listThings",  // ← Tool name generated
        "summary": "List things"
      }
    }
  }
}

// Moses generates: workspace_<toolKey>_listThings
```

## Testing the Deployment

```bash
# 1. Check pods are running
kubectl get pods -n {namespace} | grep fullstack-showcase

# 2. Test backend health
kubectl port-forward -n {namespace} svc/agent-deployed-app-backend 8080:8080
curl http://localhost:8080/health

# 3. Test frontend health
kubectl port-forward -n {namespace} svc/agent-deployed-app-frontend 8080:8080
curl http://localhost:8080/health

# 4. Check frontend→backend communication (nginx proxies /api/* to the backend)
kubectl port-forward -n {namespace} svc/agent-deployed-app-frontend 8080:8080
curl http://localhost:8080/api/openapi.json

# 5. Verify OpenAPI discovery on the backend itself
kubectl port-forward -n {namespace} svc/agent-deployed-app-backend 8080:8080
curl http://localhost:8080/api/openapi.json
```

## Common Issues

### Frontend Can't Reach Backend

**Symptom**: API calls fail with CORS or connection errors

**Fix**: Check environment variables in frontend pod
```bash
kubectl exec -n {namespace} {frontend-pod} -- env | grep BACKEND
# Should show:
# BACKEND_SERVICE_HOST=agent-deployed-app-backend
# BACKEND_SERVICE_PORT=8080
```

### Missing Moses Headers

**Symptom**: `mosesCtx.CallerTenantID` / `UserID` are always empty in handler logs

**Fix**: Ensure app is accessed via Moses ingress, not direct K8s service
```bash
# WRONG: Direct service access
kubectl port-forward svc/agent-deployed-app-frontend 8080:8080

# RIGHT: Via Moses ingress
https://<moses-domain>/apps/{tenant-slug}/{app-slug}/
```

### Health Probes Failing

**Symptom**: Pods restarting, not becoming Ready

**Fix**: Check health endpoint and probe configuration
```bash
kubectl logs -n {namespace} {pod-name}
# Should show: GET /health 200 OK

# Check probe timing
kubectl describe pod -n {namespace} {pod-name}
# Adjust initialDelaySeconds if needed
```

## Production Considerations

### Security
- All user data filtered by `tenant_id`
- RBAC checks on sensitive operations
- CORS restricted to known origins
- No secrets in code or config files
- Health endpoints public, data endpoints protected

### Performance
- Static asset caching (1 year)
- Gzip compression in nginx
- Health probes exclude access logs
- Resource limits prevent runaway pods

### Observability
- Structured logging with request IDs
- Health endpoints for monitoring
- Graceful shutdown (30s timeout)
- Error responses with context

## Learning Resources

### Moses Documentation
- **Architecture**: See `arch.md` for platform overview
- **Deployment**: See `docs/deployment/` for pipeline details
- **MCP Tools**: See `backend/internal/mcp/` for tool implementation
- **Multi-Tenancy**: See `docs/architecture/security/` for RBAC model

### This Template
- **`skills/usage.md`** — START HERE: what ships, the full env-var contract, and the tenancy model
- **`skills/api-integration.md`** — Moses integration patterns (headers, base path, OpenAPI→MCP)
- **`skills/secrets-tutorial.md`** — declaring runtime secrets in `moses-app.config.json`

## Contributing

When enhancing this template:

1. **Follow Moses Standards**:
   - Backend: See `docs/standards/MOSES_BACKEND_STANDARDS.md` (platform repo)
   - Frontend: See `docs/standards/MOSES_UI_UX_STANDARDS.md` (platform repo)

2. **Update Documentation**:
   - Keep README in sync with changes
   - Update skills/ files for agents
   - Maintain OpenAPI spec accuracy

3. **Test Multi-Service**:
   - Verify frontend→backend communication
   - Check Moses headers extraction
   - Test OpenAPI tool generation

## License

Part of the Moses ecosystem. See main repository for license information.

---

**Built with Moses Platform** | React + Go + Kubernetes

## UserID is not authentication

`UntrustedUserID` contains the caller-supplied `X-Moses-User-ID` for audit
context only. Never use it to authorize a request or identify a verified
user. This template has no documented gateway-marker contract; use OIDC or
another verified authentication mechanism for protected features. Public
health checks remain anonymous. The default body cap is 1 MiB; override
`MOSES_MAX_BODY_BYTES` with a positive byte count and handle
`*http.MaxBytesError` as 413 before side effects.

For this split frontend/backend chart, change only
`globalEnv.MOSES_MAX_BODY_BYTES` in `helm/values.yaml` (for example `"52428800"`
for 50 MiB). The chart injects that value into both containers. Rendering fails
if any service-local `env` sets this key, including retained values from an older
chart: "move MOSES_MAX_BODY_BYTES to globalEnv: one value now applies to the frontend proxy and the backend".
Remove the service-local key and move its value to `globalEnv` before deploying.
At startup, the frontend entrypoint validates it and renders nginx's
`client_max_body_size` in bytes; Go reads the same
`MOSES_MAX_BODY_BYTES`. Both default to **1048576 bytes (1 MiB)**. Invalid,
zero, negative or overflowing values fall back to that default; nginx startup
logs `Invalid MOSES_MAX_BODY_BYTES; using default 1048576`. With standalone
containers, pass the same environment value to both containers. Keep the cap
within the outer ingress limit; smaller endpoint-specific limits still apply.

## Security headers, tests and error handling (generated-app rules)

- **Default CSP, no third-party requests.** The nginx config emits `default-src 'self'; script-src 'self'; style-src 'self'; ...` with `frame-ancestors` still driven by `MOSES_EMBEDDING_*`; the theme bootstrap is the external `public/theme-init.js` (no inline script/style). Add new origins deliberately
  (`MOSES_CSP_EXTRA_CONNECT_SRC`, or the policy block in `entrypoint.sh`); never add
  CDN scripts, web fonts or analytics - vendor assets under `public/`.
- **Tests are declared** in `moses-app.config.json` -> `validation.commands`; keep them
  passing and extend them with your code.
- **Error boundary:** `src/components/ErrorBoundary.tsx` wraps the app in `main.tsx`
  (render errors show a readable fallback instead of a blank page).
- **Empty lists are `[]`, not `null`:** use `asList()` from `src/api/client.ts` on every list
  you read from the API, and return empty slices from Go handlers.

## Content policy (CSP) troubleshooting

Your app ships with a default Content-Security-Policy: it may load scripts, styles, images, fonts and
make requests **only from its own origin**, with no inline `<script>` and no `<style>` blocks (inline
`style="..."` attributes are allowed, because UI libraries set them). `frame-ancestors` (who may embed the
app) is always enforced and driven by `MOSES_EMBEDDING_*`.

- **Mode:** `MOSES_CSP_MODE=report-only` (the default in this release) only *reports* violations - nothing is
  blocked. `MOSES_CSP_MODE=enforce` blocks them; it becomes the default in a later release. Set it on the
  app container.
- **See violations:** open the browser console (messages start with "Content Security Policy" /
  "[Report Only]"). If `MOSES_EMBEDDING_REPORT_URI` is set, reports are also sent there.
- **Add an origin deliberately:** `MOSES_CSP_EXTRA_CONNECT_SRC="https://api.example.com"` (space-separated
  `scheme://host[:port]`) widens `connect-src` only (fetch / XHR / WebSocket). Images, fonts, scripts or
  styles from another origin are not supported by a knob: prefer vendoring the file under `public/` (or
  `static/`); if you truly need an origin, edit the policy line in `entrypoint.sh` (`MOSES_CSP_POLICY`;
  `fullstack-unified`: `defaultPolicy` in `main.go`). The block is identical across templates and guarded by
  `tools/check-vendored-runtime.sh`, so change it in every template you copy it from, or expect that check to flag it.
- **Typical causes of a blank page / violation:** a CSS-in-JS library that injects `<style>` tags
  (use CSS files instead), a call to a third-party API (add it as above), an inline `<script>` (move it to a file).
- **Rule: no third-party requests unless a person decided them.** No CDN scripts, web fonts or analytics by
  default; an agent must not add one on its own.
