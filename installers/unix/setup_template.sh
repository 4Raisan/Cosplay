#!/usr/bin/env bash
set -euo pipefail

# Cosplay Self-Healing Installer (__TARGET_OS_LABEL__ — __VERSION__)
# Embeds static Go binaries for all architectures of __TARGET_OS__ with zero runtime deps.

VERSION="__VERSION__"
TARGET_OS="__TARGET_OS__"
BIN_DIR="${COSPLAY_BIN_DIR:-${HOME}/.local/bin}"
NO_START=0
NO_PROFILE=0

usage() {
  cat <<'EOF'
Usage: cosplay-setup [options]
  --bin-dir <dir>   Install binary into <dir> (default: ~/.local/bin)
  --no-start        Do not start the background gateway after install
  --no-launch       Same as --no-start
  --no-profile      Do not modify shell profile PATH files
  --yes             Accepted for non-interactive installs (the installer does not prompt)
  -h, --help        Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bin-dir)
      if [[ $# -lt 2 ]]; then echo "Missing value for --bin-dir" >&2; exit 1; fi
      BIN_DIR="$2"
      shift 2
      ;;
    --no-start|--no-launch)
      NO_START=1
      shift
      ;;
    --yes)
      shift
      ;;
    --no-profile)
      NO_PROFILE=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      usage >&2
      exit 1
      ;;
  esac
done

OS_RAW="$(uname -s)"
ARCH_RAW="$(uname -m)"

case "${OS_RAW}" in
  Linux)  DETECTED_OS="linux" ;;
  Darwin) DETECTED_OS="darwin" ;;
  *)
    echo "[Cosplay] Unsupported OS: ${OS_RAW}" >&2
    exit 1
    ;;
esac

if [[ "${DETECTED_OS}" != "${TARGET_OS}" ]]; then
  echo "[Cosplay] This installer is for ${TARGET_OS}, detected ${DETECTED_OS}." >&2
  exit 1
fi

case "${ARCH_RAW}" in
  x86_64|amd64) DETECTED_ARCH="amd64" ;;
  arm64|aarch64) DETECTED_ARCH="arm64" ;;
  *)
    echo "[Cosplay] Unsupported CPU architecture: ${ARCH_RAW}" >&2
    exit 1
    ;;
esac

SELF_PATH="$0"
if command -v readlink >/dev/null 2>&1; then
  RESOLVED="$(readlink -f "$0" 2>/dev/null || true)"
  if [[ -n "${RESOLVED}" ]]; then SELF_PATH="${RESOLVED}"; fi
fi

MARKER_START="__COSPLAY_PAYLOAD_START_${DETECTED_ARCH}__"
MARKER_END="__COSPLAY_PAYLOAD_END_${DETECTED_ARCH}__"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "[Cosplay] Installing Cosplay v${VERSION} (${DETECTED_OS}/${DETECTED_ARCH})..."

awk -v s="${MARKER_START}" -v e="${MARKER_END}" '
  $0 == s { in_block=1; next }
  $0 == e { in_block=0; exit }
  in_block { print }
' "${SELF_PATH}" > "${TMP_DIR}/payload.b64"

if [[ ! -s "${TMP_DIR}/payload.b64" ]]; then
  echo "[Cosplay] ERROR: Embedded payload for ${DETECTED_ARCH} not found." >&2
  exit 1
fi

if base64 --decode </dev/null >/dev/null 2>&1; then
  base64 --decode "${TMP_DIR}/payload.b64" > "${TMP_DIR}/payload.tar.gz"
else
  base64 -D -i "${TMP_DIR}/payload.b64" -o "${TMP_DIR}/payload.tar.gz"
fi

tar -xzf "${TMP_DIR}/payload.tar.gz" -C "${TMP_DIR}"

BIN_SRC="$(find "${TMP_DIR}" -maxdepth 2 -type f -name 'cosplay' | head -n 1)"
if [[ -z "${BIN_SRC}" || ! -f "${BIN_SRC}" ]]; then
  echo "[Cosplay] ERROR: cosplay binary missing inside extracted payload." >&2
  exit 1
fi

