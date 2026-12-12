# AGENTS.md — workbuddy-cli-proxy

## Purpose

Clean-room Go rewrite of the **workbuddy** [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) (CPA) plugin: wraps Tencent **CodeBuddy** (`copilot.tencent.com`) as an OpenAI-compatible provider for CPA. Original workbuddy design credited to Sliverkiss (`cpa-plugin`).

Module: `github.com/p2109220548-ctrl/workbuddy-cli-proxy` · Plugin ID: **`workbuddy`** · Go **1.26+** · depends on `CLIProxyAPI/v7` (plugin ABI/API only).

## Layout

| Path | Role |
|------|------|
| `main.go` | Entire plugin: C ABI, auth (oauth + api_key), models, execute/stream, rewrites |
| `content_normalize.go` | Upstream content-part allowlist (`file`/`document`/unknown → text) |
| `go.mod` / `go.sum` | Module + CPA SDK pin |
| `Makefile` | Local `build` / `package` (store-compatible zip) |
| `.github/workflows/build.yml` | Multi-arch CGO build + GitHub Release |
| `.github/scripts/package-release.go` | Zip library at root + sha256 line |
| `examples/workbuddy-api-key.json` | Manual API-key credential template |
| `registry.json` | CPA plugin-store registry (schema_version 1, github-release) |
| `registry.json` field `plugins` | WorkBuddy entry for the official store PR |
| `README.md` | Install, credentials, store publishing |

Build artifacts (`*.so` / `*.dylib` / `*.dll` / `*.h` / `dist/` / `workbuddy_*.zip`) and credential files are gitignored — never commit tokens or API keys.

## Build & verify

Requires **CGO** + C toolchain; GOOS/GOARCH must match the CPA host.

```bash
make build                          # dist/workbuddy.<ext>
make package VERSION=0.3.4 GOOS=linux GOARCH=amd64
go vet ./...
```

Release: push a version tag such as `v0.3.4` → Actions publishes store-compatible zips + `checksums.txt`.

Keep CPA pin aligned with host (**v7.2.x**). Smoke: load plugin, `plugin_id=workbuddy`, `GET /v1/models`.

## Architecture (edit map)

Provider id: `workbuddy`. C exports: `cliproxy_plugin_init`, `cliproxyPluginCall`, `cliproxyPluginFree`, `cliproxyPluginShutdown`.

`handleMethod` → pluginabi methods:

- **Register / models**: `wbRegistration` (version from `pluginVersion` ldflag), `wbModels`
- **Auth**:
  - OAuth: `handleStartLogin` / `handlePollLogin` / `handleRefreshAuth` (state + cookie jar)
  - **Panel paste API key**: during login, CPA writes `.oauth-workbuddy-<state>.oauth`; poll reads it via `tryConsumePastedCredential` / `classifyPastedCredential` (URL vs raw key)
  - **API key file**: `parseStored` accepts `auth_type=api_key` (+ `api_key` / `apiKey`); refresh is no-op; `backendHeaders` sets Bearer + `X-API-Key`
- **Execute**: force upstream stream, then `aggregateCompletion` (code **11101**)
- **Execute stream**: async `host.stream.emit` / `close` when `stream_id` present

Upstream: `https://copilot.tencent.com` · chat `/v2/chat/completions`.

### Auth file shapes

OAuth (legacy login result):

```json
{"type":"workbuddy","auth":{"accessToken":"...","refreshToken":"...","expiresAt":0,"domain":"..."},"account":{"uid":"...","enterpriseId":"...","nickname":"..."},"prefix":"","proxy_url":"","priority":0}
```

API key:

```json
{"type":"workbuddy","auth_type":"api_key","api_key":"...","user_id":"anonymous","domain":"copilot.tencent.com","prefix":"wb","proxy_url":"http://127.0.0.1:7890","priority":100}
```

CPA standard root fields (must round-trip via `toAuthData`):

