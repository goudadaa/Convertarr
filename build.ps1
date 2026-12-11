param(
    [switch]$SkipWeb
)

$ErrorActionPreference = "Stop"

# Ensure user-space Go is available in PATH if installed there
$userGoBin = Join-Path $env:LOCALAPPDATA "Programs\go\bin"
if (Test-Path $userGoBin) {
    $env:Path = "$userGoBin;" + $env:Path
}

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
}

New-Item -ItemType Directory -Force -Path dist | Out-Null
$env:CGO_ENABLED = "0"

Write-Host "==> Building Linux amd64 binaries..." -ForegroundColor Cyan
$env:GOOS = "linux"
$env:GOARCH = "amd64"
go build -trimpath -ldflags="-s -w" -o dist/controller-linux-amd64 ./cmd/controller
if ($LASTEXITCODE -ne 0) { throw "controller-linux-amd64 build failed" }
go build -trimpath -ldflags="-s -w" -o dist/node-linux-amd64 ./cmd/node
if ($LASTEXITCODE -ne 0) { throw "node-linux-amd64 build failed" }

Write-Host "==> Building Windows amd64 binaries..." -ForegroundColor Cyan
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go build -trimpath -ldflags="-s -w" -o dist/controller-windows-amd64.exe ./cmd/controller
if ($LASTEXITCODE -ne 0) { throw "controller-windows-amd64.exe build failed" }
go build -trimpath -ldflags="-s -w -H=windowsgui" -o dist/node-windows-amd64.exe ./cmd/node
if ($LASTEXITCODE -ne 0) { throw "node-windows-amd64.exe build failed" }

Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue

Write-Host "==> Build complete:" -ForegroundColor Green
Get-ChildItem dist | Select-Object Name, Length
