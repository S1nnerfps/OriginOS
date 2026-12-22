#!/usr/bin/env python3
"""Exercise real QEMU relay failures using a loopback HTTP fixture."""
import json
import os
from pathlib import Path
import re
import shutil
import socket
import struct
import subprocess
import tempfile
import time

from resilience_probe import BUILD, HUGINN, ROOT, SHELL, digest, guest, stop_clean

CONSENT = b'\nrelay consent> '
MARKER = b'local-fallback note'
RECOVERY = b'\n' + MARKER + b'\\x0A\n'
CASES = (
    ('quota', b'\nBLINDR Cloud quota exhausted.'),
    ('reject', b'\nDUMBR Host proxy rejected the request.'),
    ('offline', b'\nBLINDR Host proxy is unavailable.'),
    ('timeout', b'\nBLINDR Host proxy request timed out.'),
    ('invalid', b'\nDUMBR Invalid host proxy reply.'),
)


def status(session):
    response = session.command(b'$s status', HUGINN)
    pages = re.search(rb'(\d+) free pages / (\d+) total', response)
    counts = re.search(rb'processes=(\d+) file_objects=(\d+) file_refs=(\d+) pipes=(\d+)', response)
    if not pages or not counts or counts.groups() != (b'2', b'0', b'0', b'0'):
        raise RuntimeError(f'missing or unexpected resource baseline: {response!r}')
    return [int(value) for value in pages.groups() + counts.groups()]


def same_resources(session, baseline):
    current = status(session)
    if current != baseline:
        raise RuntimeError(f'Huginn resources changed: {baseline} -> {current}')
    return current


def ask(session, request, timeout=15):
    session.command(request, CONSENT)
    session.process.stdin.write(b'yes\n')
    return session.wait(HUGINN, timeout)


def expect(response, marker):
    if marker not in response:
        raise RuntimeError(f'expected {marker!r}; got {response!r}')


def offline_work(session):
    session.command(b'$o draft a calculator window', HUGINN, b'\nERGI Cloud generation is unavailable.')
    session.command(b'$h show the release note', HUGINN, RECOVERY)
    session.command(b'$h list demo files', HUGINN, b'\n/bin/ls exited with status 0\n')
    session.command(b'$s debug shell', SHELL)
    session.command(b'gen | check', SHELL, b'\nSTREAM640 OK\n')
    session.command(b'exit', HUGINN, b'\n/bin/sh exited with status 0\n')


def wait_listener(path, process):
    deadline = time.monotonic() + 10
    while not path.exists():
        if process.poll() is not None or time.monotonic() >= deadline:
            raise RuntimeError('Go relay did not open its private test socket')
        time.sleep(.02)


def outage(temp, disk, report):
    helper = temp / 'deepseek-fixture'
    path = temp / 'adapter.sock'
    env = dict(os.environ, ORIGIN_TEST_PROVIDER_SOCKET=str(path))
    env.pop('DEEPSEEK_API_KEY', None)
    subprocess.run(['go', 'test', '-c', '-o', str(helper), './internal/huginn/deepseek'],
                   cwd=ROOT, env=env, check=True)
    host_log = BUILD / 'huginn-fault-provider.log'
    with host_log.open('wb') as log, subprocess.Popen(
        [str(helper), '-test.run=^TestQEMUProviderFailureFixture$'], env=env, stdout=log, stderr=subprocess.STDOUT
    ) as host:
        try:
            wait_listener(path, host)
            with guest(disk, temp / 'runtime', path) as session:
                try:
                    expect(session.wait(HUGINN), b'Huginn relay: dedicated VirtIO console ready')
                    session.command(b'$s remember tools theme light', HUGINN, b'Window preference saved.')
                    session.command(b'$s debug shell', SHELL)
                    session.command(b'write /demo/release-note ' + MARKER, SHELL)
                    session.command(b'exit', HUGINN)
                    session.command(b'$h show the release note', HUGINN, RECOVERY)
                    baseline = report['before'] = status(session)
                    for name, expected in CASES:
                        expect(ask(session, b'$o ' + name.encode()), expected)
                        session.command(b'$s result', HUGINN, b'action=file.read outcome=complete stage=done')
                        report['mapped_errors'][name] = same_resources(session, baseline)
                    expect(ask(session, b'$h recover plan'), RECOVERY)
                    same_resources(session, baseline)
                    host.terminate()
                    host.wait(timeout=5)
                    response = ask(session, b'$o after disconnect', timeout=45)
                    status_line = next((line for line in response.splitlines() if line.startswith(b'BLINDR ')), b'')
                    if status_line not in (CASES[2][1][1:], CASES[3][1][1:]):
                        raise RuntimeError(f'physical disconnect did not degrade to BLINDR: {response!r}')
                    report['disconnect_status'] = status_line.decode('ascii')
                    offline_work(session)
                    report['after_disconnect'] = same_resources(session, baseline)
                    session.command(b'$s restart session', HUGINN, b'init: Huginn stopped; restarting')
                    session.command(b'$s memory', HUGINN, b'tools theme=light')
                    offline_work(session)
                    report['after'] = same_resources(session, baseline)
                    session.command(b'$s debug shell', SHELL)
                    stop_clean(session)
                finally:
                    (BUILD / 'huginn-fault-outage.log').write_bytes(session.serial)
        finally:
            if host.poll() is None:
                host.terminate()
    provider_cases = [line.removeprefix('provider case: ') for line in host_log.read_text().splitlines()
                      if line.startswith('provider case: ')]
    if provider_cases != [f'othr {name}' for name, _ in CASES] + ['hugr recover plan']:
        raise RuntimeError(f'unexpected loopback provider requests: {provider_cases}')
    report['provider_cases'] = provider_cases