- `prefix` → `AuthData.Prefix` + metadata
- `proxy_url` → `AuthData.ProxyURL` + metadata; `httpClientForAuth` uses it
- `priority` → metadata + `Attributes["priority"]` (omit attribute when 0)
- `disabled` → `AuthData.Disabled` + metadata; `model.for_auth` empty; execute rejects
- `excluded_models` / `excluded-models` → metadata + `Attributes["excluded_models"]`
- `model_aliases` / `model-aliases` → metadata + `Attributes["model_aliases"]` (JSON)

Models are **auth-bound only** (`ExecutorModelScopeOAuth`): `model.static` is empty; listing comes from `model.for_auth` so CPA can unregister models when the credential is disabled.

Refresh merges host `Metadata`/`Attributes` when storage omitted the fields (`applyHostCredentialFields`).

API key management page (`/v0/resource/plugins/workbuddy/api-key`) supports light/dark (`prefers-color-scheme` + manual toggle).
## Gotchas (do not “simplify” away)

1. **Claude Code blocklist** — `sanitizeBlockedTemplates` (`CLI`→`CLI tool`, `Main branch`→`Default branch`).
2. **Content-part allowlist** — CodeBuddy accepts only `text` and `image_url`. `sanitizeRequestForUpstream` (`content_normalize.go`) runs on both execute paths and must stay the only place that rewrites `messages[*].content`: `file`/`input_file`/`document` become text (textual media decoded, PDF/opaque → explicit `[document omitted: …]` placeholder), `thinking` moves to `reasoning_content`, unknown types become `[<type> block omitted]`. Never forward `type: "file"` — it yields `HTTP 400 code 11101` on every replay of that session.
3. **hy3 thinking** — bare / hy3-family model → force `reasoning_effort=high`. The verified model-specific choices in `thinking.go` apply to the other supported models. A valid named suffix overrides an existing body effort.
4. **Model id for upstream** — CPA resolves prefix/alias into `ExecutorRequest.Model` but does **not** rewrite payload `model` when formats already match chat-completions. Always run `rewriteModelForUpstream` before send (strip `prefix/` / `WorkBuddy/`, reverse `model_aliases`), else CodeBuddy returns `11102 model … service info not found`.
5. **Streaming** — true streaming via host emit; emit failure stops pump. For async stream, open upstream **before** returning so 4xx/429 become execute_stream errors (not mid-stream emit).
6. **Upstream errors / cooldown** — return `statusError` with `HTTPStatus` and put `http_status` on the RPC error envelope. CPA `MarkResult` only cools / rotates on 401/402/403/404/429 when status is present; plain `fmt.Errorf("upstream 429:…")` does nothing. CodeBuddy quota exhausted (`14018` / `额度已用尽`) → 429 + ~30m `RetryAfter`.
7. **SSE framing** — `clientNeedsSSEFrame` for non-`/v1/chat/completions` paths.
8. **Login cookies** — one jar per login `state` (`loginCtx`).
9. **Chunk cleanup** — `cleanChunkJSON` drops empty delta fields.
10. **Credentials** — never log/commit `workbuddy.json` or API keys.
11. **Store packaging** — zip must contain **only** `workbuddy.<ext>` at root; asset name `workbuddy_<ver>_<goos>_<goarch>.zip`.
12. **API key vs OAuth** — do not send refresh headers for api_key mode; do not require `accessToken` when `api_key` is set.

## Conventions

- Prefer helpers in `main.go` unless size forces a split.
- Inject version with `-X main.pluginVersion=...` on release builds.
- Keep model ids stable; context lengths in `wbModels`.
- Plugin store `repository` field must be exact `https://github.com/p2109220548-ctrl/workbuddy-cli-proxy` (no trailing slash, no `.git`).
- Root `registry.json` is the private `store-sources` entry point; version field is display fallback only — real version comes from GitHub latest release tag `v*`.

## Docs to read first

- `README.md` — install, credentials, store PR flow
- `registry.json` — registry entry
- Comments on `rewriteModelForUpstream`, `upstreamHTTPError`, `rewriteSystemForUpstream`, `forceMaxThinking`, `handleExecStream`, `clientNeedsSSEFrame`, `parseStored` / `backendHeaders`
