#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
origin_tools="$HOME/originos-tools"
mkdir -p "$origin_tools/qemu"
tar -xzf .tools/go.tar.gz -C "$origin_tools"
tar -xzf .tools/tinygo.tar.gz -C "$origin_tools"
dpkg-deb -x .tools/qemu.deb "$origin_tools/qemu"
source scripts/env.sh
go version
tinygo version
"$QEMU" --version | head -1
printf 'Tools installed in %s\n' "$origin_tools"
