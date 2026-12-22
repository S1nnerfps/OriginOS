#!/usr/bin/env python3
"""Exercise relay authorization, normal-run crash logging and disk recovery in QEMU."""
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import selectors
import shutil
import subprocess
import tempfile
import time
import zipfile

from run_logged import KEEP

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / 'build'
HUGINN = b'\nhuginn> '
SHELL = b'\norigin$ '
CANARY = b'private-resilience-canary'
SAVED = b'origin-recovery-marker'


def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


class Session:
    def __init__(self, process):
        self.process = process
        self.serial = bytearray()
        self.selector = selectors.DefaultSelector()
        self.selector.register(process.stdout, selectors.EVENT_READ)

    def wait(self, marker, timeout=15):
        data = bytearray()
        deadline = time.monotonic() + timeout
        while marker not in data:
            if time.monotonic() > deadline:
                raise TimeoutError(f'waiting for {marker!r}; last output {data[-600:]!r}')
            for key, _ in self.selector.select(.1):
                chunk = os.read(key.fd, 65536)
                if not chunk:
                    raise RuntimeError(f'process ended before {marker!r}: {data[-600:]!r}')
                self.serial.extend(chunk)
                data.extend(chunk.replace(b'\r', b''))
        return bytes(data)

    def command(self, command, prompt, expected=b''):
        self.process.stdin.write(command + b'\n')
        response = self.wait(prompt)
        if expected not in response:
            raise RuntimeError(f'{command!r} did not return {expected!r}: {response[-900:]!r}')
        return response


@contextmanager
def guest(disk, logs, relay=''):
    env = dict(os.environ, ORIGIN_DISK=str(disk), ORIGIN_RUN_LOG_DIR=str(logs),
               ORIGIN_RELAY_SOCKET=str(relay), ORIGIN_DISPLAY='0',
               ORIGIN_DISPLAY_BACKEND='none', ORIGIN_QMP_SOCKET='')
    process = subprocess.Popen(['bash', 'scripts/run.sh'], cwd=ROOT, env=env,
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.STDOUT, bufsize=0)
    session = Session(process)
    try:
        yield session
    finally:
        if process.poll() is None:
            process.terminate()
            process.wait(timeout=10)
        session.selector.close()
        process.stdin.close()
        process.stdout.close()


def disk_command(*arguments, fail=False):
    result = subprocess.run(['python3', 'scripts/disk_backup.py', *map(str, arguments)],
                            cwd=ROOT, capture_output=True, text=True, timeout=30)
    if fail:
        if not result.returncode:
            raise RuntimeError(f'operation unexpectedly succeeded: {arguments}')
        return result.stderr
    result.check_returncode()
    return json.loads(result.stdout)


def logs_at(directory):
    return [entry for path in directory.glob('run-*.jsonl')
            for entry in map(json.loads, path.read_text().splitlines())]


def stop_clean(session):
    session.command(b'shutdown', b'OriginOS shutdown')
    if session.process.wait(10) != 0:
        raise RuntimeError('guest shutdown failed')


def prove_relay(disk, logs, temp, archive):
    relay = temp / 'relay.sock'
    helper = temp / 'relay'
    env = dict(os.environ)
    env.pop('DEEPSEEK_API_KEY', None)
    subprocess.run(['go', 'build', '-o', str(helper), './cmd/huginn-relay'], cwd=ROOT, env=env, check=True)
    with subprocess.Popen([str(helper), '-fixture-socket', str(relay)], env=env,
                          stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL) as proxy:
        try:
            deadline = time.monotonic() + 5
            while not relay.exists():
                if proxy.poll() is not None or time.monotonic() > deadline:
                    raise RuntimeError('offline relay server failed to listen')
                time.sleep(.02)
            with guest(disk, logs, relay) as session:
                session.wait(HUGINN)
                if 'image is busy' not in disk_command('backup', disk, archive, fail=True) or archive.exists():
                    raise RuntimeError('running disk was not protected against a backup')
                session.command(b'$s debug shell', SHELL)
                session.command(b'relay-check', SHELL, b'Relay access denied for this program.')
                session.command(b'/bin/huginn', HUGINN)
                session.command(b'$o draft a calculator window', HUGINN, b'ERGI Cloud generation is unavailable.')
                session.command(b'$s end this session', SHELL)
                session.command(b'fault', SHELL, b'USER FAULT pid=')
                session.command(b'echo ' + CANARY, SHELL, CANARY)
                session.command(b'write /recovery-marker ' + SAVED, SHELL)
                session.command(b'exit', HUGINN)
                session.command(b'$s restart session', HUGINN, b'init: Huginn stopped; restarting')
                session.command(b'$o draft a calculator window', b'\nrelay consent> ')
                session.command(b'yes', HUGINN, b'Calculator window preview')
                session.command(b'$s debug shell', SHELL)
                stop_clean(session)
        finally:
            if proxy.poll() is None:
                proxy.terminate()