def send_frame(session, stream, command, expected_request, frame):
    session.command(command, CONSENT)
    session.process.stdin.write(b'yes\n')
    header = stream.read(6)
    if len(header) != 6:
        raise RuntimeError('missing guest request header')
    version, kind, size = struct.unpack('!BBI', header)
    if (version, kind) != (1, 1) or not 0 < size <= 1536:
        raise RuntimeError(f'invalid guest request header: {header!r}')
    if json.loads(stream.read(size)) != expected_request:
        raise RuntimeError('unexpected guest request or preferences')
    stream.write(frame)
    stream.flush()
    return session.wait(HUGINN)


def reboot(temp, disk, report):
    path = temp / 'frame.sock'
    with socket.socket(socket.AF_UNIX) as listener:
        listener.settimeout(10)
        listener.bind(str(path))
        listener.listen(1)
        with guest(disk, temp / 'runtime', path) as session:
            try:
                with listener.accept()[0] as connection, connection.makefile('rwb') as stream:
                    connection.settimeout(10)
                    expect(session.wait(HUGINN), b'Huginn relay: dedicated VirtIO console ready')
                    baseline = report['before'] = status(session)
                    session.command(b'$s memory', HUGINN, b'tools theme=light')
                    plan = b'{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}'
                    expect(send_frame(session, stream, b'$h recover plan', {'mode': 'hugr', 'prompt': 'recover plan'},
                                      struct.pack('!BBI', 1, 2, len(plan)) + plan), RECOVERY)
                    same_resources(session, baseline)
                    expect(send_frame(session, stream, b'$o unsupported wire version',
                                      {'mode': 'othr', 'prompt': 'unsupported wire version'},
                                      struct.pack('!BBI', 2, 3, 0)), CASES[-1][1])
                    session.command(b'$s open draft', HUGINN, b'\nDEYFTH No window draft')
                    offline_work(session)
                    report['after'] = same_resources(session, baseline)
                    session.command(b'$s debug shell', SHELL)
                    stop_clean(session)
            finally:
                (BUILD / 'huginn-fault-reboot.log').write_bytes(session.serial)


def main():
    report = {'passed': False, 'network': 'loopback HTTP and private Unix sockets',
              'kernel_sha256': digest(BUILD / 'kernel.elf'), 'rootfs_sha256': digest(BUILD / 'rootfs-base.img'),
              'outage': {'mapped_errors': {}}, 'reboot': {}}
    try:
        with tempfile.TemporaryDirectory(prefix='origin-huginn-faults-') as directory:
            temp = Path(directory)
            disk = temp / 'disk.img'
            shutil.copyfile(BUILD / 'rootfs-base.img', disk)
            outage(temp, disk, report['outage'])
            reboot(temp, disk, report['reboot'])
        report['passed'] = True
        print('PASS Huginn fault regression: HTTP statuses, provider loss, wire validation and boot recovery')
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (BUILD / 'huginn-fault-report.json').write_text(json.dumps(report, indent=2) + '\n')


if __name__ == '__main__':
    main()
