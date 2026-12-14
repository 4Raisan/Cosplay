#!/usr/bin/env bash
set -euo pipefail

VERSION="${1:-5.0.0}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT_DIR}"

if ! command -v go >/dev/null 2>&1; then
  echo "Go toolchain is required." >&2
  exit 1
fi

echo "[1/5] Running Go tests..."
go test -v ./...

REL_DIR="${ROOT_DIR}/Releases"
PORTABLE_DIR="${REL_DIR}/portable"
SETUP_DIR="${REL_DIR}/setup"
STAGE_DIR="$(mktemp -d)"
UNIX_TAR_DIR="${STAGE_DIR}/unix-tarballs"
trap 'rm -rf "${STAGE_DIR}"' EXIT

rm -rf "${REL_DIR}"
mkdir -p "${PORTABLE_DIR}" "${SETUP_DIR}" "${UNIX_TAR_DIR}"

LDFLAGS="-s -w -X main.Version=${VERSION}"

build_target() {
  local goos="$1" goarch="$2" bin="$3" out_name="$4" slug="$5"
  local tdir="${STAGE_DIR}/${goos}-${goarch}"
  mkdir -p "${tdir}"
  CGO_ENABLED=0 GOOS="${goos}" GOARCH="${goarch}" go build -trimpath -ldflags="${LDFLAGS}" -o "${tdir}/${bin}" ./cmd/cosplay
  cp "${tdir}/${bin}" "${PORTABLE_DIR}/${out_name}"
  chmod 755 "${PORTABLE_DIR}/${out_name}"
  if [[ -n "${slug}" ]]; then
    local prefix="cosplay-v${VERSION}-${slug}"
    go run "${ROOT_DIR}/scripts/tarhelper.go" "${UNIX_TAR_DIR}/${prefix}.tar.gz" "${prefix}" "${tdir}/${bin}" "${ROOT_DIR}/README.md" "${ROOT_DIR}/LICENSE"
  fi
  echo "  [portable] ${out_name}"
}

echo "[2/5] Generating Windows icon resource and building standalone portable binaries..."
if [[ -f "${ROOT_DIR}/assets/cosplay-logo.ico" ]]; then
  go run "${ROOT_DIR}/scripts/gen_syso.go" "${ROOT_DIR}/assets/cosplay-logo.ico" "${ROOT_DIR}/cmd/cosplay/resource_windows_amd64.syso"
fi
build_target windows amd64 cosplay.exe "Cosplay-Portable-v${VERSION}-windows-amd64.exe" ""
build_target linux   amd64 cosplay     "cosplay-portable-v${VERSION}-linux-amd64"       "linux-amd64"
build_target linux   arm64 cosplay     "cosplay-portable-v${VERSION}-linux-arm64"       "linux-arm64"
build_target darwin  arm64 cosplay     "cosplay-portable-v${VERSION}-macos-arm64"       "macos-arm64"
build_target darwin  amd64 cosplay     "cosplay-portable-v${VERSION}-macos-amd64"       "macos-amd64"

echo "[3/5] Building the Windows setup EXE..."
WIN_STAGE="${STAGE_DIR}/win-sfx-payload"
mkdir -p "${WIN_STAGE}"
cp "${STAGE_DIR}/windows-amd64/cosplay.exe" "${WIN_STAGE}/cosplay.exe"
cp "${ROOT_DIR}/installers/windows/install.ps1" "${WIN_STAGE}/install.ps1"
cp "${ROOT_DIR}/installers/windows/uninstall.ps1" "${WIN_STAGE}/uninstall.ps1"
cp "${ROOT_DIR}/installers/windows/uninstall.cmd" "${WIN_STAGE}/uninstall.cmd"
cp "${ROOT_DIR}/README.md" "${WIN_STAGE}/README.md"
cp "${ROOT_DIR}/LICENSE" "${WIN_STAGE}/LICENSE"
if [[ -f "${ROOT_DIR}/assets/cosplay-logo.ico" ]]; then
  cp "${ROOT_DIR}/assets/cosplay-logo.ico" "${WIN_STAGE}/cosplay-logo.ico"
  go run "${ROOT_DIR}/scripts/gen_syso.go" "${ROOT_DIR}/assets/cosplay-logo.ico" "${ROOT_DIR}/installers/windows/sfxstub/resource_windows_amd64.syso"
