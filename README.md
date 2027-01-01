<div align="center">

<img src="build/appicon-128.png" alt="Portico" width="88" height="88" />

# Portico

**The API provider control center for AI coding CLIs.**

[Claude Code](https://github.com/anthropics/claude-code) · [Codex](https://github.com/openai/codex) · [Gemini CLI](https://github.com/google-gemini/gemini-cli)

[Download](https://github.com/blueshark0/Portico/releases/latest) · [Quick start](#quick-start) · [How it works](#how-it-works) · [MCP gateway](#mcp-gateway) · [Contributing](#contributing)

**English** · [简体中文](README.zh-CN.md)

[![CI](https://github.com/blueshark0/Portico/actions/workflows/test.yml/badge.svg)](https://github.com/blueshark0/Portico/actions/workflows/test.yml)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)
![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Wails v3](https://img.shields.io/badge/Wails-v3-DF0000)
![Vue 3 + TypeScript](https://img.shields.io/badge/Vue-3%20%2B%20TypeScript-42b883?logo=vue.js&logoColor=white)

</div>

Portico is a cross-platform desktop app that sits between your AI coding CLIs and their API providers. It runs a local relay on `127.0.0.1:18100`, points each CLI at it, and forwards requests to the provider you choose — with session-aware routing, model remapping, per-request usage and cost tracking, and an aggregated MCP endpoint.

- **One local address for every CLI.** Switch providers in the app or with the <kbd>⌘K</kbd> / <kbd>Ctrl+K</kbd> palette, without editing CLI config files again.
- **Routing you can reason about.** Each CLI has a current provider, and a session stays with the provider that served it. No hidden retry chains, no silent fallbacks.
- **Know what you spend.** Tokens, cache reads and writes, estimated cost, time to first response and total duration for every request.
- **Transparent by design.** Requests and responses — including SSE streams — are forwarded byte for byte. Only the `model` field and your own body-rewrite rules touch the payload.
- **Careful with your configs.** Portico patches only the fields it manages, keeps their previous values, and restores them when you turn integration off.

Built with [Wails 3](https://v3.wails.io) (Go) and Vue 3 + TypeScript. All data stays on your machine.

## Preview

<img src="resources/images/portico.png" alt="Portico dashboard" width="100%" />

<details>
<summary>More screenshots — dark mode, providers, usage logs, sessions, MCP servers</summary>
<br />

<img src="resources/images/portico-dark.png" alt="Dashboard, dark mode" width="100%" />
<img src="resources/images/portico-providers.png" alt="Provider management" width="100%" />
<img src="resources/images/portico-logs.png" alt="Usage logs" width="100%" />
<img src="resources/images/portico-logs-dark.png" alt="Usage logs, dark mode" width="100%" />
<img src="resources/images/portico-sessions.png" alt="Sessions" width="100%" />
<img src="resources/images/portico-mcp.png" alt="MCP servers" width="100%" />
</details>

## Features

| | |
| --- | --- |
| **Provider management** | Separate provider profiles per CLI, quick switching with <kbd>⌘K</kbd> / <kbd>Ctrl+K</kbd>, connection tests, copying profiles across CLIs, and archive / restore. |
| **Predictable routing** | A session is bound to the provider that served it. Switching the current provider affects new sessions; an invalid binding (provider deleted, archived, or unable to serve the model) is cleared and re-bound automatically. |
| **Model control** | Per-provider model allowlists (exact or wildcard), named **model mapping schemes** you can save and switch between (`claude-*` → `anthropic/claude-*`), and request-body override / conditional-replace rules. |
| **Networking** | Global HTTP proxy with per-provider inherit / custom / direct overrides, and an explicit, per-provider TLS-skip option for local intercepting proxies. |
| **Usage & cost** | Per-request log with tokens, cache, cost, first response time, duration and status; an overview dashboard with success rate, token breakdown and a 7-day trend; per-session traces; application logs. |
| **MCP gateway** | Aggregate stdio and Streamable HTTP MCP servers behind one endpoint (`/mcp`) with namespaced tools (`<server>__<tool>`), per-upstream call timeouts, connection tests and diagnostics, and one-click injection into Claude Code and Codex. |
| **Sync & preferences** | Manual WebDAV uploads, change previews, version history and work settings restore. Portico encrypts snapshots locally with scrypt and AES-256-GCM and backs up settings before each restore. Choose light, dark or system theme and English or Chinese. |
| **Desktop shell** | System tray with light and dark icons, and dock visibility control on macOS. |

## Supported clients

| CLI | Relay endpoints | Managed config fields | MCP injection |
| --- | --- | --- | --- |
| **Claude Code** | `POST /v1/messages` | `~/.claude/settings.json` → `env.ANTHROPIC_BASE_URL`, `env.ANTHROPIC_AUTH_TOKEN` | `~/.claude.json` → `mcpServers.portico` |
| **Codex** | `POST /responses`, `POST /responses/compact` | `~/.codex/config.toml` → `model_provider`, `model_providers.portico.*`; `~/.codex/auth.json` → `OPENAI_API_KEY` | `~/.codex/config.toml` → `[mcp_servers.portico]` |
| **Gemini CLI** | `POST /gemini/v1beta/*`, `POST /gemini/v1/*` | `~/.gemini/.env` → `GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY` | — (connect it manually, see [MCP gateway](#mcp-gateway)) |

The CLIs authenticate to the relay with the placeholder token `portico`, never with your real key. Portico strips client credentials and injects the selected provider's API key on the outbound request only. The relay listens on loopback and is not exposed to your network.

## Installation

Grab a build from [**Releases**](https://github.com/blueshark0/Portico/releases/latest).

| Platform | Asset |
| --- | --- |
| Debian / Ubuntu · x86_64 | `portico-linux-amd64.deb` |
| Fedora / RHEL · x86_64 | `portico-linux-amd64.rpm` |
| Arch Linux · x86_64 | `portico-linux-amd64.pkg.tar.zst` |
| Other Linux · x86_64 | `portico-linux-amd64.AppImage` |

Releases currently target x86_64 Linux only. Other platforms can [build from source](#building-from-source). The minimum supported system is Ubuntu 22.04. The packages need GTK 3 and WebKit2GTK 4.1.

<!-- macOS and Windows releases are paused. Restore these rows and notes together with release.yml.
| macOS · Apple Silicon | `portico-macos-arm64.zip` |
| macOS · Intel | `portico-macos-amd64.zip` |
| Windows · x64 installer | `Portico-amd64-installer.exe` |
| Windows · x64 portable | `Portico.exe` |

**macOS.** Unzip and move `Portico.app` to `/Applications`. Release builds are ad-hoc signed, not notarized, so Gatekeeper may refuse the first launch:

```sh
xattr -cr /Applications/Portico.app
```

…or approve the app once under *System Settings → Privacy & Security*.

**Windows.** The NSIS installer bootstraps the WebView2 runtime if needed; the portable executable requires WebView2 to be installed already.
-->

## Quick start

1. **Add a provider** under *Providers → Add provider*: a name, the CLI it belongs to, its API base URL and API key. *Test connection* checks reachability without sending credentials or consuming API quota.
2. **Make it current** with *Set as current*, or pick it from the <kbd>⌘K</kbd> / <kbd>Ctrl+K</kbd> palette.
3. **Enable integration** for that CLI on the Dashboard with the *Managed by Portico* toggle. Portico rewrites only the fields listed above and stores their previous values.
4. **Restart the CLI** if it was already running, then work as usual. Every request now flows through Portico.

After that, switching providers is an in-app action — no config editing, no restart. Note that an **existing session keeps its provider**; switching affects new sessions. To move a live session, use *Sessions → Unbind session*, or start a new session in the CLI.

Turning the toggle off restores the previous values. Provider names and API keys are stored locally in `~/.portico/app.db`.

## How it works

```mermaid
flowchart LR
    CC["Claude Code"]
    CX["Codex"]
    GM["Gemini CLI"]

    subgraph Portico["Portico · 127.0.0.1:18100"]
        direction TB
        AUTH["Placeholder-token auth"]
        ROUTE["Session + current provider routing"]
        MAP["Model mapping and body rules"]
        FWD["Key injection and forwarding"]
        MCP["MCP gateway /mcp"]
        LOG[("Usage and cost · SQLite")]
        AUTH --> ROUTE --> MAP --> FWD
        ROUTE -.->|usage| LOG
    end

    CC --> AUTH
    CX --> AUTH
    GM --> AUTH
    FWD --> P1["Claude provider"]
    FWD --> P2["Codex provider"]
    FWD --> P3["Gemini provider"]
    CC -.->|MCP tools| MCP
    CX -.->|MCP tools| MCP
    MCP --> U1["stdio MCP servers"]
    MCP --> U2["HTTP MCP servers"]
```

Each request goes through five steps:

1. **Authenticate.** The inbound token must be the `portico` placeholder (`Authorization`, `X-Api-Key`, `X-Goog-Api-Key` or `?key=`); anything else gets a `401`.
2. **Resolve.** The session's bound provider wins; otherwise the CLI's current provider is used. A request whose model the provider does not allow is rejected rather than silently rerouted. Upstream errors are returned verbatim and never bind a session.
3. **Rewrite.** The requested model is mapped to the provider's own model name, and your body-rewrite rules are applied. The body stays raw bytes throughout — unknown fields are preserved.
4. **Forward.** Client credentials are stripped, the provider key is injected, and the request goes out through a shared HTTP client using the provider's proxy and TLS settings. Cancelling the CLI request cancels the upstream one.
5. **Record.** Token usage is parsed from SSE `data:` lines or the response JSON without altering the stream, and written to `request_log.db` in the background. Cost is estimated once, when the request is recorded, and stays fixed for that record.

### What changes on disk

Integration is opt-in per CLI and reversible. Portico uses field-level patches — raw JSON edits for Claude Code, AST-offset edits for Codex TOML, line edits for Gemini dotenv — so unrelated keys, ordering and comments survive. Previous values live in `~/.portico/platformproxy/<platform>.json` (mode `0600`, since a snapshot may contain an old API key) and are restored when you disable integration.

## MCP gateway

Portico also aggregates your MCP servers into a single Streamable HTTP endpoint, so every CLI shares one tool inventory instead of each running its own copies.

| | |
| --- | --- |
| **Endpoint** | `http://127.0.0.1:18100/mcp` (POST / GET / DELETE) |
| **Auth** | `Authorization: Bearer portico` |
| **Upstreams** | `stdio` (command, args, env) or `http` (Streamable HTTP URL, headers) |
| **Upstream auth** | None, bearer token, custom headers, or OAuth (browser sign-in) for remote servers that follow the MCP authorization spec |
| **Tool naming** | `<server>__<tool>`, e.g. `context7__resolve-library-id`; names over 64 chars get a hash suffix |
| **Safety** | Upstream headers are only sent to the host they were configured for, so a redirect cannot exfiltrate credentials. Server names may not contain `__`. |

1. Add servers on the **MCP Servers** page, test the connection, and enable them.
2. Turn on CLI injection for **Claude Code** and **Codex**; only the `portico` entry is touched, your own MCP entries are left alone. Restart the CLI to pick it up.
3. Use **Gateway diagnostics** to inspect upstream health, latency, tool schemas and downstream naming.

**Automatic MCP authentication.** Select an HTTP service when importing a repository or configuration to check its authentication requirements. Portico shows **Authorize** when the server returns a `401` with a Bearer challenge. If the challenge header is missing, Portico checks same-origin OAuth protected resource metadata. Explicit authentication settings and static `Authorization` headers take precedence. Only clicking **Authorize** opens the browser. Portico saves tokens when you confirm the import. You can also sign in later from plugin details. For earlier repository imports, use **Check for updates** to enable detection.

**OAuth upstreams.** For a remote server that requires sign-in, choose **OAuth** as the auth method, save, then click **Authorize** in the server details. Portico discovers the authorization server, registers itself as a client, opens your browser and stores the resulting tokens in `app.db`, refreshing them as needed. The redirect lands on `http://127.0.0.1:18100/mcp/oauth/callback`, so the sign-in has to happen in a browser on the same machine. Under **Advanced** you can set the client name used for registration, or supply a pre-registered client ID (and secret) for services that do not allow automatic registration. Services that only accept allow-listed clients will reject the registration.

For any other MCP client that supports Streamable HTTP, connect manually to the endpoint above with the bearer header. Enabled upstreams and their tools are visible downstream immediately, and upstream `tools/list_changed` notifications refresh the registry without a reconnect.

## Skills

Open **Skills → Import skills** and choose a GitHub repository or local folder. GitHub accepts `owner/repo`, HTTPS and SSH addresses. Configure non-interactive Git access for private repositories. Select the root of an existing clone to track its current branch. Plain skill folders do not require Git.

- Import a folder with `SKILL.md`, a standalone plugin, or a Claude Code or Codex marketplace. Plugin entries must point inside the repository. The two manifests can share a single skill directory.
- Review plugins, scripts and reference files before enabling them. Claude Code and Codex use symlinks to the same managed skill files. Disabling a skill removes its links and preserves the plugin files and relative paths.
- Check for updates under **Sources** and review changes before applying them. Daily checks run while Portico is open and never install automatically. For existing clones, Git fetches upstream changes and only fast-forwards the current branch after confirmation. Local changes or divergent history block the update. Restoring a previous skill version leaves the source repository intact.
- Create a custom skill with the PR example and template. Global instructions update only the Portico block in `~/.claude/CLAUDE.md` and `~/.codex/AGENTS.md`. Check discovery in a new client session.

## Data & privacy

Everything lives in `~/.portico/` on your machine:

| Path | Contents |
| --- | --- |
| `app.db` | Provider profiles and API keys, preferences, WebDAV settings, MCP servers and their OAuth tokens |
| `request_log.db` | Per-request usage records, retained for **30 days** |
| `session.db` | Session → provider bindings |
| `platformproxy/<platform>.json` | Previous values of managed CLI config fields (`0600`) |
| `plugins.json`, `plugin-state.json` | Plugin catalog, resources, selections, instructions and local delivery records |
| `plugins/<plugin-id>/skills/<skill-name>/` | Registered skills, scripts and attachments |
| `skills/library.json` | Legacy skill library retained locally after migration |
| `app.log` | Rotating application log (10 MB, 5 backups, 14 days) |
| `sync-backups/` | Encrypted local work settings saved before every restore |

- **API keys are stored in plaintext** in the local SQLite database, and the UI displays them so you can copy and edit them. Protect your user account accordingly.
- **No telemetry.** Skill imports and update checks use local Git to access configured repositories.
- **No request contents.** Only structured metrics are logged — never prompts, completions or raw SSE events. Costs are estimates in USD from the LiteLLM price table or your custom prices, not your provider's invoice.
- **WebDAV sync is optional.** Portico contacts the server only when you request it. Provider keys, MCP environment variables, headers, registered client secrets, scripts and instructions may contain sensitive data. Portico encrypts the snapshot contents before upload. Metadata such as the device name, time, app version and format version remains visible.

Report vulnerabilities privately — see [SECURITY.md](SECURITY.md).

## Moving to another computer with WebDAV

1. Use a version of Portico that supports v3 snapshots on both computers. On the original computer, open **Settings → Config sync (WebDAV)**. Save the HTTPS URL, username, app password, remote path and a separate sync passphrase. Test the connection. Keep the passphrase safe because you need it to decrypt the snapshots.
2. Choose **Preview upload**. Review additions, changes and removals, then upload a new version. Previous versions stay available. If another computer uploaded a newer version, review it before publishing your own. Previews expire after 10 minutes or when settings change.
3. On the new computer, save the same connection settings and passphrase. Choose **Restore latest** or select an earlier snapshot in **View cloud versions**. Review the source and changes. Select the options for plugins, skills, MCP and instructions, or for connecting local CLI clients, as needed. Choose **Back up and restore**. Restore only trusted snapshots because enabled MCP servers can run local commands.
4. Verify connections in client settings. Open a new client session to check skill and tool discovery. The preview flags any connections Portico cannot safely read or change. Portico skips those connections so you can still restore the other settings. Install the CLIs and script dependencies, review machine-specific paths and proxy addresses, and authorize OAuth services on this computer. External repositories, local source directories and unregistered skills stay on the original machine.

**Restore scope** includes provider profiles and keys for all three platforms, defaults, routing rules, app settings, theme, language, custom prices and effective price overrides. The local `model_prices_and_context_window.json` file takes precedence over synced overrides with the same key. Sync leaves this file untouched. Plugin restore replaces managed contents with the selected version. You can skip plugins and instructions when personal skill removal, unregistered folders or external links cause conflicts. Client setup adds missing connections and keeps existing ones. Disable connections separately in client settings to undo them.

**Local data** includes WebDAV credentials, OAuth access and refresh tokens, original CLI configuration backups, logs, usage, historical costs and session bindings. Routing clears bindings to providers removed or archived by a restore. Old v1 and v2 snapshots restore providers and preferences only. Upload a new v3 version after upgrading both computers to transfer the other settings.

**Local backups** work offline. Each backup uses the passphrase entered for that restore. Cloud history and local backups stay available until you remove them. Monitor available storage and retain the versions you need. Each encrypted snapshot has a 128 MiB limit. Your WebDAV server must allow directory listings, reads, uploads and creation of any missing directories.

## Troubleshooting

<details>
<summary><strong>The CLI gets 401 from the relay</strong></summary>

Its config no longer carries the `portico` placeholder — usually because another tool rewrote the file. Toggle the CLI's integration off and on again on the Dashboard. This only fixes the managed fields; your other settings are untouched.
</details>

<details>
<summary><strong>The app exits right after starting</strong></summary>

The relay needs `127.0.0.1:18100`, and the port is fixed. Check whether another Portico instance or a different relay is holding it, then check `~/.portico/app.log`.
</details>

<details>
<summary><strong>I switched providers but the session still uses the old one</strong></summary>

That is session stickiness working as intended. Use *Sessions → Unbind session* to re-route it to the current provider, or start a new session in the CLI.
</details>

<details>
<summary><strong>A provider is skipped or a model is rejected</strong></summary>

Check the provider's supported-model allowlist and the active mapping scheme. An empty allowlist with no mappings accepts every model; a populated one only accepts what it lists.
</details>

<details>
<summary><strong>Costs or token counts look off</strong></summary>

Each request's cost is estimated when it is recorded and never changes afterwards. Prices come from, in increasing priority: the bundled LiteLLM price table, the table fetched with *Settings → Model prices → Update price table* (saved to `~/.portico/model-pricing/`), your own override file `~/.portico/model_prices_and_context_window.json`, and custom prices set in the app.

- **Unpriced** requests matched no price and are left out of totals. Click the badge, or open *Settings → Model prices*, to set a price (`$0` works for subscription plans).
- **Estimated** requests were priced from a closely related model, for example the same model without a date suffix; hover the badge to see which one.
- New prices and price-table updates apply to new requests only. Records already written keep their original cost.

Estimates may still differ from your provider's billing, especially for cached or reasoning tokens. Total tokens = input + output; cache and reasoning tokens may already be included in those numbers.
</details>

**Debug logging:** set `PORTICO_DEBUG_RELAY=1` before launching Portico for verbose per-request relay logs. *Usage logs → Application logs* shows startup, MCP connection and upstream errors.

## Development

### Prerequisites

- **Go 1.26+**
- **Node.js 20.19+ or 22.12+** (required by Vite 7) with **pnpm 9**
- **Wails 3.1.0 CLI**

  ```sh
  go install -tags gtk3 github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0
  ```

- **Linux only:** `libgtk-3-dev` and `libwebkit2gtk-4.1-dev`

  ```sh
  sudo apt-get install -y libgtk-3-dev libwebkit2gtk-4.1-dev
  ```

### Building from source

```sh
git clone https://github.com/blueshark0/Portico.git
cd Portico

wails3 task dev       # desktop app with hot reload
wails3 task build     # build for the current platform
wails3 task package   # production packaging (.app / NSIS / AppImage + deb + rpm)
```

Frontend dependencies and Wails bindings are generated by the build tasks. To regenerate bindings by hand after changing Go structs or methods exposed to the UI:

```sh
wails3 task common:generate:bindings
```

**Browser-only frontend preview** — no Go backend needed; the UI detects the missing Wails runtime and serves demo data through a mock transport:

```sh
cd frontend
pnpm install
pnpm dev              # http://localhost:9245
```

### Checks

These are exactly what CI runs on every push and pull request. On Linux the desktop app uses the Wails GTK3 backend, so Go commands need `-tags gtk3`; without it they look for GTK4:

```sh
go vet -tags gtk3 ./...
go test -tags gtk3 -race -count=1 ./...

cd frontend
pnpm install --frozen-lockfile
pnpm run build        # vue-tsc type-check + production Vite build
```

Go tests must never touch the real `~/.portico`; they use isolated per-test databases. Run `go test -race` whenever you change the relay, the session cache or the MCP gateway.

### Packaging and releasing

Update build metadata before packaging:

```sh
wails3 task common:update:build-assets
wails3 task package
```

Cross-compile Windows from macOS with `mingw-w64` (`brew install mingw-w64`):

```sh
env ARCH=amd64 wails3 task windows:build
env ARCH=amd64 wails3 task windows:package   # requires makensis
```

Pushing a `v*` tag triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which builds x86_64 Linux packages and publishes a release. `scripts/publish_release.sh <tag> [notes-file]` is the equivalent local entry point.

## Project structure

```
main.go                              Wails entry point; delegates to the container
internal/
  app/bootstrap/                     composition root, storage init and migrations
  app/desktop/                       window, tray and dock shell
  interfaces/http/relay/             loopback relay: auth, routing, forwarding, MCP mount
  interfaces/wails/                  facades exposed to the frontend
  routing/                           providers, route profiles, model mapping schemes, probes
  sessions/                          session → provider stickiness (LRU + SQLite)
  observability/                     request logs, token parsing, stats, app log reader
  platformproxy/                     surgical CLI config edits, MCP injection, restore
  skills/                            Skill sources, version review, client sync and instructions
  mcpgateway/                        upstream pool, tool registry, aggregation
  configsync/                        encrypted WebDAV config sync
  shared/                            kernel types, storage, logging, background worker
resources/model-pricing/             bundled pricing table, model matching and cost calculation
frontend/                            Vue 3 + TypeScript + Vite + Tailwind UI
build/                               per-platform packaging configuration
```

The backend is organized into bounded contexts under `internal/`, each split into `domain / application / infrastructure`, with dependencies pointing inward (`interfaces → application → domain`). New services are wired in `internal/app/bootstrap/container.go`. Frontend state lives in feature composables; there is no store framework.

## Contributing

Contributions are welcome.

- **Bugs and ideas:** use the [bug report](https://github.com/blueshark0/Portico/issues/new?template=bug_report.yml) and [feature request](https://github.com/blueshark0/Portico/issues/new?template=feature_request.yml) templates. For anything non-trivial, open an issue first so the approach can be discussed before you invest time.
- **Before opening a PR:** run the [checks](#checks) above. Keep commits focused and use [Conventional Commits](https://www.conventionalcommits.org/) prefixes (`feat:`, `fix:`, `docs:`, `refactor:`, `test:`, `chore:`).
- **User-facing text** must be added to both `frontend/src/locales/en.json` and `zh.json`, keeping the key sets symmetric.
- **Relay changes** must preserve byte-level passthrough of requests and responses; extend the existing passthrough tests rather than weakening them.
- **Security issues** should be reported privately, not as public issues — see [SECURITY.md](SECURITY.md).

## Acknowledgements

- [Wails](https://v3.wails.io) — desktop application framework
- [BerriAI/litellm](https://github.com/BerriAI/litellm) — source of the bundled [model pricing data](resources/model-pricing/model_prices_and_context_window.json)
- [modelcontextprotocol/go-sdk](https://github.com/modelcontextprotocol/go-sdk) — MCP server and client implementation behind the gateway

Portico is an independent open-source project and is not affiliated with, endorsed by, or sponsored by Anthropic, OpenAI or Google. Claude Code, Codex and Gemini are trademarks of their respective owners.

## License

[Apache License 2.0](LICENSE) © Portico contributors
