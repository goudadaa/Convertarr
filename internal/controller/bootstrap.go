package controller

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"convertarr/internal/discovery"
)

// FindNodeBinary locates a pre-built worker binary for Windows or Linux.
func FindNodeBinary(binariesDir, target string) (string, string, bool) {
	var filename string
	switch strings.ToLower(target) {
	case "windows", "windows-amd64":
		filename = "node-windows-amd64.exe"
	case "linux", "linux-amd64":
		filename = "node-linux-amd64"
	default:
		return "", "", false
	}

	var candidates []string
	if binariesDir != "" {
		candidates = append(candidates, filepath.Join(binariesDir, filename))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "binaries", filename),
			filepath.Join(exeDir, filename),
		)
	}
	candidates = append(candidates,
		filepath.Join("binaries", filename),
		filepath.Join("dist", filename),
	)

	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() && info.Size() > 0 {
			return p, filename, true
		}
	}
	return "", filename, false
}

func splitHostOnly(hostport string) string {
	hostport = strings.TrimSpace(hostport)
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return strings.Trim(host, "[]")
	}
	return strings.Trim(hostport, "[]")
}

func extractPort(hostport string) string {
	if _, port, err := net.SplitHostPort(strings.TrimSpace(hostport)); err == nil {
		return port
	}
	return ""
}

func isLoopbackHost(hostport string) bool {
	host := strings.ToLower(strings.TrimSuffix(splitHostOnly(hostport), "."))
	if host == "" || host == "localhost" || host == "0.0.0.0" || host == "::" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback() || ip.IsUnspecified()
	}
	return false
}

func isLoopbackURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return true
	}
	return isLoopbackHost(u.Host)
}

func (s *Server) effectiveBaseURL(r *http.Request) string {
	scheme := "http"
	var reqHost string
	if r != nil {
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		if xfHost := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfHost != "" {
			if idx := strings.IndexByte(xfHost, ','); idx >= 0 {
				xfHost = xfHost[:idx]
			}
			reqHost = strings.TrimSpace(xfHost)
		} else {
			reqHost = strings.TrimSpace(r.Host)
		}
	}

	if reqHost != "" && !isLoopbackHost(reqHost) {
		return scheme + "://" + reqHost
	}
	if s.lanURL != "" && !isLoopbackURL(s.lanURL) {
		return strings.TrimRight(s.lanURL, "/")
	}

	if ip := discovery.DetectLANIP(); ip != "" && !isLoopbackHost(ip) {
		port := ""
		if s.lanURL != "" {
			if u, err := url.Parse(s.lanURL); err == nil {
				port = u.Port()
			}
		}
		if port == "" {
			port = extractPort(reqHost)
		}
		if port == "" {
			port = "8090"
		}
		if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
			return fmt.Sprintf("%s://%s", scheme, ip)
		}
		return fmt.Sprintf("%s://%s:%s", scheme, ip, port)
	}

	if s.lanURL != "" {
		return strings.TrimRight(s.lanURL, "/")
	}
	if reqHost != "" {
		return scheme + "://" + reqHost
	}
	return "http://localhost:8090"
}

func (s *Server) handleBootstrapNodeJSON(w http.ResponseWriter, r *http.Request) {
	cfg := map[string]string{
		"controller_url": s.effectiveBaseURL(r),
		"api_key":        s.apiKey,
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="node.json"`)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(cfg)
}

func (s *Server) handleBootstrapBinary(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("target")
	path, filename, ok := FindNodeBinary(s.binariesDir, target)
	if !ok {
		writeJSONError(w, http.StatusNotFound, fmt.Sprintf("%s binary not hosted on this controller", filename))
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	http.ServeFile(w, r, path)
}

func (s *Server) handleBootstrapWindowsPS1(w http.ResponseWriter, r *http.Request) {
	baseURL := s.effectiveBaseURL(r)
	script := fmt.Sprintf(`$ErrorActionPreference = "Stop"
$ControllerUrl = %q
$ApiKey = %q
$InstallDir = Join-Path $env:LOCALAPPDATA "ConvertarrNode"
$ScratchDir = Join-Path $InstallDir "scratch"
$ExePath = Join-Path $InstallDir "node-windows-amd64.exe"
$ConfigPath = Join-Path $InstallDir "node.json"

Write-Host "==> Installing Convertarr Worker Node to $InstallDir" -ForegroundColor Cyan
New-Item -ItemType Directory -Force -Path $InstallDir, $ScratchDir | Out-Null

# Check ffmpeg / ffprobe
$hasFfmpeg = Get-Command ffmpeg -ErrorAction SilentlyContinue
$hasFfprobe = Get-Command ffprobe -ErrorAction SilentlyContinue
if (-not $hasFfmpeg -or -not $hasFfprobe) {
    Write-Host "FFmpeg not found in PATH. Attempting install via winget..." -ForegroundColor Yellow
    if (Get-Command winget -ErrorAction SilentlyContinue) {
        winget install --id Gyan.FFmpeg -e --silent --accept-package-agreements --accept-source-agreements
        $machinePath = [Environment]::GetEnvironmentVariable("Path", "Machine")
        $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
        $env:Path = "$machinePath;$userPath"
    } else {
        Write-Warning "Please install FFmpeg and ensure ffmpeg/ffprobe are on PATH."
    }
}

# Stop existing worker instance if running
Get-Process -Name "node-windows-amd64" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue

Write-Host "==> Downloading node-windows-amd64.exe from Controller..." -ForegroundColor Cyan
$BinUrl = "$ControllerUrl/api/bootstrap/binary/windows?api_key=$ApiKey"
Invoke-WebRequest -UseBasicParsing -Uri $BinUrl -OutFile $ExePath

Write-Host "==> Writing node.json..." -ForegroundColor Cyan
@{
    controller_url = $ControllerUrl
    api_key        = $ApiKey
    scratch_dir    = $ScratchDir
} | ConvertTo-Json | Set-Content -Path $ConfigPath -Encoding UTF8

# Register startup entry in HKCU (no admin required)
$RunKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
New-Item -Path $RunKey -Force | Out-Null
Set-ItemProperty -Path $RunKey -Name "ConvertarrNode" -Value ('"' + $ExePath + '"')

Write-Host "==> Starting Convertarr Worker Node in System Tray..." -ForegroundColor Green
Start-Process -FilePath $ExePath -WorkingDirectory $InstallDir
Write-Host "Done! Look for the Convertarr icon in your Windows System Tray." -ForegroundColor Green
`, baseURL, s.apiKey)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="install-convertarr-node.ps1"`)
	_, _ = w.Write([]byte(script))
}

