param(
    [string]$InstallDir = '',
    [switch]$Silent,
    [switch]$NoLaunch,
    [switch]$NoShortcuts
)

$ErrorActionPreference = 'Stop'

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    if ($env:COSPLAY_INSTALL_DIR) {
        $InstallDir = $env:COSPLAY_INSTALL_DIR
    } else {
        $InstallDir = Split-Path -Parent $MyInvocation.MyCommand.Path
    }
}

$exePath = Join-Path $InstallDir 'cosplay.exe'
if (-not (Test-Path $exePath)) {
    throw "cosplay.exe not found in $InstallDir"
}

function Add-UserPathEntry {
    param([string]$Dir)
    $key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
    if ($null -eq $key) { return $false }
    try {
        $current = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $parts = @($current -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        $normTarget = $Dir.TrimEnd('\')
        $already = $false
        foreach ($p in $parts) {
            if ([string]::Equals($p.TrimEnd('\'), $normTarget, [StringComparison]::OrdinalIgnoreCase)) {
                $already = $true
                break
            }
        }
        if (-not $already) {
            $newParts = @($Dir) + $parts
            $key.SetValue('Path', ($newParts -join ';'), [Microsoft.Win32.RegistryValueKind]::ExpandString)
            try {
                $sig = '[DllImport("user32.dll", SetLastError=true, CharSet=CharSet.Auto)] public static extern IntPtr SendMessageTimeout(IntPtr hWnd, uint Msg, UIntPtr wParam, string lParam, uint fuFlags, uint uTimeout, out UIntPtr lpdwResult);'
                $w32 = Add-Type -MemberDefinition $sig -Name 'CosplayWin32Env' -Namespace 'CosplayInstaller' -PassThru -ErrorAction SilentlyContinue
                if ($w32) {
                    $res = [UIntPtr]::Zero
                    $w32::SendMessageTimeout([IntPtr]0xffff, 0x001A, [UIntPtr]::Zero, 'Environment', 2, 3000, [ref]$res) | Out-Null
                }
            } catch { }
            return $true
        }
        return $false
    } finally {
        $key.Close()
    }
}

function Create-Shortcut {
    param([string]$LinkPath, [string]$TargetPath, [string]$WorkingDir)
    try {
        $ws = New-Object -ComObject WScript.Shell
        $sc = $ws.CreateShortcut($LinkPath)
        $sc.TargetPath = $TargetPath
        $sc.WorkingDirectory = $WorkingDir
        $icoPath = Join-Path $WorkingDir 'cosplay-logo.ico'
        if (Test-Path $icoPath) {
            $sc.IconLocation = $icoPath
        } else {
            $sc.IconLocation = "$TargetPath,0"
        }
        $sc.Description = 'Cosplay — Local AI Proxy Gateway'
        $sc.Save()
    } catch { }
}

if (-not $Silent) {
    Write-Host ''
    Write-Host '  Cosplay — Local AI Proxy Gateway Setup' -ForegroundColor Cyan
    Write-Host '  --------------------------------------'
}

# 1. Self-heal & verify binary
$verOut = & $exePath --version 2>&1
if ($LASTEXITCODE -ne 0) {
    throw "cosplay.exe self-check failed: $verOut"
}
if (-not $Silent) { Write-Host "  [OK] Verified $verOut" -ForegroundColor Green }

# 2. Initialize / self-heal ~/.cosplay config
$initOut = & $exePath --init-config 2>&1
if ($LASTEXITCODE -ne 0) {
    throw "Config initialization failed: $initOut"
}
if (-not $Silent) { Write-Host "  [OK] $initOut" -ForegroundColor Green }

# 3. Ensure User PATH (skip when using non-default test InstallDir with -Silent)
if (-not ($Silent -and $env:COSPLAY_INSTALL_DIR)) {
    $added = Add-UserPathEntry -Dir $InstallDir
    if (-not $Silent) {
        if ($added) { Write-Host "  [OK] Added $InstallDir to User PATH" -ForegroundColor Green }
        else { Write-Host "  [OK] PATH already configured" -ForegroundColor Green }
    }
}

# 4. Shortcuts
if (-not $NoShortcuts) {
    $startMenu = Join-Path ([Environment]::GetFolderPath('Programs')) 'Cosplay'
    New-Item -ItemType Directory -Force -Path $startMenu | Out-Null
    Create-Shortcut (Join-Path $startMenu 'Cosplay Gateway.lnk') $exePath $InstallDir
    Create-Shortcut (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Cosplay.lnk') $exePath $InstallDir
    if (-not $Silent) { Write-Host '  [OK] Created Start Menu & Desktop shortcuts' -ForegroundColor Green }
}

# 5. Start gateway & verify /health unless -NoLaunch
if (-not $NoLaunch) {
    $cfgDir = if ($env:COSPLAY_HOME) { $env:COSPLAY_HOME } else { Join-Path $HOME '.cosplay' }
    $port = 8082
    $rtFile = Join-Path $cfgDir 'runtime.json'
    if (Test-Path $rtFile) {
        try {
            $rt = Get-Content $rtFile -Raw | ConvertFrom-Json
            if ($rt.server_port) { $port = [int]$rt.server_port }
        } catch { }
    }

    $alreadyHealthy = $false
    & $exePath --health-check --port $port *> $null
    if ($LASTEXITCODE -eq 0) { $alreadyHealthy = $true }

    if (-not $alreadyHealthy) {
        Start-Process -FilePath $exePath -ArgumentList '--no-open', '--port', "$port" -WorkingDirectory $InstallDir -WindowStyle Hidden | Out-Null
        for ($i = 0; $i -lt 30; $i++) {
            Start-Sleep -Milliseconds 150
            & $exePath --health-check --port $port *> $null
            if ($LASTEXITCODE -eq 0) {
                $alreadyHealthy = $true
                break
            }
        }
    }

    if ($alreadyHealthy) {
        if (-not $Silent) {
            Write-Host "  [OK] Gateway healthy at http://127.0.0.1:$port" -ForegroundColor Green
            Start-Process "http://127.0.0.1:$port" | Out-Null
        }
    } else {
        Write-Warning "Gateway did not respond on port $port yet."
    }
}

if (-not $Silent) {
    Write-Host ''
    Write-Host '  Setup complete. Run `cosplay` from any terminal.' -ForegroundColor Cyan
    Write-Host ''
}
