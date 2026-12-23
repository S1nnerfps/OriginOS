#!/usr/bin/env python3
"""Compare local file dispatch and pipe completion in isolated OriginOS VMs."""
from datetime import datetime, timezone
import json
from pathlib import Path
import shutil
import tempfile
import time

from kernel_accept import resources
from resilience_probe import BUILD, HUGINN, SHELL, digest, guest

READ = b'OriginOS Huginn MVP release.'
WORK = {
    'huginn_read': (b'$h show the release note', HUGINN, READ + b'\\x0A'),
    'shell_cat': (b'cat /demo/release-note', SHELL, READ),
    'pipe': (b'gen | check', SHELL, b'STREAM640 OK'),
}
REPEATS = 10


def snapshot(session, shell):
    if shell:
        result = session.command(b'mem', SHELL) + session.command(b'ps', SHELL)
    else:
        result = session.command(b'$s status', HUGINN)
    return resources(result.decode('ascii'), 3 if shell else 2)


def measure(session, name):
    command, prompt, expected = WORK[name]
    values = []
    for attempt in range(REPEATS + 1):
        start = time.monotonic_ns()
        answer = session.command(command, prompt)
        elapsed = time.monotonic_ns() - start
        if answer != command + b'\n' + expected + prompt:
            raise RuntimeError(f'unexpected {name} response: {answer!r}')
        if attempt:
            values.append(elapsed / 1e6)
    return values


def trial(folder, index):
    disk = folder / 'system.img'
    shutil.copyfile(BUILD / 'rootfs-base.img', disk)
    order = ['huginn_read', 'shell_cat']
    if index % 2:
        order.reverse()
    result = {'order': order, 'ms': {}}
    with guest(disk, folder / 'logs') as session:
        session.wait(HUGINN, 60)
        initial = result['before'] = snapshot(session, False)
        for name in order:
            if name == 'shell_cat':
                session.command(b'$s debug shell', SHELL)
                debug = result['shell'] = snapshot(session, True)
            result['ms'][name] = measure(session, name)
            if name == 'shell_cat':
                if snapshot(session, True) != debug:
                    raise RuntimeError('cat changed resources')
                session.command(b'exit', HUGINN, b'exited with status 0')
            if snapshot(session, False) != initial:
                raise RuntimeError(f'{name} changed resources')
        session.command(b'$s debug shell', SHELL)
        if snapshot(session, True) != debug:
            raise RuntimeError('shell resources differ on re-entry')
        result['ms']['pipe'] = measure(session, 'pipe')
        if snapshot(session, True) != debug:
            raise RuntimeError('pipeline changed resources')
        session.command(b'exit', HUGINN, b'exited with status 0')
        result['after'] = snapshot(session, False)
        if result['after'] != initial:
            raise RuntimeError('Huginn resources changed')
        session.command(b'exit', b'confirm> ')
        session.command(b'yes', b'OriginOS shutdown')
        if session.process.wait(timeout=15) != 0:
            raise RuntimeError('unclean shutdown')
    return result


def main():
    report = dict(passed=False, started=datetime.now(timezone.utc).isoformat(),
                  kernel_sha256=digest(BUILD / 'kernel.elf'),
                  rootfs_sha256=digest(BUILD / 'rootfs-base.img'),
                  source_sha256=digest(Path(__file__)), runs=[])
    try:
        for i in range(6):
            with tempfile.TemporaryDirectory(prefix='origin-local-') as folder:
                report['runs'].append(trial(Path(folder), i))
        report['passed'] = True
    finally:
        report['finished'] = datetime.now(timezone.utc).isoformat()
        (BUILD / 'local-measurements.json').write_text(json.dumps(report, indent=2) + '\n')
    print('PASS six boots, matched release-note reads, STREAM640 and resource recovery')


if __name__ == '__main__':
    main()
