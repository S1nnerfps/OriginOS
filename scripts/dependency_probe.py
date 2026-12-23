#!/usr/bin/env python3
"""Prove that a rejected sleep leaves the guest usable, with no leaked FDs."""
import json
from pathlib import Path
import re
import shutil
import tempfile

from huginn_fault_probe import status, same_resources
from resilience_probe import BUILD, HUGINN, SHELL, guest


def counters(session):
    data = session.command(b'$s tasks', HUGINN)
    match = re.search(rb'dependency checks=(\d+) rejected_read=(\d+) rejected_write=(\d+) rejected_wait=(\d+)', data)
    if not match:
        raise RuntimeError('missing kernel counters')
    return dict(zip(('checks', 'read', 'write', 'wait'), map(int, match.groups())))


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'dependencies.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'logs') as session:
            try:
                session.wait(HUGINN, 60)
                baseline = status(session)
                initial = counters(session)
                rounds = 8
                for _ in range(rounds):
                    session.command(b'$s pipe test', HUGINN, b'PASS pipe dependencies')
                    same_resources(session, baseline)
                after = counters(session)
                delta = {key: after[key] - initial[key] for key in after}
                # Whichever syscall closes the parent/child cycle loses.
                if (delta['write'] != rounds or delta['read'] < rounds or
                        not delta['wait'] or delta['read'] + delta['wait'] != 3 * rounds):
                    raise RuntimeError(f'wrong deadlock count: {delta}')
                session.command(b'$s debug shell', SHELL)
                for _ in range(rounds):
                    session.command(b'gen | check', SHELL, b'STREAM640 OK')
                session.command(b'exit', HUGINN, b'/bin/sh exited with status 0')
                same_resources(session, baseline)
                final = counters(session)
                if final['checks'] <= after['checks'] or any(
                        final[k] != after[k] for k in ('read', 'write', 'wait')):
                    raise RuntimeError('healthy pipeline did not block normally')
                session.command(b'exit', b'\nconfirm> ')
                session.command(b'yes', b'OriginOS shutdown')
                if session.process.wait(timeout=12):
                    raise RuntimeError('unclean shutdown')
                report = dict(baseline=baseline, rounds=rounds, initial=initial, after=after, final=final)
                (BUILD / 'dependencies.json').write_text(json.dumps(report, indent=2))
                print('PASS dependency regression', report)
            finally:
                (BUILD / 'dependencies.serial.log').write_bytes(session.serial)


if __name__ == '__main__':
    main()
