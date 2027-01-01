# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

Portico is a Wails 3 desktop app (Go backend + Vue 3/TypeScript frontend) that runs a loopback relay on `127.0.0.1:18100` (fixed port) in front of Claude Code, Codex and Gemini CLI. It rewrites each CLI's config to point at the relay, routes requests to a user-chosen provider, records usage and cost, and aggregates MCP servers behind `/mcp`. All data lives in `~/.portico/`.

## Commands

Prerequisites: Go 1.26+, Node 20.19+/22.12+ with pnpm 9, Wails CLI `go install -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`. On Linux: `libgtk-3-dev libwebkit2gtk-4.1-dev`.

```sh
wails3 task dev                         # desktop app with hot reload (Vite on port 9245, override via WAILS_VITE_PORT)
wails3 task build                       # build for current OS
wails3 task package                     # production packaging
wails3 task common:generate:bindings    # regenerate frontend/bindings after changing Go methods/structs exposed to the UI
```

CI checks (run these before a PR):

```sh
go vet -tags gtk3 ./...
go test -tags gtk3 -race -count=1 ./...
cd frontend && pnpm install --frozen-lockfile && pnpm run build   # vue-tsc type-check + Vite build
```

Single package / single test:

```sh
go test -tags gtk3 -race -count=1 ./internal/interfaces/http/relay/ -run TestName
```

Build gotchas:
- `main.go` embeds `frontend/dist` via `//go:embed all:frontend/dist`, so `go vet`/`go test ./...` fail to compile the root package until the frontend has been built at least once.
- `frontend/bindings/` is generated and gitignored; the frontend won't type-check until bindings are generated (needs the Go side to compile).
- Browser-only UI preview without the Go backend: `cd frontend && pnpm dev`. `main.ts` probes `/wails/runtime`, and if it's missing installs `src/mocks/installMockTransport.ts`, which answers binding calls by methodID with data from `src/mocks/demoData.ts`. New binding methods return `null` there until a mock handler is added.
- Linux builds use Wails' GTK3 backend (`-tags gtk3`, set in `build/linux/Taskfile.yml`) because the minimum supported system is Ubuntu 22.04, whose GTK4 is too old. Without the tag, Go commands that compile the root package look for GTK4.
- An optional `.env.local` (see `.env.local.example`) is loaded by Taskfile for local build proxies.

## Architecture

### Backend layout (DDD-style bounded contexts)

Each context under `internal/` (`routing`, `sessions`, `observability`, `platformproxy`, `mcpgateway`, `configsync`) is split into `domain / application / infrastructure`, with dependencies pointing inward. Two adapter layers sit on top:
- `internal/interfaces/wails/`: `*Facade` types registered as Wails services. Their exported methods become the TS functions in `frontend/bindings/portico/internal/interfaces/wails/<facade>`.
- `internal/interfaces/http/relay/`: Gin HTTP server for the CLI relay, which also mounts the MCP gateway at `/mcp`.

`internal/app/bootstrap/container.go` is the composition root. It builds every store/service/facade, wires the relay with injected options (session cache, request-log sink, token parser per platform, MCP gateway), and registers services with Wails. New services and facades go here, and new facades must also be added to `ApplicationServices()`.

### Storage

SQLite via `modernc.org/sqlite` (pure Go). Connections are registered by name in a global registry (`internal/shared/storage`): `default` (`app.db`), `request_log`, `session`. Schema creation and lightweight forward migrations (`storage.EnsureColumns`) run in `internal/app/bootstrap/storage_initializer.go` / `storage_migration.go`. Tests open isolated named connections (see `*_test.go` helpers such as `openRoutingTestDB`) and must never touch the real `~/.portico`.

### Relay request flow (`internal/interfaces/http/relay`)

`http.go` registers routes per platform (`/v1/messages` → Claude, `/responses[/compact]` → Codex, `/gemini/v1beta/*` and `/gemini/v1/*` → Gemini). Each request goes through these steps:
1. `inboundAuthMiddleware` (`auth.go`) accepts only the placeholder token `portico`.
2. A per-platform handler extracts request meta (model, session id).
3. `routing.go` resolves the provider: the session-bound provider (looked up by `kernel.ProviderID`) wins, otherwise the CLI's current provider. A binding whose provider is gone, archived or can't serve the model is cleared and the request falls back to the current provider. Disallowed models are rejected, not rerouted. Upstream errors never bind a session.
4. Model mapping and request-body replacement rules (`request_body_replacements.go`) are applied to the raw body bytes using gjson/sjson. The body is never unmarshalled into structs, so unknown fields survive.
5. Inbound credential headers are stripped, the provider key is injected, and the request is forwarded through the shared client in `proxy_client.go` (per-provider proxy/TLS settings).
6. The response is streamed back byte for byte while token usage is parsed from SSE `data:` lines or the JSON response. Request logs are written asynchronously via `observability/infrastructure.RequestLogWriter`. For Codex, `codex_stream.go` decides success or failure from the `response.completed/failed/incomplete` events, not from the HTTP 200 status.

