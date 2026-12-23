#!/usr/bin/env bash
# Arguments: test disk, relay mode, VNC, auto-open browser, Windows-resolved IPv4.
set -euo pipefail
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."
source scripts/env.sh
export ORIGIN_DISK="$1" ORIGIN_RELAY_SOCKET=""
export ORIGIN_DISPLAY_BACKEND=none ORIGIN_QMP_SOCKET=""
export ORIGIN_RUN_LOG_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/originos/runs"
export ORIGIN_VNC="" ORIGIN_DISPLAY="$3"
mode="$2"
key="${DEEPSEEK_API_KEY:-}"
unset DEEPSEEK_API_KEY
if [[ "$3" == 1 ]]; then export ORIGIN_VNC=7; fi
if [[ "$mode" == local ]]; then exec bash scripts/run.sh; fi

temp=$(mktemp -d -t origin-manual.XXXXXX)
services=""
provider=""
cleanup() {
    if [[ -n "$services" ]]; then
        kill "$services" 2>/dev/null || true
        wait "$services" 2>/dev/null || true
    fi
    if [[ -n "$provider" ]]; then
        kill "$provider" 2>/dev/null || true
        wait "$provider" 2>/dev/null || true
    fi
    rm -f -- "$temp/online" "$temp/relay.sock" "$temp/qmp.sock" "$temp/screen.ppm" "$temp/ready" "$temp/ready.tmp" "$temp/services.log" "$temp/provider.log" "$temp/plan.json" "$temp/plan.tmp" "$temp/window.json" "$temp"/window-*.tmp "$temp/window.json.tick" "$temp/window.tick.tmp"
    rm -f -- "$temp"/program-[1-8].json "$temp"/program-[1-8].tmp
    rmdir -- "$temp"
}
trap cleanup EXIT
export ORIGIN_RELAY_SOCKET="$temp/relay.sock"
if [[ "$3" == 0 ]]; then
    export ORIGIN_DISPLAY=1 ORIGIN_QMP_SOCKET="$temp/qmp.sock"
fi
if [[ "$mode" == online ]]; then
    key_file="$HOME/.config/originos/deepseek-api-key"
    if [[ -z "$key" && -f "$key_file" ]]; then
        permissions=$(stat -c '%a' -- "$key_file")
        if [[ -L "$key_file" || ! -O "$key_file" ]] || (( (8#$permissions & 077) != 0 )); then
            echo "Ignoring DeepSeek credential file without private owner permissions: $key_file" >&2
        else
            IFS= read -r key <"$key_file" || true
        fi
    fi
    if [[ -z "$key" ]]; then
        printf 'DeepSeek API key (hidden): '
        IFS= read -rs key
        printf '\n'
    fi
    if [[ -z "$key" ]]; then
        echo "DeepSeek API key is required for the online session." >&2
        exit 1
    fi
    offline=false
    state="${XDG_STATE_HOME:-$HOME/.local/state}/originos"
    mkdir -p -m 700 -- "$state/online"
    audit=$(mktemp "$state/online/run.XXXXXX.jsonl")
else
    key=""
    offline=true
    audit="$temp/provider.log"
fi
if [[ "$mode" == offline || "$mode" == online ]]; then
    go build -o "$temp/online" ./cmd/huginn-online
    ipv4="$5"
    if [[ "$ipv4" == - ]]; then ipv4=""; fi
    DEEPSEEK_API_KEY="$key" "$temp/online" -offline="$offline" \
        -socket "$ORIGIN_RELAY_SOCKET" -resolved-ipv4 "$ipv4" >"$audit" 2>&1 &
    provider=$!
    unset key
    for _ in {1..100}; do
        [[ -S "$ORIGIN_RELAY_SOCKET" ]] && break
        kill -0 "$provider" || break
        sleep .05
    done
    if [[ ! -S "$ORIGIN_RELAY_SOCKET" ]]; then
        cat "$audit" >&2
        exit 1
    fi
    if [[ "$mode" == online ]]; then
        printf 'DeepSeek online: deepseek-flash, at most 8 requests this boot. Usage: %s\n' "$audit"
    else
        printf 'Offline relay: local clock and fixed examples only. No API requests.\n'
    fi
    export ORIGIN_PLAN_VIEW="$temp/plan.json"
    python3 -B scripts/manual_services.py "$temp" "$ORIGIN_QMP_SOCKET" >"$temp/services.log" 2>&1 &
    services=$!
    for _ in {1..100}; do
        [[ -f "$temp/ready" ]] && break
        kill -0 "$services" || break
        sleep .05
    done
    if [[ ! -f "$temp/ready" ]]; then
        cat "$temp/services.log" >&2
        exit 1
    fi
    url=$(cat "$temp/ready")
    printf 'OriginOS display: %s\nUse this terminal for Huginn commands and the browser for generated window controls.\n' "$url"
    if [[ "$4" == 1 ]] && command -v explorer.exe >/dev/null; then
        explorer.exe "$url" </dev/null >/dev/null 2>&1 &
    fi
fi
bash scripts/run.sh
