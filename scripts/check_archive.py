"""Compare a downloaded contest tarball with a local Git commit, without extraction."""
import argparse
import hashlib
from pathlib import Path
import re
import subprocess
import sys
import tarfile

ROOT = Path(__file__).resolve().parents[1]


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT)


def inspect(path):
    tree, refs = {}, {}
    root = None
    with tarfile.open(path, "r:gz") as archive:
        for item in archive:
            if item.isdir():
                continue
            prefix, sep, name = item.name.partition("/")
            if root is None:
                root = prefix
            if (not sep or not prefix or root != prefix or not item.isfile()
                    or "\\" in name or set(item.name.split("/")) & {"", ".", ".."}):
                raise ValueError(f"unexpected archive entry {item.name!r}")
            if name in refs or name in tree:
                raise ValueError(f"duplicate entry {name!r}")
            if name.startswith(".git/"):
                if name in (".git/HEAD", ".git/refs/heads/main"):
                    refs[name] = archive.extractfile(item).read(128).strip()
                continue
            digest = hashlib.sha1(f"blob {item.size}\0".encode())
            with archive.extractfile(item) as stream:
                for chunk in iter(lambda: stream.read(65536), b""):
                    digest.update(chunk)
            tree[name] = digest.hexdigest()
    commit = refs.get(".git/refs/heads/main", b"")
    if refs.get(".git/HEAD") != b"ref: refs/heads/main" or not re.fullmatch(b"[0-9a-f]{40}", commit):
        raise ValueError("missing main branch metadata, cannot verify version")
    return commit.decode(), tree


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path)
    parser.add_argument("--ref", default="HEAD", help="intended local commit (default HEAD)")
    args = parser.parse_args()
    target = git("rev-parse", "--verify", "--end-of-options", args.ref + "^{commit}").decode().strip()
    expected = {}
    for entry in git("ls-tree", "-rz", target).split(b"\0"):
        if entry:
            metadata, path = entry.split(b"\t", 1)
            expected[path.decode()] = metadata.split()[2].decode()
    actual, tree = inspect(args.archive)
    print(f"target  {target}\narchive {actual}")
    changed = {p for p in tree.keys() & expected.keys() if tree[p] != expected[p]}
    for label, names in (("missing", expected.keys() - tree.keys()), ("changed", changed),
                         ("extra", tree.keys() - expected.keys())):
        print(f"{label}: {len(names)}", *sorted(names)[:5])
    if target != actual or tree != expected:
        print("FAIL: archive does not match target")
        return 1
    print(f"PASS: main and all {len(tree)} file contents match")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, EOFError, tarfile.TarError, ValueError, subprocess.CalledProcessError) as exc:
        print(f"Cannot verify: {exc}", file=sys.stderr)
        sys.exit(2)
