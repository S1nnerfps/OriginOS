param([ValidateSet('setup','build','test','run','verify','demo','contest')][string]$Action = 'verify')
$ErrorActionPreference = 'Stop'
Push-Location $PSScriptRoot
try {
    switch ($Action) {
        'setup' { & "$PSScriptRoot/scripts/setup.ps1" }
        'build' { wsl --exec python3 scripts/build.py }
        'test' { wsl --exec bash scripts/test.sh }
        'run' { wsl --exec bash scripts/run.sh }
        'demo' {
            $open = if ($env:ORIGIN_MANUAL_NO_OPEN -eq '1') { '0' } else { '1' }
            wsl --exec bash scripts/contest.sh demo $open
        }
        'contest' { wsl --exec bash scripts/contest.sh verify }
        'verify' {
            wsl --exec bash scripts/verify.sh
        }
    }
    if ($LASTEXITCODE -ne 0) { throw "OriginOS $Action failed ($LASTEXITCODE)" }
} finally { Pop-Location }
