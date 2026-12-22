$ErrorActionPreference = 'Stop'
$projectRoot = Split-Path $PSScriptRoot -Parent
$cacheDir = Join-Path $projectRoot '.tools'
New-Item -ItemType Directory -Force -Path $cacheDir | Out-Null
$downloads = @(
    @{ File='go.tar.gz'; Url='https://dl.google.com/go/go1.25.4.linux-amd64.tar.gz'; Sha='9fa5ffeda4170de60f67f3aa0f824e426421ba724c21e133c1e35d6159ca1bec' },
    @{ File='tinygo.tar.gz'; Url='https://github.com/tinygo-org/tinygo/releases/download/v0.40.1/tinygo0.40.1.linux-amd64.tar.gz'; Sha='064fc0c07f4d71f7369b168c337caa88ef32a6b00b16449cea44790ccadfc2b4' },
    @{ File='qemu.deb'; Url='https://archive.ubuntu.com/ubuntu/pool/main/q/qemu/qemu-system-riscv_10.2.1+ds-1ubuntu3_amd64.deb'; Sha='219c261747c15fe30a8f85c459df2ff823d4f911a0c402e9b31f279a41c42ac5' }
)
foreach ($download in $downloads) {
    $destination = Join-Path $cacheDir $download.File
    $valid = (Test-Path -LiteralPath $destination) -and ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -eq $download.Sha)
    if (-not $valid) {
        Write-Host "Downloading $($download.File)..."
        & curl.exe -fL --retry 3 --retry-all-errors --connect-timeout 20 --max-time 300 -o $destination $download.Url
        if ($LASTEXITCODE -ne 0) { throw "Download failed: $($download.Url)" }
        if ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -ne $download.Sha) { throw "SHA256 mismatch: $destination" }
    }
}
Push-Location $projectRoot
try {
    wsl --exec bash scripts/install.sh
    if ($LASTEXITCODE -ne 0) { throw 'WSL tool installation failed' }
} finally { Pop-Location }