**Invariant:** request/response passthrough must stay byte-exact, and the only allowed edits are the `model` field and the user's body rules. Extend the passthrough and response-boundary tests rather than weakening them. Once the response writer has started writing, never append JSON error bodies. Set `PORTICO_DEBUG_RELAY=1` for verbose relay logs.

### Other contexts worth knowing

- `routing`: providers, per-platform route profiles, model mapping schemes, connectivity probes. `RegisterProxyConfigSink` pushes global proxy settings to the relay when preferences are saved, including after a configsync restore. `RegisterProviderLifecycleSink` (implemented by `sessions.Service`) unbinds sessions when a save or restore deletes or archives providers.
- `sessions`: session → provider stickiness, an LRU cache in front of SQLite, and a periodic cleanup runner.
- `platformproxy`: surgical, reversible edits to CLI config files. It uses raw JSON edits (`json_edit.go`) for Claude, TOML AST-offset edits (`toml_edit.go`) for Codex, and dotenv line edits (`env_edit.go`) for Gemini, so unrelated keys, ordering and comments survive. Previous values are snapshotted to `~/.portico/platformproxy/<platform>.json` (0600) and written with atomic file writes. It also injects the `portico` MCP entry into Claude and Codex configs.
- `mcpgateway`: the aggregator runs a reconciler that keeps upstream (stdio / streamable HTTP) connections in sync with the DB and exposes tools named `<server>__<tool>` (hash suffix past 64 chars). HTTP upstreams with `authType: "oauth"` follow the MCP authorization spec via `application/oauth.go` (`OAuthManager`). Background connects only ever use stored tokens (`mcp_oauth_credentials` in `app.db`); with none, the upstream sits in `needs_auth` and is not retried. Only the user-triggered `StartOAuth` runs discovery, client registration and the browser flow. The redirect lands on the relay at `GET /mcp/oauth/callback`, the one relay route registered before `inboundAuthMiddleware`; it is guarded by the single-use `state`.
- `observability`: request-log queries, stats and cost tiers. Logs are retained for 30 days.
  - **Cost is frozen at write time.** `RequestLogWriter` prices each request once and stores `total_cost`, `has_pricing`, `pricing_kind` and `pricing_key`. Lists and stats only read these columns and never reprice. Startup maintenance only backfills rows whose `total_cost` is NULL.
  - **Price precedence** increases from the bundled LiteLLM table in `resources/model-pricing` through the downloaded table, synced overrides in `model_synced_overrides`, the user's read-only override file `~/.portico/model_prices_and_context_window.json` and finally custom prices from `model_custom_prices` in `app.db`. `PricingTableManager` refreshes `~/.portico/model-pricing/litellm.json` on demand and disables it when the bundled table's SHA changes.
  - **One pricing service.** The composition root builds a single service shared by the writer, maintenance and `PricingService`. Load custom prices and the downloaded table before the relay starts.
  - **Matching** (`resources/model-pricing/match.go`) goes in this order: custom price, exact key or normalized name, then the provider-prefixed entry with the same last segment. That last step counts as exact for first-party providers and estimated otherwise. Next come neutral suffixes (dates, Bedrock `-v1:0`, latest/preview/exp), matched as estimated; anything else is none. There is no substring fuzzy matching, and `highspeed`, `fast` and similar suffixes are never stripped.
- `configsync` provides manual WebDAV upload, restore and local rollback. `PreviewSync` returns a redacted diff and a single-use token. `ConfirmSync` rechecks both sides. Each v3 upload appends a timestamped file with a content checksum. Portico uses scrypt and AES-256-GCM for local encryption. Legacy v1 and v2 files remain readable and restore only profiles and preferences. V3 includes pricing, managed plugins, registered skill files, MCP settings, global instructions and client choices. Plugin restore and additive client setup each require opt-in. Keep OAuth tokens, WebDAV settings, CLI backups, logs, usage and session bindings on the device.

**Invariant:** a provider is identified only by `kernel.ProviderID` (a UUID string the backend assigns on first save; immutable, never reused, unique across platforms and devices). Session bindings, request logs, the default provider and mapping-scheme provenance all reference the ID; the provider name is a renameable display field and must never be used to look anything up. The frontend submits new providers with an empty ID. `kernel.LegacyProviderID(platform, name)` exists only to convert pre-ID data (v1.0.0 databases, v1 sync snapshots, legacy JSON config); don't call it from runtime paths.

### Frontend (`frontend/src`)

Vue 3 + vue-router + vue-i18n + Tailwind 4, with no store framework: state lives in feature composables (`components/<Feature>/use*.ts`, `composables/`). `services/*.ts` wrap the generated Wails bindings, so components call services rather than bindings directly. Pages are under `components/<Feature>/Index.vue`, routed from `router/index.ts`.

## Conventions

- User-facing strings go in **both** `frontend/src/locales/en.json` and `zh.json` with symmetric key sets.
- Code comments and many log/error messages are written in Chinese. Follow the surrounding style.
- Commits use Conventional Commit prefixes (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`).
- Run `go test -race` after touching the relay, session cache, or MCP gateway.
- Releases: pushing a `v*` tag triggers `.github/workflows/release.yml`; `scripts/publish_release.sh <tag> [notes-file]` is the local equivalent.
