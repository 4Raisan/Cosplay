param(
    [string]$Version = '5.0.0',
    [switch]$SkipTests
)

$ErrorActionPreference = 'Stop'
$repoRoot = (Resolve-Path (Join-Path (Split-Path -Parent $MyInvocation.MyCommand.Path) '..')).Path
Set-Location $repoRoot

function Resolve-GoExe {
    $cmd = Get-Command go -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $portable = Join-Path $env:LOCALAPPDATA 'CosplayToolchain\go\bin\go.exe'
    if (Test-Path $portable) { return $portable }
    throw 'Go toolchain not found on PATH or in %LocalAppData%\CosplayToolchain\go\bin\go.exe'
}

$goExe = Resolve-GoExe
Write-Host "[1/6] Using Go: $(& $goExe version)" -ForegroundColor Cyan

if (-not $SkipTests) {
    Write-Host '[2/6] Running Go test suite...' -ForegroundColor Cyan
    & $goExe test -v ./...
    if ($LASTEXITCODE -ne 0) { throw 'go test failed!' }

    $nodeCmd = Get-Command node -ErrorAction SilentlyContinue
    if ($nodeCmd) {
        & $nodeCmd.Source --check (Join-Path $repoRoot 'web\assets\app.js')
        if ($LASTEXITCODE -ne 0) { throw 'node --check web/assets/app.js failed!' }
    }
}

$releasesDir = Join-Path $repoRoot 'Releases'
$portableDir = Join-Path $releasesDir 'portable'
$setupDir    = Join-Path $releasesDir 'setup'
$stageRoot   = Join-Path $env:TEMP ('cosplay-rel-stage-' + [Guid]::NewGuid().ToString('N'))

if (Test-Path $releasesDir) { Remove-Item -Recurse -Force $releasesDir }
New-Item -ItemType Directory -Force -Path $portableDir, $setupDir, $stageRoot | Out-Null

$targets = @(
    @{ GOOS = 'windows'; GOARCH = 'amd64'; Bin = 'cosplay.exe'; OutName = "Cosplay-Portable-v$Version-windows-amd64.exe"; Slug = '' },
    @{ GOOS = 'linux';   GOARCH = 'amd64'; Bin = 'cosplay';     OutName = "cosplay-portable-v$Version-linux-amd64";       Slug = 'linux-amd64' },
    @{ GOOS = 'linux';   GOARCH = 'arm64'; Bin = 'cosplay';     OutName = "cosplay-portable-v$Version-linux-arm64";       Slug = 'linux-arm64' },
    @{ GOOS = 'darwin';  GOARCH = 'arm64'; Bin = 'cosplay';     OutName = "cosplay-portable-v$Version-macos-arm64";       Slug = 'macos-arm64' },
    @{ GOOS = 'darwin';  GOARCH = 'amd64'; Bin = 'cosplay';     OutName = "cosplay-portable-v$Version-macos-amd64";       Slug = 'macos-amd64' }
)

$unixTarDir = Join-Path $stageRoot 'unix-tarballs'
New-Item -ItemType Directory -Force -Path $unixTarDir | Out-Null

Write-Host '[3/6] Generating Windows icon resource and cross-compiling standalone static binaries...' -ForegroundColor Cyan
$ldflags = "-s -w -X main.Version=$Version"
$repoIco = Join-Path $repoRoot 'assets\cosplay-logo.ico'
$sysoOut = Join-Path $repoRoot 'cmd\cosplay\resource_windows_amd64.syso'
if (Test-Path $repoIco) {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    & $goExe run (Join-Path $repoRoot 'scripts\gen_syso.go') $repoIco $sysoOut
    if ($LASTEXITCODE -ne 0) { throw "gen_syso failed for $repoIco" }
}

