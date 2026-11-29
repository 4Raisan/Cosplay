param(
    [string]$InstallDir = '',
    [switch]$Silent,
    [switch]$Purge
)

$ErrorActionPreference = 'Continue'

if ([string]::IsNullOrWhiteSpace($InstallDir)) {
    if ($env:COSPLAY_INSTALL_DIR) {
        $InstallDir = $env:COSPLAY_INSTALL_DIR
    } else {
        $InstallDir = Split-Path -Parent $MyInvocation.MyCommand.Path
    }
}

$cfgDir = if ($env:COSPLAY_HOME) { $env:COSPLAY_HOME } else { Join-Path $HOME '.cosplay' }

# 1. Stop running Cosplay processes
Get-Process -Name 'cosplay' -ErrorAction SilentlyContinue | ForEach-Object {
    try { Stop-Process -Id $_.Id -Force -ErrorAction SilentlyContinue } catch { }
}
try {
    Get-CimInstance Win32_Process -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -like '*cosplay_server.py*' -or $_.CommandLine -like '*cosplay.py*' } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
} catch { }

# 2. Remove from User PATH cleanly
$key = [Microsoft.Win32.Registry]::CurrentUser.OpenSubKey('Environment', $true)
if ($null -ne $key) {
    try {
        $raw = [string]$key.GetValue('Path', '', [Microsoft.Win32.RegistryValueOptions]::DoNotExpandEnvironmentNames)
        $normTarget = $InstallDir.TrimEnd('\')
        $kept = @($raw -split ';' | Where-Object {
            -not [string]::IsNullOrWhiteSpace($_) -and
            -not [string]::Equals($_.TrimEnd('\'), $normTarget, [StringComparison]::OrdinalIgnoreCase)
        })
        $newVal = $kept -join ';'
        if ($newVal -ne $raw) {
            $key.SetValue('Path', $newVal, [Microsoft.Win32.RegistryValueKind]::ExpandString)
        }
    } finally {
        $key.Close()
    }
}

# 3. Remove shortcuts (skip user global shortcuts during isolated silent tests unless default install)
if (-not ($Silent -and $env:COSPLAY_INSTALL_DIR)) {
    Remove-Item -LiteralPath (Join-Path ([Environment]::GetFolderPath('Desktop')) 'Cosplay.lnk') -Force -ErrorAction SilentlyContinue
    Remove-Item -LiteralPath (Join-Path ([Environment]::GetFolderPath('Programs')) 'Cosplay') -Recurse -Force -ErrorAction SilentlyContinue
}

# 4. Optionally purge config
$doPurge = $Purge.IsPresent
if (-not $Silent -and -not $doPurge -and (Test-Path $cfgDir)) {
    $ans = Read-Host "Remove config and provider keys in $cfgDir ? [y/N]"
    $doPurge = ($ans -match '^[yY]')
}
if ($doPurge -and (Test-Path $cfgDir)) {
    Remove-Item -LiteralPath $cfgDir -Recurse -Force -ErrorAction SilentlyContinue
    if (-not $Silent) { Write-Host "  [OK] Removed $cfgDir" }
}

# 5. Schedule self-delete of install directory
if (Test-Path $InstallDir) {
    $cleanup = Join-Path $env:TEMP ("cosplay-rm-" + [Guid]::NewGuid().ToString('N') + '.cmd')
    $bat = "@echo off`r`nping -n 2 127.0.0.1 >nul`r`nrmdir /s /q `"$InstallDir`" >nul 2>nul`r`ndel `"%~f0`" >nul 2>nul`r`n"
    [IO.File]::WriteAllText($cleanup, $bat, (New-Object System.Text.UTF8Encoding($false)))
    Start-Process -FilePath 'cmd.exe' -ArgumentList '/c', "`"$cleanup`"" -WindowStyle Hidden | Out-Null
}

if (-not $Silent) {
    Write-Host '  [OK] Cosplay uninstalled.' -ForegroundColor Green
}
