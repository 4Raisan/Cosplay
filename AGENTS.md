# Cosplay Agent Guide

## Working discipline
- Read local rules and `go.mod` before editing. Confirm the Git root (`c:\Users\4Raisan\Desktop\MIII\Personal Projects\Cosplay`) before any git inspection.
- Keep changes scoped; never commit credentials, `.env` files, or live `~/.cosplay` configuration. Never run `git commit` or `git push` unless explicitly requested.
- Report exact commands, exit codes, and verified outputs.

## Architecture boundaries (v5.0.0 Go Gateway)
- `cmd/cosplay/`: CLI entrypoint (`--host`, `--port`, `--no-open`, `--allow-lan`, `--init-config`, `--health-check`, `--version`).
- `internal/config/`: Thread-safe atomic JSON stores under `~/.cosplay` (or `COSPLAY_HOME`): `runtime.json`, `providers.json`, `routing.json`, `thinking.json`, `model_caps.json`.
- `internal/providers/`: Pooled `http.Transport`, protocol-aware URL normalization (`openai_compatible`, `anthropic`, `gemini`, `local`), model discovery, and working-model checks (colon-safe model IDs).
- `internal/proxy/`: Bearer/`x-api-key` auth (fail-closed), per-provider rate limiter, routing + fallback chain, effort arbitration, and handlers for `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/v1/messages/count_tokens`, `/v1/models`.
- `internal/api/` & `internal/server/`: Loopback-only, Host/Origin-checked, CSRF-protected (`X-Cosplay-Admin: 1`) admin REST endpoints + `/health`.
- `web/`: Embedded static Admin UI (`//go:embed all:assets`). Zero external CDN dependencies, zero inline JS handlers.
- `installers/` & `scripts/`: Cross-platform release packaging into `Releases/` (`portable/` + `setup/` + `SHA256SUMS.txt` + `RELEASE.md`).

## Safe checks & build commands
- Unit & integration tests: `go test -v ./...` (use `COSPLAY_HOME` temp dirs; never mutate `~/.cosplay`).
- UI syntax check: `node --check web/assets/app.js`.
- Release build (updates all targets in `Releases/`):
  - Windows: `powershell -ExecutionPolicy Bypass -File .\scripts\build_releases.ps1`
  - Unix: `./scripts/build_releases.sh`
- Encoding rules (enforced by `.gitattributes`):
  - `.bat` / `.cmd`: CRLF, UTF-8 no BOM.
  - `.go` / `.mod` / `.ps1` / `.sh` / `.js` / `.css` / `.html` / `.json` / `.md`: LF, UTF-8 no BOM.

## Completion criteria
- Any source change must pass `go test -v ./...`, `node --check web/assets/app.js`, and regenerate `Releases/` + update `docs/CHANGELOG.md` / `README.md` when user-facing behavior or packaging changes.
- Verify portable and setup artifacts using isolated `COSPLAY_HOME` and isolated test install dirs so the host user environment is never polluted.
