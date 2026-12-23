#!/usr/bin/env python3
"""Forward the interactive console and retain bounded diagnostic events on the host."""
from plan_view import PlanView
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import signal
import stat
import subprocess
import sys
import tempfile
from datetime import datetime, timezone

KEEP = 10
DETAIL_LIMIT = 60 * 1024
MAX_LINE = 256
NUM = rb'(?:0x)?[0-9a-fA-F]+'
EVENTS = {
    'kernel_trap': re.compile(rb'KERNEL TRAP cause=' + NUM + rb' pc=' + NUM + rb' value=' + NUM),
    'user_fault': re.compile(rb'USER FAULT pid=[0-9]+ cause=' + NUM + rb' pc=' + NUM),
    'storage_failure': re.compile(rb'FAIL: (?:mount and recover root OriginFS|initialize S-mode VirtIO block|writable disk with durable flush)'),
    'guest_shutdown': re.compile(rb'OriginOS shutdown'),
    'huginn_restart': re.compile(rb'init: Huginn stopped; restarting'),
}


def open_log(directory):
    directory.mkdir(parents=True, mode=0o700, exist_ok=True)
    info = directory.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError(f'log directory must be private and owned by the current user: {directory}')
    # Serialize pruning, keeping active supervisors' logs in all cases.
    with (directory / '.rotation.lock').open('a+b') as rotation:
        fcntl.flock(rotation, fcntl.LOCK_EX)
        fd, name = tempfile.mkstemp(prefix='run-', suffix='.jsonl', dir=directory)
        stream = os.fdopen(fd, 'wb', buffering=0)
        try:
            fcntl.flock(stream, fcntl.LOCK_EX)
            logs = sorted(directory.glob('run-*.jsonl'), key=lambda path: path.stat().st_mtime_ns, reverse=True)
            for path in logs[KEEP:]:
                if path == Path(name):
                    continue
                with path.open('rb') as old:
                    try:
                        fcntl.flock(old, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    except BlockingIOError:
                        continue
                    path.unlink()
        except BaseException:
            stream.close()
            raise
    return stream


class Events:
    def __init__(self, stream):
        self.view = PlanView(os.environ.get("ORIGIN_PLAN_VIEW"))
        self.stream = stream
        self.line = bytearray()
        self.long_line = False
        self.truncated = False

    def record(self, event, *, durable=False, **fields):
        data = dict(time=datetime.now(timezone.utc).isoformat(), event=event, **fields)
        self.stream.write(json.dumps(data, separators=(',', ':')).encode() + b'\n')
        if durable:
            os.fsync(self.stream.fileno())

    def feed(self, chunk):
        for byte in chunk:
            if byte == 10:
                if not self.long_line:
                    self.inspect(bytes(self.line).rstrip(b'\r'))
                self.line.clear()
                self.long_line = False
            elif len(self.line) < MAX_LINE:
                self.line.append(byte)
            else:
                self.long_line = True

    def inspect(self, line):
        if self.view.path:
            self.view.inspect(line)
        for event, pattern in EVENTS.items():
            if pattern.fullmatch(line):
                if self.stream.tell() < DETAIL_LIMIT:
                    self.record(event, durable=event in ('kernel_trap', 'storage_failure'), detail=line.decode('ascii'))
                elif not self.truncated:
                    self.record('detail_limit_reached')
                    self.truncated = True
                break


def run(directory, kernel, command):
    with open_log(directory) as stream:
        events = Events(stream)
        with kernel.open('rb') as image:
            digest = hashlib.file_digest(image, 'sha256').hexdigest()
        events.record('start', durable=True, kernel_sha256=digest)
        try:
            child = subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0)
        except OSError as error:
            events.record('launch_failed', durable=True, errno=error.errno)
            raise

        def stop(signum, _frame):
            if child.poll() is None:
                child.send_signal(signum)

        previous = {signum: signal.signal(signum, stop) for signum in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP)}
        try:
            while chunk := child.stdout.read(8192):
                events.feed(chunk)
                sys.stdout.buffer.write(chunk)
                sys.stdout.buffer.flush()
        finally:
            if child.poll() is None:
                try:
                    child.wait(timeout=2)
                except subprocess.TimeoutExpired:
                    child.terminate()
                    try:
                        child.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        child.kill()
                        child.wait()
            child.stdout.close()
            events.record('exit', durable=True, returncode=child.returncode)
            for signum, handler in previous.items():
                signal.signal(signum, handler)
        return child.returncode if child.returncode >= 0 else 128 - child.returncode


if __name__ == '__main__':
    try:
        sys.exit(run(Path(sys.argv[1]).resolve(), Path(sys.argv[2]), sys.argv[3:]))
    except (OSError, ValueError) as error:
        print(f'OriginOS run log: {error}', file=sys.stderr)
        sys.exit(1)
