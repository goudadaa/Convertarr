param(
    [switch]$SkipWeb,
    [switch]$Restart,
    [switch]$NoBrowser
)

$ErrorActionPreference = "Stop"

# Ensure user-space Go is available in PATH if installed there
$userGoBin = Join-Path $env:LOCALAPPDATA "Programs\go\bin"
if (Test-Path $userGoBin) {
    $env:Path = "$userGoBin;" + $env:Path
}

$commit = ""
try { $commit = (git rev-parse --short HEAD 2>$null | Out-String).Trim() } catch {}
$ver = ""
try { $ver = (git describe --tags --exact-match 2>$null | Out-String).Trim() } catch {}
if (-not $ver) {
    $ver = if ($commit) { "dev-$commit" } else { "dev" }
}
$ldflagsBase = "-s -w -X convertarr/internal/version.Version=$ver -X convertarr/internal/version.Commit=$commit"

if (-not $SkipWeb) {
    Write-Host "==> Building embedded Web UI..." -ForegroundColor Cyan
    Push-Location web
    try {
        if (-not (Test-Path node_modules)) {
            npm install
        }
        npm run build
        if ($LASTEXITCODE -ne 0) { throw "Web UI build failed" }
    } finally {
        Pop-Location
    }
    if (-not (Test-Path "web\dist\.gitkeep")) {
        New-Item -ItemType File -Path "web\dist\.gitkeep" | Out-Null
    }
}

if ($Restart) {
    Write-Host "==> Stopping running local Controller before rebuild..." -ForegroundColor Yellow
    Get-Process -Name "controller-windows-amd64*" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 400
    Remove-Item -Force -Path "dist\*.exe~" -ErrorAction SilentlyContinue
}

New-Item -ItemType Directory -Force -Path dist | Out-Null
$env:CGO_ENABLED = "0"

Write-Host "==> Building Linux amd64 binaries ($ver)..." -ForegroundColor Cyan
$env:GOOS = "linux"
$env:GOARCH = "amd64"
go build -trimpath -ldflags="$ldflagsBase" -o dist/controller-linux-amd64 ./cmd/controller
if ($LASTEXITCODE -ne 0) { throw "controller-linux-amd64 build failed" }
go build -trimpath -ldflags="$ldflagsBase" -o dist/node-linux-amd64 ./cmd/node
if ($LASTEXITCODE -ne 0) { throw "node-linux-amd64 build failed" }

Write-Host "==> Building Windows amd64 binaries ($ver)..." -ForegroundColor Cyan
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go build -trimpath -ldflags="$ldflagsBase" -o dist/controller-windows-amd64.exe ./cmd/controller
if ($LASTEXITCODE -ne 0) { throw "controller-windows-amd64.exe build failed" }
go build -trimpath -ldflags="$ldflagsBase -H=windowsgui" -o dist/node-windows-amd64.exe ./cmd/node
if ($LASTEXITCODE -ne 0) { throw "node-windows-amd64.exe build failed" }

Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue

Write-Host "==> Build complete:" -ForegroundColor Green
Get-ChildItem dist | Select-Object Name, Length

if ($Restart) {
    $distDir = (Resolve-Path "dist").Path
    $ctrlExe = Join-Path $distDir "controller-windows-amd64.exe"
    $ctrlArgs = @()
    if ($NoBrowser) { $ctrlArgs += "--no-browser" }
    Write-Host "==> Starting updated Controller ($ctrlExe)..." -ForegroundColor Green
    if ($ctrlArgs.Count -gt 0) {
        Start-Process -FilePath $ctrlExe -WorkingDirectory $distDir -ArgumentList $ctrlArgs
    } else {
        Start-Process -FilePath $ctrlExe -WorkingDirectory $distDir
    }
}
