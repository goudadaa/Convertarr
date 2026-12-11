#!/usr/bin/env bash
set -euo pipefail

REPO="${CONVERTARR_REPO:-goudadaa/Convertarr}"
VERSION="${CONVERTARR_VERSION:-latest}"
LISTEN="${CONVERTARR_LISTEN:-:8090}"
UI_PASSWORD="${CONVERTARR_UI_PASSWORD:-}"
API_KEY="${CONVERTARR_API_KEY:-}"
SKIP_NODE_BINARIES="${CONVERTARR_SKIP_NODE_BINARIES:-0}"

if [ "$(id -u)" -eq 0 ]; then
  INSTALL_DIR="${CONVERTARR_INSTALL_DIR:-/opt/convertarr-controller}"
  SERVICE_MODE="system"
else
  INSTALL_DIR="${CONVERTARR_INSTALL_DIR:-${HOME}/.local/share/convertarr-controller}"
  SERVICE_MODE="user"
fi

ARCH="$(uname -m)"
case "${ARCH}" in
  x86_64|amd64)
    ;;
  *)
    echo "ERROR: Unsupported architecture '${ARCH}'. Only x86_64 / amd64 is supported." >&2
    exit 1
    ;;
esac

if ! command -v curl >/dev/null 2>&1; then
  echo "ERROR: 'curl' is required but not installed." >&2
  exit 1
fi

if command -v sha256sum >/dev/null 2>&1; then
  SHA256_TOOL="sha256sum"
elif command -v shasum >/dev/null 2>&1; then
  SHA256_TOOL="shasum"
else
  echo "ERROR: 'sha256sum' or 'shasum' is required to verify release downloads." >&2
  exit 1
fi

install_ffmpeg_linux() {
  local SUDO=""
  if [ "$(id -u)" -ne 0 ]; then
    if command -v sudo >/dev/null 2>&1; then
      SUDO="sudo"
    else
      echo "WARNING: ffmpeg/ffprobe not found and no root/sudo available. Please install ffmpeg." >&2
      return 0
    fi
  fi

  if [ -x /usr/lib/jellyfin-ffmpeg/ffmpeg ] && [ -x /usr/lib/jellyfin-ffmpeg/ffprobe ]; then
    ${SUDO} ln -sf /usr/lib/jellyfin-ffmpeg/ffmpeg /usr/local/bin/ffmpeg
    ${SUDO} ln -sf /usr/lib/jellyfin-ffmpeg/ffprobe /usr/local/bin/ffprobe
    return 0
  fi

  if ! command -v apt-get >/dev/null 2>&1 || [ ! -r /etc/os-release ]; then
    echo "WARNING: ffmpeg/ffprobe not found. Please install ffmpeg via your distro package manager." >&2
    return 0
  fi

  local OS_ID OS_CODENAME DPKG_ARCH
  OS_ID=$(. /etc/os-release && echo "${ID:-}")
  OS_CODENAME=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
  DPKG_ARCH=$(dpkg --print-architecture)

  if [ "${OS_ID}" = "debian" ] || [ "${OS_ID}" = "ubuntu" ]; then
    echo "==> ffmpeg/ffprobe not found; installing jellyfin-ffmpeg7..."
    ${SUDO} apt-get update
    ${SUDO} apt-get install -y ca-certificates curl gnupg
    ${SUDO} mkdir -p /etc/apt/keyrings
    if curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key | ${SUDO} gpg --dearmor --yes -o /etc/apt/keyrings/jellyfin.gpg && [ -n "${OS_CODENAME}" ]; then
      printf "Types: deb\nURIs: https://repo.jellyfin.org/%s\nSuites: %s\nComponents: main\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/jellyfin.gpg\n" "${OS_ID}" "${OS_CODENAME}" "${DPKG_ARCH}" | ${SUDO} tee /etc/apt/sources.list.d/jellyfin.sources >/dev/null
      if ${SUDO} apt-get update && ${SUDO} apt-get install -y jellyfin-ffmpeg7; then
        ${SUDO} ln -sf /usr/lib/jellyfin-ffmpeg/ffmpeg /usr/local/bin/ffmpeg
        ${SUDO} ln -sf /usr/lib/jellyfin-ffmpeg/ffprobe /usr/local/bin/ffprobe
        return 0
      fi
    fi
    echo "==> Falling back to distro ffmpeg package..."
    ${SUDO} apt-get install -y ffmpeg
  else
    echo "WARNING: ffmpeg/ffprobe not found. Please install ffmpeg for ${OS_ID}." >&2
  fi
}

