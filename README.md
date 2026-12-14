<div align="center">

<picture>
  <source media="(prefers-reduced-motion: reduce)" srcset="docs/assets/cosplay-banner.svg" />
  <img src="docs/assets/cosplay-banner-motion.svg" alt="Cosplay — Local AI API Proxy Gateway" width="640" />
</picture>

<br />


Fast, zero-dependency, self-contained **local AI API Proxy Gateway & Admin UI** for Windows, Linux, and macOS.  
Point any OpenAI- or Anthropic-compatible SDK, IDE, or coding agent at `http://127.0.0.1:8082` and route seamlessly across cloud and local models with automatic failover.

[Downloads](#downloads--platform-support) · [Quick Start](#quick-start) · [Connect Clients](#connecting-clients) · [Architecture](#architecture) · [CLI & Config](#cli-flags--environment-variables) · [MIT License](#license)

</div>

---

## Downloads & Platform Support

Prebuilt single-binary portable executables and self-healing setup installers are checked into [`Releases/`](Releases/RELEASE.md), verified with [`SHA256SUMS.txt`](Releases/SHA256SUMS.txt), and published under [GitHub Releases](https://github.com/4Raisan/Cosplay/releases/latest).

| Platform | Standalone Portable (`Releases/portable/`) | Setup Installer (`Releases/setup/`) | Status |
| --- | --- | --- | --- |
| Windows x64 | `Cosplay-Portable-v5.0.0-windows-amd64.exe` | `Cosplay-Setup-v5.0.0-windows-amd64.exe` | Tested E2E locally |
| Linux x64 | `cosplay-portable-v5.0.0-linux-amd64` | `cosplay-setup-v5.0.0-linux.sh` | Tested E2E locally |
| Linux ARM64 | `cosplay-portable-v5.0.0-linux-arm64` | `cosplay-setup-v5.0.0-linux.sh` | Cross-compiled; script syntax verified |
| macOS Apple Silicon (ARM64) | `cosplay-portable-v5.0.0-macos-arm64` | `cosplay-setup-v5.0.0-macos.sh` | Cross-compiled; Mach-O & script syntax verified |
| macOS Intel (x64) | `cosplay-portable-v5.0.0-macos-amd64` | `cosplay-setup-v5.0.0-macos.sh` | Cross-compiled; Mach-O & script syntax verified |

> **macOS Gatekeeper Note:** macOS binaries are unsigned. If macOS blocks execution on first launch, run `xattr -d com.apple.quarantine ./cosplay-portable-v5.0.0-macos-*` (or Right-Click -> **Open**).

---

## Quick Start

### Windows
- **Setup Installer:** Run [`Cosplay-Setup-v5.0.0-windows-amd64.exe`](Releases/setup/Cosplay-Setup-v5.0.0-windows-amd64.exe). It installs to `%LocalAppData%\Cosplay`, adds `cosplay` to User `PATH`, creates Start Menu & Desktop shortcuts, initializes/repairs `~/.cosplay`, starts the gateway, and opens the Web UI.
  - Silent flags: `--silent`, `--no-launch`, `--no-shortcuts` (respects `COSPLAY_INSTALL_DIR` and `COSPLAY_HOME`).
  - Uninstall cleanly via `uninstall.cmd` in the install directory.
- **Portable:** Download and run [`Cosplay-Portable-v5.0.0-windows-amd64.exe`](Releases/portable/Cosplay-Portable-v5.0.0-windows-amd64.exe) directly (no extraction required).

### Linux & macOS
- **Setup Installer:**
  ```bash
  # Linux (x64 & arm64 auto-detected)
  bash Releases/setup/cosplay-setup-v5.0.0-linux.sh

  # macOS (Apple Silicon & Intel auto-detected)
  bash Releases/setup/cosplay-setup-v5.0.0-macos.sh
  ```
  Supports `--yes`, `--no-launch`, and `--bin-dir <dir>`; uninstall cleanly anytime with `cosplay-uninstall`.
- **Portable:** Download the matching binary from [`Releases/portable/`](Releases/portable/), mark it executable, and run directly (no extraction required):
  ```bash
  chmod +x cosplay-portable-v5.0.0-linux-amd64
  ./cosplay-portable-v5.0.0-linux-amd64
  ```

---

## Connecting Clients

Open the **Connect** tab in the Admin UI (`http://127.0.0.1:8082`) to copy your ready-to-use base URL and gateway auth token.

| Protocol | Base URL | Auth Header |
| --- | --- | --- |
| **OpenAI-compatible** (`/v1/chat/completions`, `/v1/responses`, `/v1/models`) | `http://127.0.0.1:8082/v1` | `Authorization: Bearer <token>` |
| **Anthropic-compatible** (`/v1/messages`, `/v1/messages/count_tokens`) | `http://127.0.0.1:8082` | `x-api-key: <token>` |

```bash
# OpenAI SDK / Codex / Aider / Cline / Cursor
export OPENAI_BASE_URL="http://127.0.0.1:8082/v1"
export OPENAI_API_KEY="<your-gateway-token>"

# Anthropic SDK / Claude Code
export ANTHROPIC_BASE_URL="http://127.0.0.1:8082"
export ANTHROPIC_API_KEY="<your-gateway-token>"

# Health check
curl http://127.0.0.1:8082/health
```

**Model Routing Options:**
- **Virtual Slots:** `cosplay-default`, `cosplay-coding`, `cosplay-fast`, `cosplay-reasoning`, `cosplay-research` — each backs onto primary + `fallback_1..3` chains and per-slot thinking effort arbitration (`auto | off | light | balanced | deep | xhigh | max`).
- **Direct Model IDs:** Target any configured provider/model directly (`provider_id:model`, `provider_name:model`, or colon-containing tags like `llama3.2:latest` and `deepseek/deepseek-r1:free`).
- **Unknown names:** A name that is not a slot and not a known provider model returns 404. It is not sent to the default route.

---

## Architecture

![Cosplay Gateway Architecture](docs/assets/architecture.svg)

### What Lives Where

| Path | Role |
| --- | --- |
| `cmd/cosplay/` | CLI entrypoint (`--host`, `--port`, `--no-open`, `--allow-lan`, `--init-config`, `--health-check`, `--version`) & OS browser launchers |
| `internal/config/` | Thread-safe atomic JSON stores under `~/.cosplay` (`COSPLAY_HOME`): `runtime.json`, `providers.json`, `routing.json`, `thinking.json`, `model_caps.json` |
| `internal/providers/` | Pooled `http.Transport`, protocol URL normalization (`openai_compatible`, `anthropic`, `gemini`, `local`), model discovery & validation |
| `internal/proxy/` | Fail-closed auth, per-provider rate limiter, router, effort arbitration, bidirectional OpenAI <-> Anthropic translator, failover handlers |
| `internal/api/` & `internal/server/` | Loopback-only, Host/Origin-checked, CSRF-protected (`X-Cosplay-Admin: 1`) Admin API & `/health` |
| `web/` | Zero-CDN, zero-inline-JS embedded Admin UI (`//go:embed all:assets`) |
| `installers/` & `scripts/` | Windows setup EXE (Go stub + PowerShell install/uninstall), Unix self-extracting installer template, release automation |
| `Releases/` | Prebuilt standalone portable binaries, setup executables/scripts, `SHA256SUMS.txt`, and `RELEASE.md` |

---

## Key Capabilities & Security

- **Single Static Binary (~8-10 MB):** Pure Go (`CGO_ENABLED=0`) with the Web UI and favicon embedded via `//go:embed`. Sub-20 ms startup, ~10 MB RAM baseline, zero Python or Node runtime required.
- **Multi-Protocol Endpoints:** Native streaming & non-streaming support for `/v1/chat/completions`, `/v1/responses`, `/v1/messages`, `/v1/messages/count_tokens`, `/v1/models`, and `/health`. `/v1/responses` keeps image inputs and continues a conversation when `previous_response_id` refers to a response this process already returned.
- **Hardened Local Control Plane:** `/api/*` endpoints restrict access to loopback addresses (unless `--allow-lan` is explicitly set), validate `Host`/`Origin` against DNS rebinding, and require `X-Cosplay-Admin: 1` (or Bearer token) on mutations.
- **Safe Atomic Persistence:** Writes config changes via `temp + fsync + os.Rename`, automatically quarantines corrupt JSON files with `.bak` recovery, masks auth tokens on `GET /api/runtime`, and never touches external agent configs (such as `~/.claude/`).

---

## CLI Flags & Environment Variables

```text
cosplay [flags]
  --host string     Bind host (default 127.0.0.1)
  --port int        Bind port (default from ~/.cosplay/runtime.json or 8082)
  --no-open         Do not open the Admin Web UI in the default browser
  --allow-lan       Allow non-loopback Admin API access (off by default)
  --init-config     Initialize/repair config files under ~/.cosplay and exit
  --health-check    Probe http://127.0.0.1:<port>/health and exit 0/1
  --version         Print version and exit
```

| Environment Variable | Purpose |
| --- | --- |
| `COSPLAY_HOME` | Override `~/.cosplay` configuration directory (ideal for portable/isolated instances) |
| `COSPLAY_INSTALL_DIR` | Override default Windows setup install directory (`%LocalAppData%\Cosplay`) |

---

## Building from Source & Releasing

Requires Go 1.22+ (zero external module dependencies).

```powershell
# Run Go unit & integration tests + UI syntax check
go test -v ./...
node --check web/assets/app.js

# Build all Windows/Linux/macOS portable binaries, setup installers, SHA256SUMS.txt, and RELEASE.md
powershell -ExecutionPolicy Bypass -File .\scripts\build_releases.ps1
```

On Linux/macOS:
```bash
./scripts/build_releases.sh
```

---

## License

MIT License — Copyright (c) 2026 Rashen Anupama (4Raisan). See [`LICENSE`](LICENSE).