def prove_disks(disk, logs, temp, archive, report):
    original = digest(disk)
    metadata = disk_command('backup', disk, archive)
    if metadata != disk_command('check', archive) or metadata['sha256'] != original:
        raise RuntimeError('backup validation differs from source')
    disk_command('backup', disk, archive, fail=True)
    restored = temp / 'restored.img'
    if disk_command('restore', archive, restored) != metadata or digest(restored) != original:
        raise RuntimeError('restored bytes differ from source')
    disk_command('restore', archive, restored, fail=True)
    disk_command('inspect', restored)
    exported = temp / 'marker.txt'
    disk_command('extract', restored, '/recovery-marker', exported)
    if exported.read_bytes() != SAVED + b'\n' or digest(restored) != original:
        raise RuntimeError('read-only extraction failed or changed the image')
    with guest(restored, logs) as session:
        session.wait(HUGINN)
        session.command(b'$s debug shell', SHELL)
        session.command(b'cat /recovery-marker', SHELL, b'\n' + SAVED + b'\n')
        stop_clean(session)
    corrupted = temp / 'damaged.img'
    shutil.copyfile(restored, corrupted)
    with corrupted.open('r+b') as file:
        file.seek(4096)
        file.write(b'X')
    damaged_digest = digest(corrupted)
    disk_command('inspect', corrupted, fail=True)
    if digest(corrupted) != damaged_digest or digest(disk) != original:
        raise RuntimeError('test changed a source disk')
    with guest(corrupted, logs) as session:
        session.wait(b'FAIL: mount and recover root OriginFS')
        if session.process.wait(10) == 0:
            raise RuntimeError('damaged disk unexpectedly booted')
    bad_archive = temp / 'bad.originbackup'
    with zipfile.ZipFile(bad_archive, 'w') as archive_file:
        archive_file.write(restored, 'originfs.img')
        archive_file.writestr('manifest.json', json.dumps({'format': 1, **metadata, 'sha256': '0'*64}))
    rejected = temp / 'rejected.img'
    disk_command('restore', bad_archive, rejected, fail=True)
    if rejected.exists():
        raise RuntimeError('corrupted backup published a destination')
    report['backup'] = {**metadata, 'restored_boot': True, 'readonly_export': True,
                        'busy_image_rejected': True, 'bad_checksum_rejected': True}


def main():
    report = {'passed': False, 'kernel_sha256': digest(BUILD / 'kernel.elf'),
              'rootfs_sha256': digest(BUILD / 'rootfs-base.img')}
    try:
        with tempfile.TemporaryDirectory(prefix='origin-resilience-') as directory:
            temp = Path(directory)
            disk = temp / 'working.img'
            logs = temp / 'logs'
            archive = temp / 'snapshot.originbackup'
            shutil.copyfile(BUILD / 'rootfs-base.img', disk)
            prove_relay(disk, logs, temp, archive)
            report['relay'] = {'other_syscalls_denied': True, 'other_huginn_denied': True,
                               'init_restart_authorized': True}
            prove_disks(disk, logs, temp, archive, report)
            entries = logs_at(logs)
            names = {entry['event'] for entry in entries}
            required = {'start', 'user_fault', 'guest_shutdown', 'huginn_restart', 'storage_failure', 'exit'}
            if not required <= names or CANARY in json.dumps(entries).encode():
                raise RuntimeError(f'bad persisted events: found {names}')
            high_volume = temp / 'log-limit'
            subprocess.run(['python3', 'scripts/run_logged.py', str(high_volume), str(BUILD / 'kernel.elf'),
                            'python3', '-c', "print('USER FAULT pid=3 cause=0x7 pc=0x10\\n' * 3000)"],
                           cwd=ROOT, stdout=subprocess.DEVNULL, check=True)
            bounded = next(high_volume.glob('run-*.jsonl'))
            bounded_events = {entry['event'] for entry in logs_at(high_volume)}
            if bounded.stat().st_size > 65536 or not {'detail_limit_reached', 'exit'} <= bounded_events:
                raise RuntimeError('verbose guest output exceeded the diagnostic log budget')
            for _ in range(KEEP):
                subprocess.run(['python3', 'scripts/run_logged.py', str(logs), str(BUILD / 'kernel.elf'),
                                'true'], cwd=ROOT, check=True)
            if len(list(logs.glob('run-*.jsonl'))) != KEEP:
                raise RuntimeError('log retention did not prune closed runs')
            report['logs'] = entries
            report['retention'] = KEEP
            report['bounded_log_bytes'] = bounded.stat().st_size
        report['passed'] = True
        print('PASS OriginOS resilience: relay authorization, bounded diagnostics and backup boot/restore')
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (BUILD / 'resilience-report.json').write_text(json.dumps(report, indent=2) + '\n')


if __name__ == '__main__':
    main()