if ! command -v ffmpeg >/dev/null 2>&1 || ! command -v ffprobe >/dev/null 2>&1; then
  install_ffmpeg_linux
fi

if [ "${VERSION}" = "latest" ]; then
  echo "==> Resolving latest release for ${REPO}..."
  FINAL_URL="$(curl -fsSL -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest" || true)"
  TAG="${FINAL_URL##*/}"
  if [[ "${FINAL_URL}" != *"/releases/tag/"* ]] || [ -z "${TAG}" ]; then
    echo "ERROR: No published GitHub Release found for '${REPO}'." >&2
    echo "Push a version tag first (e.g. 'git tag v1.0.0 && git push origin v1.0.0') or set CONVERTARR_VERSION." >&2
    exit 1
  fi
else
  TAG="${VERSION}"
fi

BASE_URL="https://github.com/${REPO}/releases/download/${TAG}"
echo "==> Installing Convertarr Controller (${TAG}) to ${INSTALL_DIR}"

TMP_DIR="$(mktemp -d)"
trap 'rm -rf "${TMP_DIR}"' EXIT

echo "==> Downloading checksums.txt..."
curl -fsSL "${BASE_URL}/checksums.txt" -o "${TMP_DIR}/checksums.txt"

compute_sha256() {
  local file="$1"
  if [ "${SHA256_TOOL}" = "sha256sum" ]; then
    sha256sum "${file}" | awk '{print tolower($1)}'
  else
    shasum -a 256 "${file}" | awk '{print tolower($1)}'
  fi
}

download_and_verify() {
  local asset="$1"
  local dest="$2"
  local make_exec="$3"

  local expected
  expected="$(awk -v f="${asset}" '$2 == f || $2 == "*"f {print tolower($1); exit}' "${TMP_DIR}/checksums.txt")"
  if [ -z "${expected}" ]; then
    echo "ERROR: Checksum entry for '${asset}' not found in checksums.txt." >&2
    exit 1
  fi

  echo "==> Downloading ${asset}..."
  local tmp_file="${TMP_DIR}/${asset}"
  curl -fsSL "${BASE_URL}/${asset}" -o "${tmp_file}"

  local actual
  actual="$(compute_sha256 "${tmp_file}")"
  if [ "${actual}" != "${expected}" ]; then
    echo "ERROR: SHA-256 mismatch for ${asset} (expected ${expected}, got ${actual})." >&2
    exit 1
  fi

  if [ "${make_exec}" = "1" ]; then
    chmod +x "${tmp_file}"
  fi
  mv -f "${tmp_file}" "${dest}"
}

mkdir -p "${INSTALL_DIR}" "${INSTALL_DIR}/data" "${INSTALL_DIR}/binaries"

BIN_PATH="${INSTALL_DIR}/controller-linux-amd64"
download_and_verify "controller-linux-amd64" "${BIN_PATH}" "1"

if [ "${SKIP_NODE_BINARIES}" != "1" ] && [ "${SKIP_NODE_BINARIES}" != "true" ]; then
  download_and_verify "node-linux-amd64" "${INSTALL_DIR}/binaries/node-linux-amd64" "1"
  download_and_verify "node-windows-amd64.exe" "${INSTALL_DIR}/binaries/node-windows-amd64.exe" "0"
fi

json_escape() {
  local s="$1"
  s="${s//\\/\\\\}"
  s="${s//\"/\\\"}"
  printf '%s' "${s}"
}

