# Convertarr — Distributed H.265 Media Transcoding Cluster

Convertarr is a cross-platform (Windows & Linux) distributed media transcoding system inspired by FileFlows and Tdarr. A **Central Controller** scans libraries, maps streams, coordinates jobs, and atomically commits results, while lightweight **Worker Nodes** probe local hardware encoders (`hevc_nvenc`, `hevc_qsv`, `libx265`), pull/transcode/verify media, and honor desktop courtesy controls (process watchlists, fullscreen detection, and scheduled encoding windows).

## Architecture

- **`cmd/controller`**: Central HTTP/WebSocket server, SQLite (WAL) store via `modernc.org/sqlite`, LAN UDP discovery responder (`:8091`), Web UI pairing & 1-click installer host, library scanner, job scheduler, atomic file committer, and embedded React SPA.
- **`cmd/node`**: Worker node agent with LAN auto-discovery, Web UI pairing (`node.json`), Windows System Tray UI (with pause/resume, Web UI shortcut, log viewer, and startup toggle), hardware encoder probing (`lavfi` 1-frame check), HTTP Range resumable transfers + optional local path mappings, `-progress pipe:1` telemetry, post-encode guardrails, and OS-level process suspend/resume (`NtSuspendProcess`/`NtResumeProcess` on Windows, `SIGSTOP`/`SIGCONT` on Linux).
- **`web/`**: React + TypeScript + Vite + Tailwind CSS dashboard embedded directly into the Controller binary via `go:embed`.

## Zero-CLI Quick Start

### 1. Start the Central Controller

**Option A — 1-Line Install from GitHub Releases (Recommended):**
Requires at least one published GitHub Release tag (`v*`). Re-running upgrades the Controller and hosted worker binaries while preserving `data/convertarr.db` and `controller.json`.

- **Linux / Proxmox LXC (Debian/Ubuntu + systemd):**
  ```sh
  curl -fsSL https://raw.githubusercontent.com/goudadaa/Convertarr/main/scripts/install-controller.sh | bash
  # Optional overrides:
  curl -fsSL https://raw.githubusercontent.com/goudadaa/Convertarr/main/scripts/install-controller.sh | CONVERTARR_LISTEN=":9090" CONVERTARR_UI_PASSWORD="secret" bash
  ```
- **Windows (PowerShell):**
  ```powershell
  irm https://raw.githubusercontent.com/goudadaa/Convertarr/main/scripts/install-controller.ps1 | iex
  # Optional overrides:
  $env:CONVERTARR_LISTEN=":9090"; irm https://raw.githubusercontent.com/goudadaa/Convertarr/main/scripts/install-controller.ps1 | iex
  ```

<details>
<summary>Uninstall Controller (Linux / Windows)</summary>

- **Linux (systemd):**
  ```sh
  systemctl disable --now convertarr-controller.service && rm -f /etc/systemd/system/convertarr-controller.service && systemctl daemon-reload && rm -rf /opt/convertarr-controller
  ```
- **Windows (PowerShell):**
  ```powershell
  Get-Process -Name "controller-windows-amd64" -ErrorAction SilentlyContinue | Stop-Process -Force; Remove-ItemProperty -Path "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run" -Name "ConvertarrController" -ErrorAction SilentlyContinue; Remove-Item -Recurse -Force "$env:LOCALAPPDATA\ConvertarrController"
  ```

</details>

**Option B — Manual Launch:**
Double-click `dist/controller-windows-amd64.exe` (or run `./dist/controller-linux-amd64` on Linux):
- Automatically creates `data/convertarr.db` and generates a cluster API key.
- Opens **http://localhost:8090** automatically in your browser on Windows.
- Listens on UDP `:8091` so LAN worker nodes find it automatically.
- Optional `controller.json` next to the executable (or `--listen`, `--db`, `--ui-password`, `--no-browser`, `--discovery-port`).

### 2. Add Worker Nodes (No Command Line Required)
**Option A — Auto-Discover & Approve:**
1. Copy `dist/node-windows-amd64.exe` (or `dist/node-linux-amd64`) to any machine on your LAN with `ffmpeg` and `ffprobe` on `PATH`.
2. Double-click `node-windows-amd64.exe` (runs silently in the **Windows System Tray** with no console window) or run `./node-linux-amd64`.
3. It discovers the Controller automatically and shows a **New Worker Node Waiting to Pair** banner in the Web UI — click **Approve Node**. Credentials are saved to `node.json` for future restarts.

**Option B — 1-Click Background Service Installer:**
1. Click **Add Worker Node → 1-Click Background Install** in the Web UI.
2. Run the 1-line PowerShell (`irm ... | iex`) or Linux Bash (`curl ... | bash`) installer to install, pre-pair, and register auto-start (Windows Startup / Linux `systemd`).

**Option C — Docker Compose (Pre-built GHCR Images):**
Download [docker-compose.yml](docker-compose.yml) (no repo clone needed), adjust the `./media:/media` volume mount to your media path, and run:
```sh
docker compose up -d
```
Images are published automatically to GitHub Container Registry by [docker.yml](.github/workflows/docker.yml):
- `ghcr.io/goudadaa/convertarr-controller:latest` (includes bundled Windows & Linux worker binaries for 1-click download from the Web UI)
- `ghcr.io/goudadaa/convertarr-node:latest` (with Intel QSV/VAAPI & NVIDIA runtime support)

See [docker-compose.yml](docker-compose.yml) for `network_mode: host` (LAN auto-discovery), optional `CONVERTARR_UI_PASSWORD`, and GPU passthrough examples.

## Building from Source

On Windows (PowerShell):
```powershell
.\build.ps1
# Or rebuild and restart the local Controller (which auto-pushes updates to connected bare-metal nodes):
.\build.ps1 -Restart
```

## Updating Controller & Nodes

- **Native Controller (Windows / Linux)**: Checks GitHub Releases on startup and every 6 hours (plus a manual **Check** button in the sidebar). When a release tag (`vX.Y.Z`) is published, click **Update Controller Now** in the sidebar to download, SHA-256 verify, swap, and restart automatically.
- **Bare-Metal Worker Nodes (Windows / Linux LXC)**: Whenever the Controller hosts a newer worker binary (from a GitHub Release update or `.\build.ps1 -Restart`), connected nodes automatically stop claiming new jobs, finish any active encode, download + SHA-256 verify the new binary over `/api/bootstrap/binary/...`, swap it in-place, and restart. Toggle **Auto-update nodes when idle** or use manual **Update** / **Update All** buttons under **Nodes**.
- **Docker / Portainer**: Update images via Portainer **Re-pull image and redeploy** or uncomment the **Watchtower** service in [docker-compose.yml](docker-compose.yml).

On Linux/macOS (`make`):
```sh
make build
```

Outputs in `dist/`:
- `controller-linux-amd64` / `controller-windows-amd64.exe`
- `node-linux-amd64` / `node-windows-amd64.exe` (built with `-H=windowsgui` for Windows System Tray)

## Verification & Tests

```sh
go test -v ./...
```
