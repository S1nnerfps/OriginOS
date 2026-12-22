param(
    [switch]$Prepare,
    [switch]$OfflineProxy,
    [switch]$LocalOnly,
    [switch]$Vnc,
    [string]$DiskPath
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    $template = Get-Item -LiteralPath 'build/rootfs-base.img'
    Get-Item -LiteralPath 'build/kernel.elf' | Out-Null
    $hash = (Get-FileHash -LiteralPath $template.FullName -Algorithm SHA256).Hash
    $disk = if ($DiskPath) {
        $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($DiskPath)
    } else {
        Join-Path $template.DirectoryName ("originfs-manual-" + $hash.Substring(0, 12).ToLowerInvariant() + ".img")
    }
    if ($disk -in @($template.FullName, (Join-Path $template.DirectoryName 'originfs.img'))) {
        throw 'Use a separate image for manual testing.'
    }
    if ((Test-Path -LiteralPath $disk) -and
        ((Get-Item -LiteralPath $disk).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Use a regular image file for manual testing.'
    }
    if (-not (Test-Path -LiteralPath $disk)) {
        $temp = $disk + "." + [Guid]::NewGuid().ToString("N") + ".tmp"
        try {
            [IO.File]::Copy($template.FullName, $temp, $false)
            if ((Get-FileHash -LiteralPath $temp -Algorithm SHA256).Hash -ne $hash) {
                throw 'The system template changed while preparing the manual disk.'
            }
            [IO.File]::Move($temp, $disk)
        } finally {
            if (Test-Path -LiteralPath $temp) { Remove-Item -LiteralPath $temp }
        }
    }
    Write-Host "OriginOS manual test disk: $disk"
    if ($Prepare) { return }

    $wslDisk = wsl --exec wslpath -a -u $disk
    if ($LASTEXITCODE -ne 0 -or -not $wslDisk) { throw 'Cannot resolve the test disk in WSL.' }
    if ($OfflineProxy -and $LocalOnly) { throw 'Select one relay mode.' }
    $relay = if ($LocalOnly) { 'local' } elseif ($OfflineProxy) { 'offline' } else { 'online' }
    $display = if ($Vnc) { '1' } else { '0' }
    $openBrowser = if ($env:ORIGIN_MANUAL_NO_OPEN -eq '1') { '0' } else { '1' }
    $resolved = '-'
    if ($relay -eq 'online') {
        $record = Resolve-DnsName api.deepseek.com -Type A -DnsOnly -QuickTimeout -ErrorAction SilentlyContinue |
            Where-Object { $_.Type -eq 'A' -and $_.IPAddress } | Select-Object -First 1
        if ($record) { $resolved = $record.IPAddress }
    }
    if ($Vnc) { Write-Host 'RAMFB display available to a VNC viewer at 127.0.0.1:5907. Use this terminal for keys.' }
    wsl --exec bash scripts/manual.sh ($wslDisk.Trim()) $relay $display $openBrowser $resolved
    if ($LASTEXITCODE -ne 0) { throw "OriginOS manual session exited with status $LASTEXITCODE." }
} finally {
    Pop-Location
}