fi
STUB_EXE="${STAGE_DIR}/sfxstub.exe"
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o "${STUB_EXE}" "${ROOT_DIR}/installers/windows/sfxstub"
go run "${ROOT_DIR}/scripts/pack_winsfx.go" "${STUB_EXE}" "${WIN_STAGE}" "${SETUP_DIR}/Cosplay-Setup-v${VERSION}-windows-amd64.exe"
echo "  [setup] Cosplay-Setup-v${VERSION}-windows-amd64.exe"

echo "[4/5] Building Unix setup scripts..."
build_unix_setup() {
  local os_id="$1" os_label="$2" os_slug="$3"
  local out="${SETUP_DIR}/cosplay-setup-v${VERSION}-${os_slug}.sh"
  sed -e "s/__VERSION__/${VERSION}/g" \
      -e "s/__TARGET_OS__/${os_id}/g" \
      -e "s/__TARGET_OS_LABEL__/${os_label}/g" \
      "${ROOT_DIR}/installers/unix/setup_template.sh" > "${out}"
  for arch in amd64 arm64; do
    printf '\n__COSPLAY_PAYLOAD_START_%s__\n' "${arch}" >> "${out}"
    base64 "${UNIX_TAR_DIR}/cosplay-v${VERSION}-${os_slug}-${arch}.tar.gz" >> "${out}"
    printf '\n__COSPLAY_PAYLOAD_END_%s__\n' "${arch}" >> "${out}"
  done
  chmod 755 "${out}"
  echo "  [setup] $(basename "${out}")"
}

build_unix_setup linux Linux linux
build_unix_setup darwin macOS macos

echo "[5/5] Generating SHA256SUMS.txt and RELEASE.md..."
(cd "${REL_DIR}" && sha256sum portable/* setup/* > SHA256SUMS.txt 2>/dev/null || shasum -a 256 portable/* setup/* > SHA256SUMS.txt)

cat > "${REL_DIR}/RELEASE.md" <<EOF
# Cosplay v${VERSION} Releases

Zero-dependency static binaries and self-healing installers for **Windows**, **Linux**, and **macOS**.

## Standalone Portable Binaries (\`Releases/portable/\`)
Download and run directly (no archive extraction required) — works on fresh PCs with no Python, Node, or external runtime.

| Platform | Binary |
| --- | --- |
| Windows x64 | \`Cosplay-Portable-v${VERSION}-windows-amd64.exe\` |
| Linux x64 | \`cosplay-portable-v${VERSION}-linux-amd64\` |
| Linux ARM64 | \`cosplay-portable-v${VERSION}-linux-arm64\` |
| macOS Apple Silicon (ARM64) | \`cosplay-portable-v${VERSION}-macos-arm64\` |
| macOS Intel (x64) | \`cosplay-portable-v${VERSION}-macos-amd64\` |

## Self-Healing Setup Installers (\`Releases/setup/\`)
Includes embedded binaries, repairs/initializes \`~/.cosplay\` config, configures \`PATH\`, and launches the gateway.

| Platform | Installer |
| --- | --- |
| Windows x64 | \`Cosplay-Setup-v${VERSION}-windows-amd64.exe\` |
| Linux (x64 + ARM64) | \`cosplay-setup-v${VERSION}-linux.sh\` |
| macOS (ARM64 + x64) | \`cosplay-setup-v${VERSION}-macos.sh\` |

Verify integrity with \`SHA256SUMS.txt\`.
EOF
echo "Done: ${REL_DIR}"
