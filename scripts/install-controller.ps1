param(
    [string]$Repo = $(if ($env:CONVERTARR_REPO) { $env:CONVERTARR_REPO } else { "goudadaa/Convertarr" }),
    [string]$Version = $(if ($env:CONVERTARR_VERSION) { $env:CONVERTARR_VERSION } else { "latest" }),
    [string]$InstallDir = $(if ($env:CONVERTARR_INSTALL_DIR) { $env:CONVERTARR_INSTALL_DIR } else { Join-Path $env:LOCALAPPDATA "ConvertarrController" }),
    [string]$Listen = $(if ($env:CONVERTARR_LISTEN) { $env:CONVERTARR_LISTEN } else { ":8090" }),
    [string]$UiPassword = $(if ($env:CONVERTARR_UI_PASSWORD) { $env:CONVERTARR_UI_PASSWORD } else { "" }),
    [string]$ApiKey = $(if ($env:CONVERTARR_API_KEY) { $env:CONVERTARR_API_KEY } else { "" }),
    [switch]$NoBrowser,
    [switch]$NoAutoStart,
    [switch]$SkipNodeBinaries
)

$ErrorActionPreference = "Stop"
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

$UseNoBrowser = $NoBrowser.IsPresent -or ($env:CONVERTARR_NO_BROWSER -in @("1", "true", "TRUE"))
$UseNoAutoStart = $NoAutoStart.IsPresent -or ($env:CONVERTARR_NO_AUTOSTART -in @("1", "true", "TRUE"))
$UseSkipNodeBinaries = $SkipNodeBinaries.IsPresent -or ($env:CONVERTARR_SKIP_NODE_BINARIES -in @("1", "true", "TRUE"))

if (-not [Environment]::Is64BitOperatingSystem) {
    throw "Unsupported OS architecture. Only 64-bit Windows (amd64) is supported."
}

$DataDir = Join-Path $InstallDir "data"
$BinariesDir = Join-Path $InstallDir "binaries"
$ExePath = Join-Path $InstallDir "controller-windows-amd64.exe"
$ConfigPath = Join-Path $InstallDir "controller.json"
$DbPath = Join-Path $DataDir "convertarr.db"
$StdoutLog = Join-Path $InstallDir "controller.log"
$StderrLog = Join-Path $InstallDir "controller.err.log"

$hasFfmpeg = Get-Command ffmpeg -ErrorAction SilentlyContinue
$hasFfprobe = Get-Command ffprobe -ErrorAction SilentlyContinue
if (-not $hasFfmpeg -or -not $hasFfprobe) {
    Write-Host "FFmpeg/FFprobe not found in PATH. Attempting install via winget..." -ForegroundColor Yellow
    if (Get-Command winget -ErrorAction SilentlyContinue) {
        winget install --id Gyan.FFmpeg -e --silent --accept-package-agreements --accept-source-agreements
        $machinePath = [Environment]::GetEnvironmentVariable("Path", "Machine")
        $userPath = [Environment]::GetEnvironmentVariable("Path", "User")
        $env:Path = "$machinePath;$userPath"
    } else {
        Write-Warning "Please install FFmpeg and ensure ffmpeg.exe and ffprobe.exe are on PATH."
    }
}

$Tag = $Version
if ($Version -eq "latest") {
    Write-Host "==> Resolving latest release for $Repo..." -ForegroundColor Cyan
    $req = [System.Net.HttpWebRequest]::Create("https://github.com/$Repo/releases/latest")
    $req.Method = "HEAD"
    $req.AllowAutoRedirect = $false
    $req.UserAgent = "Convertarr-Installer"

    $location = $null
    try {
        $resp = $req.GetResponse()
        try {
            $location = $resp.Headers["Location"]
        } finally {
            $resp.Close()
        }
    } catch [System.Net.WebException] {
        $errResp = $_.Exception.Response
        if ($null -ne $errResp) {
            try {
                $location = $errResp.Headers["Location"]
            } finally {
                $errResp.Close()
            }
        }
    }

    if ($location -and ($location -match '/releases/tag/([^/?#]+)$')) {
        $Tag = $Matches[1]
    } else {
        throw "No published GitHub Release found for '$Repo'. Push a version tag first (e.g. 'git tag v1.0.0 && git push origin v1.0.0') or set CONVERTARR_VERSION."
    }
}

$BaseUrl = "https://github.com/$Repo/releases/download/$Tag"
Write-Host "==> Installing Convertarr Controller ($Tag) to $InstallDir" -ForegroundColor Cyan

$TempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("convertarr-ctrl-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TempDir | Out-Null

try {
    $checksumsPath = Join-Path $TempDir "checksums.txt"
    Write-Host "==> Downloading checksums.txt..." -ForegroundColor Cyan
    Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/checksums.txt" -OutFile $checksumsPath

    $checksums = @{}
    foreach ($line in (Get-Content -Path $checksumsPath)) {
        if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$') {
            $checksums[$Matches[2]] = $Matches[1].ToLowerInvariant()
        }
    }

    function Get-VerifiedAsset {
        param(
            [string]$AssetName
        )
        if (-not $checksums.ContainsKey($AssetName)) {
            throw "Checksum entry for '$AssetName' not found in checksums.txt."
        }
        $expected = $checksums[$AssetName]
        $outFile = Join-Path $TempDir $AssetName
        Write-Host "==> Downloading $AssetName..." -ForegroundColor Cyan
        Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$AssetName" -OutFile $outFile
        $actual = (Get-FileHash -Path $outFile -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actual -ne $expected) {
            throw "SHA-256 mismatch for $AssetName (expected $expected, got $actual)."
        }
        return $outFile
    }

    $tmpController = Get-VerifiedAsset -AssetName "controller-windows-amd64.exe"
    $tmpNodeWin = $null
    $tmpNodeLinux = $null
    if (-not $UseSkipNodeBinaries) {
        $tmpNodeWin = Get-VerifiedAsset -AssetName "node-windows-amd64.exe"
        $tmpNodeLinux = Get-VerifiedAsset -AssetName "node-linux-amd64"
    }

    $existing = Get-Process -Name "controller-windows-amd64" -ErrorAction SilentlyContinue | Where-Object {
        try { -not $_.Path -or $_.Path -eq $ExePath } catch { $true }
    }
    if ($existing) {
        Write-Host "==> Stopping existing Convertarr Controller process..." -ForegroundColor Yellow
        $existing | Stop-Process -Force -ErrorAction SilentlyContinue
        $existing | Wait-Process -Timeout 5 -ErrorAction SilentlyContinue
    }

    New-Item -ItemType Directory -Force -Path $InstallDir, $DataDir, $BinariesDir | Out-Null

    foreach ($stale in @("$ExePath~", "$ExePath.old")) {
        if (Test-Path -Path $stale) {
            Remove-Item -Path $stale -Force -ErrorAction SilentlyContinue
        }
    }

    Move-Item -Path $tmpController -Destination $ExePath -Force
    if (-not $UseSkipNodeBinaries) {
        Move-Item -Path $tmpNodeWin -Destination (Join-Path $BinariesDir "node-windows-amd64.exe") -Force
        Move-Item -Path $tmpNodeLinux -Destination (Join-Path $BinariesDir "node-linux-amd64") -Force
    }
} finally {
    if (Test-Path -Path $TempDir) {
        Remove-Item -Path $TempDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}

if (-not (Test-Path -Path $ConfigPath)) {
    Write-Host "==> Writing $ConfigPath..." -ForegroundColor Cyan
    $cfgObj = [ordered]@{
        listen            = $Listen
        db                = $DbPath
        node_binaries_dir = $BinariesDir
        no_browser        = $true
    }
    if ($UiPassword) {
        $cfgObj["ui_password"] = $UiPassword
    }
    if ($ApiKey) {
        $cfgObj["api_key"] = $ApiKey
    }
    $json = ($cfgObj | ConvertTo-Json -Depth 4) + "`n"
    [System.IO.File]::WriteAllText($ConfigPath, $json, (New-Object System.Text.UTF8Encoding($false)))
} else {
    Write-Host "==> Preserving existing config at $ConfigPath" -ForegroundColor Gray
}

if (-not $UseNoAutoStart) {
    $RunKey = "HKCU:\Software\Microsoft\Windows\CurrentVersion\Run"
    New-Item -Path $RunKey -Force | Out-Null
    $runCmd = 'powershell.exe -NoProfile -WindowStyle Hidden -Command "Start-Process -FilePath ''' + $ExePath + ''' -ArgumentList ''--no-browser'' -WorkingDirectory ''' + $InstallDir + ''' -WindowStyle Hidden"'
    Set-ItemProperty -Path $RunKey -Name "ConvertarrController" -Value $runCmd
}

Write-Host "==> Starting Convertarr Controller..." -ForegroundColor Green
Start-Process -FilePath $ExePath `
    -ArgumentList "--no-browser" `
    -WorkingDirectory $InstallDir `
    -WindowStyle Hidden `
    -RedirectStandardOutput $StdoutLog `
    -RedirectStandardError $StderrLog

$effectiveListen = $Listen
if (Test-Path -Path $ConfigPath) {
    try {
        $parsedCfg = Get-Content -Path $ConfigPath -Raw | ConvertFrom-Json
        if ($parsedCfg.listen) {
            $effectiveListen = [string]$parsedCfg.listen
        }
    } catch {
    }
}

$port = "8090"
if ($effectiveListen -match ':(\d+)$') {
    $port = $Matches[1]
}
$webUrl = "http://localhost:$port"

for ($i = 0; $i -lt 20; $i++) {
    try {
        $resp = Invoke-WebRequest -UseBasicParsing -Uri "$webUrl/api/health" -TimeoutSec 1 -ErrorAction Stop
        if ($resp.StatusCode -eq 200) {
            break
        }
    } catch {
        Start-Sleep -Milliseconds 250
    }
}

if (-not $UseNoBrowser) {
    Start-Process $webUrl
}

Write-Host ""
Write-Host "Convertarr Controller $Tag installed successfully!" -ForegroundColor Green
Write-Host "  Install dir : $InstallDir"
Write-Host "  Database    : $DbPath"
Write-Host "  Web UI      : $webUrl"
Write-Host "  Logs        : $StdoutLog"
