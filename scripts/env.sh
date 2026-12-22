#!/usr/bin/env bash
# Source this file; all dependencies remain in the user's local tools directory.
ORIGIN_TOOLS="${ORIGIN_TOOLS:-$HOME/originos-tools}"
export PATH="$ORIGIN_TOOLS/go/bin:$ORIGIN_TOOLS/tinygo/bin:$PATH"
if [ -x "$ORIGIN_TOOLS/qemu/usr/bin/qemu-system-riscv64" ]; then
    export QEMU="$ORIGIN_TOOLS/qemu/usr/bin/qemu-system-riscv64"
else
    export QEMU="${QEMU:-qemu-system-riscv64}"
fi
export GOTOOLCHAIN=local
export GOFLAGS=-buildvcs=false