try {
    foreach ($t in $targets) {
        $tStage = Join-Path $stageRoot "$($t.GOOS)-$($t.GOARCH)"
        New-Item -ItemType Directory -Force -Path $tStage | Out-Null

        $binOut = Join-Path $tStage $t.Bin
        $env:CGO_ENABLED = '0'
        $env:GOOS = $t.GOOS
        $env:GOARCH = $t.GOARCH
        & $goExe build -trimpath -ldflags="$ldflags" -o $binOut ./cmd/cosplay
        if ($LASTEXITCODE -ne 0) { throw "Build failed for $($t.GOOS)/$($t.GOARCH)" }

        Copy-Item -Force $binOut (Join-Path $portableDir $t.OutName)

        if ($t.Slug -ne '') {
            Copy-Item -Force (Join-Path $repoRoot 'README.md') (Join-Path $tStage 'README.md')
            Copy-Item -Force (Join-Path $repoRoot 'LICENSE') (Join-Path $tStage 'LICENSE')
            $prefix = "cosplay-v$Version-$($t.Slug)"
            $tgzOut = Join-Path $unixTarDir "$prefix.tar.gz"
            Remove-Item Env:GOOS -ErrorAction SilentlyContinue
            Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
            & $goExe run (Join-Path $repoRoot 'scripts\tarhelper.go') $tgzOut $prefix $binOut (Join-Path $tStage 'README.md') (Join-Path $tStage 'LICENSE')
            if ($LASTEXITCODE -ne 0) { throw "tarhelper failed for $tgzOut" }
        }
        Write-Host "  [portable] $($t.OutName)" -ForegroundColor Green
    }
} finally {
    Remove-Item Env:GOOS -ErrorAction SilentlyContinue
    Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
    Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue
}

Write-Host '[4/6] Building Windows Self-Extracting Setup EXE...' -ForegroundColor Cyan
$winStage = Join-Path $stageRoot 'win-sfx-payload'
New-Item -ItemType Directory -Force -Path $winStage | Out-Null
Copy-Item -Force (Join-Path $stageRoot 'windows-amd64\cosplay.exe') (Join-Path $winStage 'cosplay.exe')
Copy-Item -Force (Join-Path $repoRoot 'installers\windows\install.ps1') (Join-Path $winStage 'install.ps1')
Copy-Item -Force (Join-Path $repoRoot 'installers\windows\uninstall.ps1') (Join-Path $winStage 'uninstall.ps1')
Copy-Item -Force (Join-Path $repoRoot 'installers\windows\uninstall.cmd') (Join-Path $winStage 'uninstall.cmd')
Copy-Item -Force (Join-Path $repoRoot 'README.md') (Join-Path $winStage 'README.md')
Copy-Item -Force (Join-Path $repoRoot 'LICENSE') (Join-Path $winStage 'LICENSE')
$repoIco = Join-Path $repoRoot 'assets\cosplay-logo.ico'
if (Test-Path $repoIco) {
    Copy-Item -Force $repoIco (Join-Path $winStage 'cosplay-logo.ico')
}

$stubDir = Join-Path $repoRoot 'installers\windows\sfxstub'
if (Test-Path $repoIco) {
    & $goExe run (Join-Path $repoRoot 'scripts\gen_syso.go') $repoIco (Join-Path $stubDir 'resource_windows_amd64.syso')
    if ($LASTEXITCODE -ne 0) { throw 'gen_syso failed for the setup stub' }
}
$stubExe = Join-Path $stageRoot 'sfxstub.exe'
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
& $goExe build -trimpath -ldflags '-s -w' -o $stubExe $stubDir
if ($LASTEXITCODE -ne 0) { throw 'Windows setup stub build failed' }
Remove-Item Env:GOOS -ErrorAction SilentlyContinue
Remove-Item Env:GOARCH -ErrorAction SilentlyContinue
Remove-Item Env:CGO_ENABLED -ErrorAction SilentlyContinue

$winExeOut = Join-Path $setupDir "Cosplay-Setup-v$Version-windows-amd64.exe"
& $goExe run (Join-Path $repoRoot 'scripts\pack_winsfx.go') $stubExe $winStage $winExeOut
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $winExeOut)) { throw 'pack_winsfx failed' }
Write-Host "  [setup] Cosplay-Setup-v$Version-windows-amd64.exe" -ForegroundColor Green

Write-Host '[5/6] Building Linux & macOS self-extracting setup scripts...' -ForegroundColor Cyan
$tpl = [IO.File]::ReadAllText((Join-Path $repoRoot 'installers\unix\setup_template.sh'), [Text.UTF8Encoding]::new($false))
$utf8NoBom = [Text.UTF8Encoding]::new($false)

