param([ValidateSet('setup','build','test','run','verify')][string]$Action = 'verify')
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    switch ($Action) {
        'setup' { & "$PSScriptRoot/scripts/setup.ps1" }
        'build' { wsl --exec python3 scripts/build.py }
        'test' { wsl --exec bash scripts/test.sh }
        'run' { wsl --exec bash scripts/run.sh }
        'verify' {
            wsl --exec bash scripts/verify.sh
        }
    }
    if ($LASTEXITCODE -ne 0) { throw "OriginOS $Action failed ($LASTEXITCODE)" }
} finally { Pop-Location }
