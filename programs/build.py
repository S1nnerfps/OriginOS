#!/usr/bin/env python3
"""Compile disk user programs only; never patch TinyGo or build the kernel.

Default output is an isolated temporary directory. Writing shared build/ needs
the caller to hold V001, exactly as for the main build entry point.
"""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
PROGRAMS = ("init", "huginn", "sh", "tools", "display")


def build(output, tinygo=None):
    output = Path(output).resolve()
    output.mkdir(parents=True, exist_ok=True)
    tinygo = tinygo or shutil.which("tinygo")
    if not tinygo:
        raise RuntimeError("source scripts/env.sh first (TinyGo is required)")
    flags = ["--target=riscv64-unknown-none-elf", "-march=rv64imac_zicsr_zifencei",
             "-mabi=lp64", "-mno-relax", "-mcmodel=medany", "-msmall-data-limit=0",
             "-ffreestanding", "-fno-builtin", "-fno-stack-protector", "-fno-pic",
             "-fno-pie", "-Os", "-Wall", "-Wextra", "-Werror"]
    objects = {}
    sources = {"start": ROOT / "programs/start.S", "syscall": ROOT / "user/syscall.S",
               "runtime": ROOT / "user/runtime.c"}
    for name in PROGRAMS:
        sources[name] = ROOT / "programs" / (name + ".c")
    for name, source in sources.items():
        obj = output / (name + ".o")
        subprocess.run([tinygo, "clang", *flags, "-c", str(source), "-o", str(obj)], check=True)
        objects[name] = obj
    result = {}
    for name in PROGRAMS:
        path = output / (name + ".elf")
        subprocess.run([tinygo, "ld.lld", "-m", "elf64lriscv", "--no-relax",
                        "-T", str(ROOT / "programs/program.ld"), "-o", str(path),
                        *[str(objects[obj]) for obj in ("start", name, "syscall", "runtime")]], check=True)
        data = path.read_bytes()
        result[name] = {"path": str(path), "bytes": len(data), "sha256": hashlib.sha256(data).hexdigest()}
    (output / "programs.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    output = args.output or Path(tempfile.mkdtemp(prefix="originos-programs-"))
    print(json.dumps(build(output), indent=2))


if __name__ == "__main__":
    main()