mkdir -p "${BIN_DIR}"
BIN_DEST="${BIN_DIR}/cosplay"

# Stop existing process if running before replacing binary
if command -v pgrep >/dev/null 2>&1; then
  for _pid in $(pgrep -f "${BIN_DEST}" 2>/dev/null || true); do
    [ "${_pid}" = "$$" ] && continue
    _cmd="$(ps -p "${_pid}" -o args= 2>/dev/null || true)"
    case "${_cmd}" in
      *cosplay-uninstall*|*cosplay-setup*) continue ;;
    esac
    kill "${_pid}" 2>/dev/null || true
  done
fi

cp "${BIN_SRC}" "${BIN_DEST}.tmp"
chmod 755 "${BIN_DEST}.tmp"
if [[ "${DETECTED_OS}" == "darwin" ]] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "${BIN_DEST}.tmp" >/dev/null 2>&1 || true
fi
mv -f "${BIN_DEST}.tmp" "${BIN_DEST}"

# Write self-contained uninstaller
UNINSTALL_BIN="${BIN_DIR}/cosplay-uninstall"
cat > "${UNINSTALL_BIN}" <<EOF
#!/usr/bin/env bash
set -euo pipefail
CFG_DIR="\${COSPLAY_HOME:-\$HOME/.cosplay}"
if command -v pgrep >/dev/null 2>&1; then
  for _pid in \$(pgrep -f "${BIN_DEST}" 2>/dev/null || true); do
    [ "\${_pid}" = "\$\$" ] && continue
    _cmd="\$(ps -p "\${_pid}" -o args= 2>/dev/null || true)"
    case "\${_cmd}" in
      *cosplay-uninstall*|*cosplay-setup*) continue ;;
    esac
    kill "\${_pid}" 2>/dev/null || true
  done
fi
rm -f "${BIN_DEST}" "${UNINSTALL_BIN}"
if [[ "\${1:-}" == "--purge" ]]; then
  rm -rf "\${CFG_DIR}"
  echo "[Cosplay] Removed binary and \${CFG_DIR}."
else
  echo "[Cosplay] Removed binary (kept \${CFG_DIR}; pass --purge to delete config)."
fi
EOF
chmod 755 "${UNINSTALL_BIN}"

# Self-heal verification & config initialization
"${BIN_DEST}" --version
"${BIN_DEST}" --init-config

# Idempotent shell PATH configuration
if [[ "${NO_PROFILE}" -eq 0 && ":${PATH}:" != *":${BIN_DIR}:"* ]]; then
  PATH_LINE="export PATH=\"${BIN_DIR}:\$PATH\""
  for rc in "${HOME}/.bashrc" "${HOME}/.zshrc" "${HOME}/.profile"; do
    if [[ -f "${rc}" ]]; then
      if ! grep -Fq "${BIN_DIR}" "${rc}" 2>/dev/null; then
        printf '\n# Added by Cosplay installer\n%s\n' "${PATH_LINE}" >> "${rc}"
      fi
    fi
  done
  echo "[Cosplay] Added ${BIN_DIR} to shell profile PATH (restart shell or export PATH)."
fi

if [[ "${NO_START}" -eq 0 ]]; then
  CFG_DIR="${COSPLAY_HOME:-${HOME}/.cosplay}"
  LOG_FILE="${CFG_DIR}/server.log"
  mkdir -p "${CFG_DIR}"
  if ! "${BIN_DEST}" --health-check >/dev/null 2>&1; then
    nohup "${BIN_DEST}" --no-open >> "${LOG_FILE}" 2>&1 &
    for _ in $(seq 1 25); do
      sleep 0.15
      if "${BIN_DEST}" --health-check >/dev/null 2>&1; then
        break
      fi
    done
  fi
  if "${BIN_DEST}" --health-check >/dev/null 2>&1; then
    echo "[Cosplay] Gateway healthy."
  else
    echo "[Cosplay] WARNING: Gateway did not respond to health check; inspect ${LOG_FILE}." >&2
  fi
fi

echo "[Cosplay] Installed to ${BIN_DEST}"
echo "[Cosplay] Uninstall anytime with: ${UNINSTALL_BIN}"
exit 0
