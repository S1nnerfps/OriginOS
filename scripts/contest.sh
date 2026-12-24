#!/usr/bin/env bash
# Fresh demo image or unattended offline verification.
set -euo pipefail
cd -- "$(dirname -- "$0")/.."
source scripts/env.sh
unset DEEPSEEK_API_KEY ORIGIN_PLAN_NODE ORIGIN_DISK PYTHONOPTIMIZE
export ORIGIN_PRESERVE_DISK=1
case "${1:-}" in
    demo)
        python3 scripts/build.py
        disk=$(mktemp -t origin-contest.XXXXXXXX)
        trap 'rm -f -- "$disk"' EXIT
        cp -- build/rootfs-base.img "$disk"
        bash scripts/manual.sh "$disk" offline 0 "${2:-1}" -
        ;;
    verify)
        exec python3 scripts/contest_report.py
        ;;
    *)
        echo "Usage: bash scripts/contest.sh demo [0|1] | verify" >&2
        exit 2
        ;;
esac
