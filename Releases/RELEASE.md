# Cosplay v5.0.0 Releases

Zero-dependency static binaries and self-healing installers for **Windows**, **Linux**, and **macOS**.

## Standalone Portable Binaries (`Releases/portable/`)
Download and run directly (no archive extraction required) — works on fresh PCs with no Python, Node, or external runtime.

| Platform | Binary |
| --- | --- |
| Windows x64 | `Cosplay-Portable-v5.0.0-windows-amd64.exe` |
| Linux x64 | `cosplay-portable-v5.0.0-linux-amd64` |
| Linux ARM64 | `cosplay-portable-v5.0.0-linux-arm64` |
| macOS Apple Silicon (ARM64) | `cosplay-portable-v5.0.0-macos-arm64` |
| macOS Intel (x64) | `cosplay-portable-v5.0.0-macos-amd64` |

## Self-Healing Setup Installers (`Releases/setup/`)
Includes embedded binaries, repairs/initializes `~/.cosplay` config, configures `PATH`, and launches the gateway.

| Platform | Installer |
| --- | --- |
| Windows x64 | `Cosplay-Setup-v5.0.0-windows-amd64.exe` |
| Linux (x64 + ARM64) | `cosplay-setup-v5.0.0-linux.sh` |
| macOS (ARM64 + x64) | `cosplay-setup-v5.0.0-macos.sh` |

Verify integrity with `SHA256SUMS.txt`.
