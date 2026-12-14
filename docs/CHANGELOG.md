# Changelog

## Unreleased

### Bug fixes
- A model name that is not a gateway slot and not a known provider model returns 404. It is not sent to the default route or the fallback chain.
- `/v1/responses` forwards image inputs (`input_image` / `image_url`) instead of dropping them, and `previous_response_id` continues a turn this gateway already returned. An unknown id returns 404.
- A non-streaming upstream that sends headers and then stalls is failed over to the next configured provider. The failure is recorded in gateway traffic.
- A streaming request whose upstream returns one JSON chat completion is forwarded as an SSE chunk instead of an empty `[DONE]`.
- OpenAI tool-use turns translated to Anthropic keep the tool result and the following user message in one user turn, which Anthropic accepts.
- Assistant text that arrives as an array of content parts is kept on `/v1/messages` and `/v1/responses`.
- `/v1/responses` keeps streamed tool calls whose indexes are not packed from zero, and argument text that arrives before the function name is still streamed.
- A working-model check retries once with `max_completion_tokens` when the model rejects `max_tokens`.
- Deleting a provider while a working check is still running no longer writes that provider back.
- Saving a provider with a blank name is rejected.
- The models dialog stops polling when it is closed or the refresh fails, and a page that fails to load shows an error.
- IPv6 bind addresses (`--host ::1`) are bracketed so the process can listen and `--health-check` can probe them.
- Configured fallbacks are used when the primary provider is missing or disabled, instead of failing before failover.
- `connection_timeout` bounds upstream dials, and `http_read_timeout` bounds upstream calls, including streaming responses.
- Anthropic thinking budgets are clamped against `max_tokens` when that field arrives as a JSON number.
- `POST /v1/responses` without `input` returns 400 instead of forwarding an empty prompt.
- Editing a provider keeps its custom headers, and the edit form shows the headers that are already saved.
- The Connect page copies the address the browser is actually using, including a `--port` override.
- The model filter no longer clears the "checking" state while a working-check is still running.
- The Unix installer accepts the documented `--yes` and `--no-launch` flags (`--no-launch` is the same as `--no-start`).
- The Unix installer waits for the previous gateway to leave the listen port before it starts the new one.
- `scripts/build_releases.sh` writes the Windows setup EXE (a small stub with the app and installer scripts inside). The release does not add a separate source zip.

## v5.0.0 — 2026-11-29

### Architecture & Performance
- **Pure Go Rewrite (`CGO_ENABLED=0`)**: Replaced Python/FastAPI/uvicorn runtime with a single zero-dependency Go binary with embedded Web UI (`//go:embed`). Eliminates Python/Node installation requirements on fresh machines (~8–10 MB binary, sub-20 ms startup, pooled HTTP/2 upstream transport).
- **Local API Proxy Gateway First**: Removed Claude-Code-only filesystem mutations (`~/.claude/`), broken OAuth stubs, Telegram daemon, and single-vendor NIM voice coupling. External tools connect cleanly via standard OpenAI/Anthropic endpoints.
- **Full `/v1/chat/completions` Support**: Added native streaming & non-streaming OpenAI Chat Completions endpoint with automatic OpenAI ↔ Anthropic translation and `fallback_1..3` failover.
- **Cross-Platform `Releases/`**: Automated builds for Windows x64, Linux x64/ARM64, and macOS ARM64/x64 (both portable archives and self-healing installers) plus `SHA256SUMS.txt`.

### Security & Bug Fixes (Full Codebase Audit)
- **Admin API Security**: Restricted `/api/*` to loopback + valid `Host`/`Origin` + `X-Cosplay-Admin: 1` CSRF header; masked `api_auth_token` on `GET /api/runtime`; gated `POST /api/reset-data` behind `{"confirm": true}` and restricted deletion strictly to Cosplay's 5 config JSON files; fixed fail-open proxy auth when token is empty.
- **Streaming & Protocol Fixes**:
  - Fixed Anthropic SSE content-block index collision between thinking, text, and tool calls using monotonic indices and deferred tool start until `name` arrives.
  - Fixed streaming provider-failure crash (`yield list[str]` in legacy Python).
  - Preserved Anthropic `image` `source` blocks and sibling text/images alongside `tool_result` in user messages.
  - Fixed `/v1/responses` to support both `stream=false` and `stream=true`, proper `function_call_output` `call_id`/`output` handling, top-level `output` `function_call` items, and OpenAI JSON error responses.
  - Eliminated per-SSE-chunk synchronous disk writes (`MarkModelUsed` deduplicated in memory) and implemented truly atomic `WriteJSONAtomic` (`temp + fsync + os.Rename`).
  - Added native upstream routing for `anthropic`, `gemini`, and `local` (Ollama `/v1/chat/completions` + `/api/tags`) providers without colon-splitting model IDs like `llama3.2:latest` or `deepseek/deepseek-r1:free`.
  - Fixed partial `PUT /api/routing` and `PUT /api/runtime` updates wiping omitted fields, and `PUT /api/thinking` returning all 8 fields.
- **Web UI Rebuild**: Replaced glassmorphism/CDN/inline-handler UI with a fast, themeable (dark/light), XSS-safe, zero-dependency gateway dashboard featuring Connect snippets, live Gateway Traffic table, working Diagnostics, and per-model testing.

### Branding, Licensing & Packaging Polish
- **Neon Lotus Mask Emblem Integration**: Replaced legacy placeholder icons across `web/assets/index.html` (topbar `.brand-mark` & `/static/logo.png`), `GET /favicon.ico` (`web/assets/favicon.ico` BMP ICO), native Win32 `.rsrc` PE icon embedding via `scripts/gen_syso.go` (`cmd/cosplay/resource_windows_amd64.syso` so standalone `cosplay.exe` displays its icon in Windows Explorer), Windows Setup SFX icon, and Start Menu / Desktop shortcuts (`assets/cosplay-logo.ico`).
- **Standard MIT License**: Updated [`LICENSE`](../LICENSE) to the standard OSI MIT License (`Copyright (c) 2026 Rashen Anupama (4Raisan)`).
- **Pure-Vector Documentation Art**: Added reduced-motion-aware pure-vector animated SVG banner (`docs/assets/cosplay-banner-motion.svg` + `docs/assets/cosplay-banner.svg`) and icon-rich vector architecture diagram (`docs/assets/architecture.svg`) to [`README.md`](../README.md).
- **Build & Git Parity**: Added `*.svg text eol=lf`, `*.syso binary`, and `Releases/portable/* binary` to `.gitattributes`, updated `scripts/build_releases.ps1` / `scripts/build_releases.sh` so `Releases/portable/` ships unzipped standalone executables directly (no archive extraction needed), and added `RELEASE.md` generation parity to `scripts/build_releases.sh`.
