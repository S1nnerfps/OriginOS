#!/usr/bin/env python3
"""Read-only source checks for both tracked files and new local modules."""
from pathlib import Path
import shutil
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[1]
TREES = "arch cmd internal kernel probes programs runtime scripts targets user".split()
SUFFIXES = {".go", ".c", ".h", ".S", ".ld", ".sh", ".py", ".js"}


def issues(data):
    if data.startswith(b"\xef\xbb\xbf"):
        yield "unexpected UTF-8 BOM"
    try:
        data.decode("utf-8")
    except UnicodeDecodeError as error:
        yield f"invalid UTF-8 at byte {error.start}"
    if b"\r" in data:
        yield "expected LF line endings"
    if data and not data.endswith(b"\n"):
        yield "missing final newline"
    for number, line in enumerate(data.splitlines(), 1):
        if line.endswith((b" ", b"\t")):
            yield f"line {number}: trailing whitespace"


def main():
    failed = False
    go_files = []
    count = 0
    for tree in TREES:
        for path in sorted((ROOT / tree).rglob("*")):
            if path.suffix not in SUFFIXES or not path.is_file() or path.is_symlink():
                continue
            name = path.relative_to(ROOT)
            count += 1
            for message in issues(path.read_bytes()):
                print(f"{name}: {message}", file=sys.stderr)
                failed = True
            if path.suffix == ".go":
                go_files.append(name)

    if not go_files or not shutil.which("gofmt"):
        sys.exit("Expected Go sources and gofmt on PATH. In WSL: source scripts/env.sh")
    # gofmt -l lists formatting differences but exits zero for valid syntax.
    result = subprocess.run(["gofmt", "-l", *go_files], cwd=ROOT, stdout=subprocess.PIPE)
    if result.stdout:
        print("Run gofmt on these files:", file=sys.stderr)
        sys.stderr.buffer.write(result.stdout)
    if failed or result.returncode or result.stdout:
        return 1
    print(f"PASS: {count} source files, {len(go_files)} Go files checked with gofmt")
    return 0


if __name__ == "__main__":
    sys.exit(main())
