#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."
source scripts/env.sh
if [[ -n "${GO:-}" ]]; then
    go_command="$GO"
elif command -v go >/dev/null 2>&1; then
    go_command="go"
elif [[ -x "$HOME/originos-tools/go/bin/go" ]]; then
    go_command="$HOME/originos-tools/go/bin/go"
else
    echo "Go was not found. Install Go or set GO to its executable path." >&2
    exit 1
fi

"$go_command" test -count=1 -cover ./internal/...