func (s *Server) handleBootstrapLinuxSH(w http.ResponseWriter, r *http.Request) {
	baseURL := s.effectiveBaseURL(r)
	script := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

CONTROLLER_URL=%q
API_KEY=%q

if [ "$(id -u)" -eq 0 ]; then
  INSTALL_DIR="/opt/convertarr-node"
  SERVICE_MODE="system"
else
  INSTALL_DIR="${HOME}/.local/share/convertarr-node"
  SERVICE_MODE="user"
fi

SCRATCH_DIR="${INSTALL_DIR}/scratch"
BIN_PATH="${INSTALL_DIR}/node-linux-amd64"
CFG_PATH="${INSTALL_DIR}/node.json"

echo "==> Installing Convertarr Worker Node to ${INSTALL_DIR}"
mkdir -p "${INSTALL_DIR}" "${SCRATCH_DIR}"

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

  local OS_ID OS_CODENAME ARCH
  OS_ID=$(. /etc/os-release && echo "${ID:-}")
  OS_CODENAME=$(. /etc/os-release && echo "${VERSION_CODENAME:-}")
  ARCH=$(dpkg --print-architecture)

  if [ "${OS_ID}" = "debian" ] || [ "${OS_ID}" = "ubuntu" ]; then
    echo "==> ffmpeg not found; installing jellyfin-ffmpeg7 (with Intel QSV/VAAPI support)..."
    ${SUDO} apt-get update
    ${SUDO} apt-get install -y ca-certificates curl gnupg vainfo
    ${SUDO} mkdir -p /etc/apt/keyrings
    if curl -fsSL https://repo.jellyfin.org/jellyfin_team.gpg.key | ${SUDO} gpg --dearmor --yes -o /etc/apt/keyrings/jellyfin.gpg && [ -n "${OS_CODENAME}" ]; then
      printf "Types: deb\nURIs: https://repo.jellyfin.org/%%s\nSuites: %%s\nComponents: main\nArchitectures: %%s\nSigned-By: /etc/apt/keyrings/jellyfin.gpg\n" "${OS_ID}" "${OS_CODENAME}" "${ARCH}" | ${SUDO} tee /etc/apt/sources.list.d/jellyfin.sources >/dev/null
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

echo "==> Downloading node-linux-amd64 from Controller..."
curl -fsSL "${CONTROLLER_URL}/api/bootstrap/binary/linux?api_key=${API_KEY}" -o "${BIN_PATH}.tmp"
chmod +x "${BIN_PATH}.tmp"
mv "${BIN_PATH}.tmp" "${BIN_PATH}"

cat > "${CFG_PATH}" <<EOF
{
  "controller_url": "${CONTROLLER_URL}",
  "api_key": "${API_KEY}",
  "scratch_dir": "${SCRATCH_DIR}"
}
EOF

if command -v systemctl >/dev/null 2>&1; then
  if [ "${SERVICE_MODE}" = "system" ]; then
    UNIT_PATH="/etc/systemd/system/convertarr-node.service"
    cat > "${UNIT_PATH}" <<UNIT
[Unit]
Description=Convertarr Worker Node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
Environment=LIBVA_DRIVER_NAME=iHD
Environment=PATH=/usr/lib/jellyfin-ffmpeg:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=${BIN_PATH}
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
    systemctl daemon-reload
    systemctl enable convertarr-node.service
    systemctl restart convertarr-node.service
    echo "==> Installed and started systemd service: convertarr-node.service"
  else
    mkdir -p "${HOME}/.config/systemd/user"
    UNIT_PATH="${HOME}/.config/systemd/user/convertarr-node.service"
    cat > "${UNIT_PATH}" <<UNIT
[Unit]
Description=Convertarr Worker Node
After=network-online.target

[Service]
Type=simple
WorkingDirectory=${INSTALL_DIR}
Environment=LIBVA_DRIVER_NAME=iHD
Environment=PATH=/usr/lib/jellyfin-ffmpeg:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
ExecStart=${BIN_PATH}
Restart=always
RestartSec=5

[Install]
WantedBy=default.target
UNIT
    systemctl --user daemon-reload
    systemctl --user enable convertarr-node.service
    systemctl --user restart convertarr-node.service
    echo "==> Installed and started user systemd service: convertarr-node.service"
  fi
else
  echo "==> systemctl not found; starting node in background..."
  nohup "${BIN_PATH}" >/dev/null 2>&1 &
fi
`, baseURL, s.apiKey)

	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="install-convertarr-node.sh"`)
	_, _ = w.Write([]byte(script))
}
