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

$winZip = Join-Path $stageRoot 'win-setup.zip'
Compress-Archive -Path (Join-Path $winStage '*') -DestinationPath $winZip -CompressionLevel Optimal

$ico = Join-Path $stageRoot 'cosplay.ico'
if (Test-Path $repoIco) {
    Copy-Item -Force $repoIco $ico
} else {
    Add-Type -AssemblyName System.Drawing
    $logo = Join-Path $repoRoot 'assets\cosplay-logo.png'
    if (-not (Test-Path $logo)) { throw "Logo not found at $logo" }
    $bmp = [System.Drawing.Bitmap]::new($logo)
    try {
        $sq = New-Object System.Drawing.Bitmap 256, 256
        try {
            $g = [System.Drawing.Graphics]::FromImage($sq)
            $g.InterpolationMode = 'HighQualityBicubic'
            $g.SmoothingMode = 'HighQuality'
            $g.DrawImage($bmp, 0, 0, 256, 256)
            $g.Dispose()
            $hIcon = $sq.GetHicon()
            try {
                $ic = [System.Drawing.Icon]::FromHandle($hIcon)
                $fs = [IO.File]::Create($ico)
                try { $ic.Save($fs) } finally { $fs.Dispose() }
            } finally { try { [System.Runtime.InteropServices.Marshal]::DestroyIcon($hIcon) } catch { } }
        } finally { $sq.Dispose() }
    } finally { $bmp.Dispose() }
}

$csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework64\v4.0.30319\csc.exe'
if (-not (Test-Path $csc)) { $csc = Join-Path $env:WINDIR 'Microsoft.NET\Framework\v4.0.30319\csc.exe' }
if (-not (Test-Path $csc)) { throw 'csc.exe not found - cannot build Windows SFX EXE.' }

$stubExe = Join-Path $stageRoot 'stub.exe'
& $csc -nologo -target:exe -win32icon:"$ico" -out:"$stubExe" `
    -r:System.IO.Compression.dll -r:System.IO.Compression.FileSystem.dll `
    (Join-Path $repoRoot 'installers\windows\stub.cs') | Out-Null
if ($LASTEXITCODE -ne 0 -or -not (Test-Path $stubExe)) { throw 'csc.exe failed.' }

$winExeOut = Join-Path $setupDir "Cosplay-Setup-v$Version-windows-amd64.exe"
$zipBytes = [IO.File]::ReadAllBytes($winZip)
$exeBytes = [IO.File]::ReadAllBytes($stubExe)
$footer   = [byte[]]([Text.Encoding]::ASCII.GetBytes('COSPLAYSFX') + [BitConverter]::GetBytes([long]$zipBytes.Length))
$outBytes = New-Object byte[] ($exeBytes.Length + $zipBytes.Length + $footer.Length)
[Buffer]::BlockCopy($exeBytes, 0, $outBytes, 0, $exeBytes.Length)
[Buffer]::BlockCopy($zipBytes, 0, $outBytes, $exeBytes.Length, $zipBytes.Length)
[Buffer]::BlockCopy($footer, 0, $outBytes, $exeBytes.Length + $zipBytes.Length, $footer.Length)
[IO.File]::WriteAllBytes($winExeOut, $outBytes)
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