function Build-UnixSetup {
    param([string]$TargetOS, [string]$Label, [string]$OutFile)
    $content = $tpl.Replace('__VERSION__', $Version).Replace('__TARGET_OS__', $TargetOS).Replace('__TARGET_OS_LABEL__', $Label)
    $sb = New-Object System.Text.StringBuilder
    [void]$sb.Append($content)
    foreach ($arch in @('amd64', 'arm64')) {
        $osName = if ($TargetOS -eq 'darwin') { 'macos' } else { $TargetOS }
        $tgz = Join-Path $unixTarDir "cosplay-v$Version-$osName-$arch.tar.gz"
        $b64 = [Convert]::ToBase64String([IO.File]::ReadAllBytes($tgz), [Base64FormattingOptions]::InsertLineBreaks)
        [void]$sb.Append("`n__COSPLAY_PAYLOAD_START_${arch}__`n")
        [void]$sb.Append($b64.Replace("`r`n", "`n"))
        [void]$sb.Append("`n__COSPLAY_PAYLOAD_END_${arch}__`n")
    }
    [IO.File]::WriteAllText($OutFile, $sb.ToString().Replace("`r`n", "`n"), $utf8NoBom)
    Write-Host "  [setup] $(Split-Path -Leaf $OutFile)" -ForegroundColor Green
}

Build-UnixSetup -TargetOS 'linux'  -Label 'Linux' -OutFile (Join-Path $setupDir "cosplay-setup-v$Version-linux.sh")
Build-UnixSetup -TargetOS 'darwin' -Label 'macOS' -OutFile (Join-Path $setupDir "cosplay-setup-v$Version-macos.sh")

Write-Host '[6/6] Generating SHA256SUMS.txt and RELEASE.md...' -ForegroundColor Cyan
$sumLines = New-Object System.Collections.Generic.List[string]
$allFiles = Get-ChildItem -Path $portableDir, $setupDir -File | Sort-Object FullName
foreach ($f in $allFiles) {
    $hash = (Get-FileHash -Path $f.FullName -Algorithm SHA256).Hash.ToLowerInvariant()
    $rel = $f.FullName.Substring($releasesDir.Length + 1).Replace('\', '/')
    $sumLines.Add("$hash  $rel")
}
[IO.File]::WriteAllText((Join-Path $releasesDir 'SHA256SUMS.txt'), ($sumLines -join "`n") + "`n", $utf8NoBom)

$releaseMd = @"
# Cosplay v$Version Releases

Zero-dependency static binaries and self-healing installers for **Windows**, **Linux**, and **macOS**.

## Standalone Portable Binaries (`Releases/portable/`)
Download and run directly (no archive extraction required) — works on fresh PCs with no Python, Node, or external runtime.

| Platform | Binary |
| --- | --- |
| Windows x64 | `Cosplay-Portable-v$Version-windows-amd64.exe` |
| Linux x64 | `cosplay-portable-v$Version-linux-amd64` |
| Linux ARM64 | `cosplay-portable-v$Version-linux-arm64` |
| macOS Apple Silicon (ARM64) | `cosplay-portable-v$Version-macos-arm64` |
| macOS Intel (x64) | `cosplay-portable-v$Version-macos-amd64` |

## Self-Healing Setup Installers (`Releases/setup/`)
Includes embedded binaries, repairs/initializes `~/.cosplay` config, configures `PATH`, and launches the gateway.

| Platform | Installer |
| --- | --- |
| Windows x64 | `Cosplay-Setup-v$Version-windows-amd64.exe` |
| Linux (x64 + ARM64) | `cosplay-setup-v$Version-linux.sh` |
| macOS (ARM64 + x64) | `cosplay-setup-v$Version-macos.sh` |

Verify integrity with `SHA256SUMS.txt`.
"@
[IO.File]::WriteAllText((Join-Path $releasesDir 'RELEASE.md'), $releaseMd.Replace("`r`n", "`n"), $utf8NoBom)

Remove-Item -Recurse -Force $stageRoot -ErrorAction SilentlyContinue
Write-Host ''
Write-Host "Release v$Version ready in $releasesDir" -ForegroundColor Green
