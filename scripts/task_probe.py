#!/usr/bin/env python3
"""Exercise guest task admission and lifecycle using an isolated boot disk."""
import json
from pathlib import Path
import re
import shutil
import tempfile

from huginn_fault_probe import status, same_resources
from resilience_probe import BUILD, HUGINN, SHELL, guest


def tasks(session):
    reply = session.command(b'$s tasks', HUGINN)
    values = dict((key.decode(), int(value)) for key, value in re.findall(rb'(\w+)=(\d+)', reply))
    print(values, flush=True)
    return values


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'tasks.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'logs') as session:
            session.wait(HUGINN, 60)
            baseline = status(session)
            initial = tasks(session)
            for _ in range(3):
                session.command(b'$s budget 1', HUGINN, b'Next task page limit: 1')
                session.command(b'$h list demo files', HUGINN, b'task resource budget denied')
                same_resources(session, baseline)
            denied = tasks(session)
            assert denied['denied'] == initial['denied'] + 3
            assert denied['started'] == initial['started']
            history = []
            for _ in range(2):
                session.command(b'$h list demo files', HUGINN, b'/bin/ls exited with status 0')
                same_resources(session, baseline)
                history.append(tasks(session))
            assert history[0]['limit'] == 64 and history[0]['estimate'] == 64
            assert history[1]['estimate'] == min(64, history[0]['peak_pages'] + 4)
            session.command(b'$s budget 48', HUGINN, b'Next task page limit: 48')
            session.command(b'$s debug shell', SHELL)
            session.command(b'gen | check', SHELL, b'STREAM640 OK')
            # A second copy of the same executable has no init delegation.
            session.command(b'/bin/huginn', HUGINN)
            session.command(b'$h list demo files', HUGINN, b'task fork unavailable')
            session.command(b'$s end this session', SHELL)
            session.command(b'exit', HUGINN, b'/bin/sh exited with status 0')
            same_resources(session, baseline)
            final = tasks(session)
            assert final['started'] == final['finished'] == initial['started'] + 3
            assert final['boosts'] == initial['boosts'] + 1
            assert final['limit'] == 48 and final['peak_pages'] <= 48
            assert final['exec_failed'] == 0 and final['class'] == 2
            session.command(b'exit', b'\nconfirm> ')
            session.command(b'yes', b'OriginOS shutdown')
            if session.process.wait(timeout=12):
                raise RuntimeError('unclean shutdown')
            (BUILD / 'task-probe.serial.log').write_bytes(session.serial)
            (BUILD / 'task-probe.json').write_text(json.dumps(dict(
                baseline=baseline, initial=initial, denied=denied, listing=history, final=final), indent=2))
            print('PASS Huginn task admission, budget reset, dispatch and reclamation')


if __name__ == '__main__':
    main()
