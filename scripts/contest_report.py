"""Run the offline judging sequence. Never count a previous probe report as a pass."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / "build"
REPORT = BUILD / "contest-report.json"


def digest(path):
    with path.open("rb") as stream:
        return hashlib.sha256(stream.read()).hexdigest()


def disk_state():
    disk = BUILD / "originfs.img"
    return digest(disk) if disk.exists() else None


def stages():
    yield "kernel-and-huginn", ["bash", "scripts/verify.sh"]
    yield "programs", [sys.executable, "-m", "unittest", "discover", "-s", "scripts",
                       "-p", "test_program*.py"]
    for name in ("semantic", "learning", "task", "dependency", "plan", "parallel",
                 "recovery", "plan_view", "desktop"):
        yield name, [sys.executable, f"scripts/{name}_probe.py"]
    yield "offline-benchmark", [sys.executable, "scripts/plan_benchmark.py"]


def save(report):
    tmp = REPORT.with_suffix(".tmp")
    tmp.write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
    tmp.replace(REPORT)


def main():
    os.chdir(ROOT)
    BUILD.mkdir(exist_ok=True)
    checks = list(stages())
    report = dict(passed=False, offline=True, total=len(checks), stages=[])
    save(report)
    before = disk_state()
    try:
        for name, command in checks:
            print(f"\n[{len(report['stages']) + 1}/{len(checks)}] {name}", flush=True)
            row = dict(name=name, passed=False)
            report["stages"].append(row)
            save(report)
            start = time.monotonic()
            proc = subprocess.run(command, check=False)
            row.update(seconds=round(time.monotonic() - start, 2), exit_code=proc.returncode)
            proc.check_returncode()
            row["passed"] = True
        report["sha256"] = {name: digest(BUILD / name) for name in
                            ("kernel.elf", "rootfs-base.img", "desktop-failure.png",
                             "desktop-result.png")}
    finally:
        report["persistent_disk_unchanged"] = before == disk_state()
        save(report)
    if not report["persistent_disk_unchanged"]:
        raise RuntimeError("originfs.img changed during verification")
    report["passed"] = True
    save(report)
    print(f"PASS {len(checks)}/{len(checks)} offline stages. See build/{REPORT.name}")


if __name__ == "__main__":
    main()