CFG_PATH="${INSTALL_DIR}/controller.json"
DB_PATH="${INSTALL_DIR}/data/convertarr.db"
BINARIES_DIR="${INSTALL_DIR}/binaries"

if [ ! -f "${CFG_PATH}" ]; then
  echo "==> Writing ${CFG_PATH}..."
  {
    printf '{\n'
    printf '  "listen": "%s",\n' "$(json_escape "${LISTEN}")"
    printf '  "db": "%s",\n' "$(json_escape "${DB_PATH}")"
    printf '  "node_binaries_dir": "%s",\n' "$(json_escape "${BINARIES_DIR}")"
    if [ -n "${UI_PASSWORD}" ]; then
      printf '  "ui_password": "%s",\n' "$(json_escape "${UI_PASSWORD}")"
    fi
    if [ -n "${API_KEY}" ]; then
      printf '  "api_key": "%s",\n' "$(json_escape "${API_KEY}")"
    fi
    printf '  "no_browser": true\n'
    printf '}\n'
  } > "${CFG_PATH}"
else
  echo "==> Preserving existing config at ${CFG_PATH}"
fi

if command -v systemctl >/dev/null 2>&1; then
  if [ "${SERVICE_MODE}" = "system" ]; then
    UNIT_PATH="/etc/systemd/system/convertarr-controller.service"
    cat > "${UNIT_PATH}" <<UNIT
[Unit]
Description=Convertarr Central Controller
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
Environment=PATH=/usr/lib/jellyfin-ffmpeg:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=${BIN_PATH} --no-browser
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
    systemctl daemon-reload
    systemctl enable convertarr-controller.service
    systemctl restart convertarr-controller.service
    echo "==> Installed and started systemd service: convertarr-controller.service"
  else
    mkdir -p "${HOME}/.config/systemd/user"
    UNIT_PATH="${HOME}/.config/systemd/user/convertarr-controller.service"
    cat > "${UNIT_PATH}" <<UNIT
[Unit]
Description=Convertarr Central Controller
After=network-online.target

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
Environment=PATH=/usr/lib/jellyfin-ffmpeg:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=${BIN_PATH} --no-browser
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
UNIT
    systemctl --user daemon-reload
    systemctl --user enable convertarr-controller.service
    systemctl --user restart convertarr-controller.service
    echo "==> Installed and started user systemd service: convertarr-controller.service"
  fi
else
  echo "==> systemctl not found; starting controller in background..."
  pkill -f "${BIN_PATH}" >/dev/null 2>&1 || true
  nohup "${BIN_PATH}" --no-browser >"${INSTALL_DIR}/controller.log" 2>&1 &
fi

EFFECTIVE_LISTEN="${LISTEN}"
if [ -f "${CFG_PATH}" ]; then
  CFG_LISTEN="$(sed -n 's/.*"listen"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "${CFG_PATH}" | head -n1 || true)"
  if [ -n "${CFG_LISTEN}" ]; then
    EFFECTIVE_LISTEN="${CFG_LISTEN}"
  fi
fi
PORT="${EFFECTIVE_LISTEN##*:}"
case "${PORT}" in
  ''|*[!0-9]*) PORT="8090" ;;
esac

LAN_IP=""
if command -v hostname >/dev/null 2>&1; then
  LAN_IP="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
fi
if [ -z "${LAN_IP}" ]; then
  LAN_IP="localhost"
fi

echo ""
echo "Convertarr Controller ${TAG} installed successfully!"
echo "  Install dir : ${INSTALL_DIR}"
echo "  Database    : ${DB_PATH}"
echo "  Web UI      : http://${LAN_IP}:${PORT}"
if command -v systemctl >/dev/null 2>&1; then
  if [ "${SERVICE_MODE}" = "system" ]; then
    echo "  Status      : systemctl status convertarr-controller"
    echo "  Logs        : journalctl -u convertarr-controller -f"
  else
    echo "  Status      : systemctl --user status convertarr-controller"
    echo "  Logs        : journalctl --user -u convertarr-controller -f"
  fi
fi
