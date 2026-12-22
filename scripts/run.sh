#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/env.sh
disk="${ORIGIN_DISK:-build/originfs.img}"
if [[ ! -f "$disk" ]]; then
    echo "Missing $disk; build OriginOS first." >&2
    exit 1
fi
# Keep the cooperative lock off the raw image so QEMU can take its own
# byte-range locks on filesystems such as WSL DrvFS.
lock_dir="${XDG_STATE_HOME:-$HOME/.local/state}/originos/disk-locks"
mkdir -p -m 700 -- "$lock_dir"
exec 9>>"$lock_dir/$(stat -Lc '%d-%i' -- "$disk")"
if ! flock -n 9; then
    echo "OriginFS image is busy: $disk" >&2
    exit 1
fi
relay=()
if [[ -n "${ORIGIN_RELAY_SOCKET:-}" ]]; then
    relay=(-chardev "socket,id=huginn,path=$ORIGIN_RELAY_SOCKET"
           -device virtio-serial-device,id=huginn-bus,max_ports=1
           -device virtconsole,bus=huginn-bus.0,nr=0,chardev=huginn)
fi
display=(-display "${ORIGIN_DISPLAY_BACKEND:-none}")
if [[ "${ORIGIN_DISPLAY:-0}" == 1 ]]; then
    display+=(-device ramfb)
fi
if [[ -n "${ORIGIN_VNC:-}" ]]; then
    if [[ ! "$ORIGIN_VNC" =~ ^[0-9]{1,2}$ ]]; then
        echo "ORIGIN_VNC must be a display number from 0 to 99." >&2
        exit 1
    fi
    display+=(-vnc "127.0.0.1:$ORIGIN_VNC")
fi
if [[ -n "${ORIGIN_QMP_SOCKET:-}" ]]; then
    display+=(-qmp "unix:$ORIGIN_QMP_SOCKET,server=on,wait=off")
fi
launcher=()
log_dir="${ORIGIN_RUN_LOG_DIR-}"
if [[ ! -v ORIGIN_RUN_LOG_DIR && ! -v ORIGIN_DISK ]]; then
    log_dir="${XDG_STATE_HOME:-$HOME/.local/state}/originos/runs"
fi
if [[ -n "$log_dir" ]]; then
    launcher=(python3 scripts/run_logged.py "$log_dir" build/kernel.elf)
fi
exec "${launcher[@]}" "$QEMU" -machine virt -bios none -m 128M -smp 1 "${display[@]}" \
    -audiodev none,id=noaudio -serial stdio -monitor none -kernel build/kernel.elf \
    -global virtio-mmio.force-legacy=false \
    -drive "file=$disk,if=none,format=raw,id=root" -device virtio-blk-device,drive=root "${relay[@]}"
