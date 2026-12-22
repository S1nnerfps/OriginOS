#!/usr/bin/env python3
"""Back up, verify, restore or inspect an offline OriginFS image."""
import argparse
from contextlib import contextmanager
import fcntl
import hashlib
import json
import os
from pathlib import Path
import stat
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
IMAGE = 'originfs.img'
MANIFEST = 'manifest.json'


@contextmanager
def offline(path):
    with path.open('rb') as disk:
        info = os.fstat(disk.fileno())
        if not stat.S_ISREG(info.st_mode) or not info.st_size or info.st_size % 4096:
            raise ValueError('expected an OriginFS image file aligned to 4096 bytes')
        state = Path(os.environ.get('XDG_STATE_HOME') or Path.home() / '.local/state')
        lock_dir = state / 'originos/disk-locks'
        lock_dir.mkdir(mode=0o700, parents=True, exist_ok=True)
        with (lock_dir / f'{info.st_dev}-{info.st_ino}').open('ab') as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError as error:
                raise ValueError('OriginFS image is busy; shut down its QEMU instance first') from error
            yield disk


@contextmanager
def publish_new(destination):
    # Use a sibling temp file and link only after validation; never replace an
    # existing path or publish a partial image when copying is interrupted.
    if os.path.lexists(destination):
        raise FileExistsError(destination)
    with tempfile.NamedTemporaryFile(prefix='.origin-', dir=destination.parent) as temp:
        yield temp
        temp.flush()
        os.fsync(temp.fileno())
        os.link(temp.name, destination)


def transfer(source, output=None):
    sha = hashlib.sha256()
    size = 0
    while chunk := source.read(1024 * 1024):
        sha.update(chunk)
        size += len(chunk)
        if output is not None:
            output.write(chunk)
    return {'bytes': size, 'sha256': sha.hexdigest()}


def verify(bundle, output=None):
    with zipfile.ZipFile(bundle, 'r') as archive:
        if sorted(archive.namelist()) != sorted([IMAGE, MANIFEST]) or archive.getinfo(MANIFEST).file_size > 1024:
            raise ValueError('invalid OriginFS backup structure')
        manifest = json.loads(archive.read(MANIFEST))
        size = archive.getinfo(IMAGE).file_size
        if (not isinstance(manifest, dict) or manifest.get('format') != 1 or
                manifest.get('bytes') != size or not size or size % 4096):
            raise ValueError('invalid OriginFS backup manifest or image size')
        with archive.open(IMAGE) as image:
            observed = transfer(image, output)
        if manifest != {'format': 1, **observed}:
            raise ValueError('OriginFS backup size or SHA-256 mismatch')
    return observed


def backup(image, output):
    with offline(image) as disk, publish_new(output) as temp:
        with zipfile.ZipFile(temp, 'w', compression=zipfile.ZIP_STORED) as archive:
            with archive.open(IMAGE, 'w', force_zip64=True) as member:
                metadata = transfer(disk, member)
            archive.writestr(MANIFEST, json.dumps({'format': 1, **metadata}))
        temp.seek(0)
        return verify(temp)


def restore(bundle, output):
    with publish_new(output) as image:
        return verify(bundle, image)


def inspect(image, guest_path, output):
    with offline(image) as disk:
        # The caller owns the lock. Pass its inherited descriptor so the Go
        # tool reads that same inode even if the path is renamed.
        result = subprocess.run(
            ['go', 'run', './cmd/origin-recover', '/proc/self/fd/0', *([guest_path] if guest_path else [])],
            cwd=ROOT, check=True, stdin=disk, stdout=subprocess.PIPE,
            env=dict(os.environ, GOFLAGS='-buildvcs=false', GOTOOLCHAIN='local'),
        )
        if output is None:
            return {'originfs_mount': 'ok'}
        with publish_new(output) as target:
            target.write(result.stdout)
        return {'bytes': len(result.stdout), 'sha256': hashlib.sha256(result.stdout).hexdigest()}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_subparsers(dest='mode', required=True)
    for mode, arguments in {
        'backup': ('image', 'bundle'), 'check': ('bundle',), 'restore': ('bundle', 'image'),
        'inspect': ('image',), 'extract': ('image', 'guest_path', 'output'),
    }.items():
        command = modes.add_parser(mode)
        for argument in arguments:
            command.add_argument(argument, type=str if argument == 'guest_path' else Path)
    args = parser.parse_args()
    try:
        if args.mode == 'backup':
            result = backup(args.image, args.bundle)
        elif args.mode == 'check':
            result = verify(args.bundle)
        elif args.mode == 'restore':
            result = restore(args.bundle, args.image)
        else:
            result = inspect(args.image, getattr(args, 'guest_path', None), getattr(args, 'output', None))
        print(json.dumps(result))
    except (OSError, ValueError, zipfile.BadZipFile, subprocess.CalledProcessError) as error:
        parser.exit(1, f'OriginFS: {error}\n')


if __name__ == '__main__':
    main()
