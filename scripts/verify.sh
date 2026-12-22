#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source scripts/env.sh
ORIGIN_PRESERVE_DISK=1 python3 scripts/build.py
bash scripts/test.sh
bash programs/test.sh
python3 scripts/test_tasks.py
python3 scripts/smoke.py
python3 scripts/memory_probe.py
python3 scripts/file_probe.py
python3 scripts/kernel_accept.py
python3 scripts/huginn_relay_probe.py
python3 scripts/huginn_display_probe.py
go test ./cmd/huginn-relay ./cmd/huginn-online ./cmd/origin-recover
python3 scripts/manual_window_test.py
python3 scripts/huginn_clock_probe.py
python3 scripts/resilience_probe.py
python3 scripts/huginn_fault_probe.py
