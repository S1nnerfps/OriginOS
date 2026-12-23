#!/usr/bin/env python3
"""Exercise Huginn serial plans and real kernel admission on an isolated disk."""
import json
from pathlib import Path
import shutil
import tempfile

from huginn_fault_probe import same_resources, status
from resilience_probe import BUILD, HUGINN, guest
from task_probe import tasks

CONFIRM = b'\nconfirm> '
PROMPT = '$h 帮我看看演示目录，然后把里面的设计说明读出来'.encode()
DESIGN = b'Huginn dispatches local tasks'
RELEASE = b'OriginOS Huginn MVP release'


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'plan.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'logs') as s:
            try:
                s.wait(HUGINN, 60)
                baseline = status(s)
                initial = tasks(s)
                s.command(b'$s plan', HUGINN, b'No local plan')
                s.command(b'$h plan list demo files then read /demo/../x', HUGINN, b'Plan rejected')
                s.command(b'$s model on', HUGINN, b'Local model on')
                s.command(b'$h list demo files then shutdown', HUGINN, b'Plan rejected')
                s.command(b'$s budget 1', HUGINN, b'Next task page limit: 1')
                s.command(PROMPT, CONFIRM, b'step=1 after=0 demo.list pages=1 pending')
                cancelled = s.command(b'no', HUGINN, b'design-note cancelled')
                assert DESIGN not in cancelled
                unchanged = tasks(s)
                for key in ('started', 'denied', 'finished'):
                    assert unchanged[key] == initial[key]
                s.command(PROMPT, CONFIRM, b'demo.list pages=1 pending')
                denied = s.command(b'yes', HUGINN, b'task resource budget denied')
                assert b'stage=fork' in denied and b'design-note skipped' in denied and DESIGN not in denied
                same_resources(s, baseline)
                s.command(PROMPT, CONFIRM, b'step=2 after=1 file.read /demo/design-note pending')
                ok = s.command(b'yes', HUGINN, DESIGN)
                assert ok.index(b'/bin/ls exited with status 0') < ok.index(DESIGN)
                trace = s.command(b'$s plan', HUGINN, b'demo.list pages=auto complete')
                assert b'design-note complete' in trace and DESIGN not in trace
                same_resources(s, baseline)
                s.command(b'$h plan read /demo/release-note then read /demo/missing then list demo files'
                          b' then read /demo/design-note', CONFIRM, b'step=4 after=3')
                failed = s.command(b'yes', HUGINN, b'stage=open')
                assert RELEASE in failed and DESIGN not in failed and failed.count(b' skipped') == 2
                s.command(b'$s result', HUGINN, b'outcome=failed stage=open')
                final = tasks(s)
                assert final['denied'] == initial['denied'] + 1
                assert final['started'] == final['finished'] == initial['started'] + 1
                same_resources(s, baseline)
                s.command(b'exit', b'\nconfirm> ')
                s.command(b'yes', b'OriginOS shutdown')
                if s.process.wait(timeout=12):
                    raise RuntimeError('unclean shutdown')
            finally:
                (BUILD / 'plan-probe.serial.log').write_bytes(s.serial)
        (BUILD / 'plan-probe.json').write_text(json.dumps(dict(
            baseline=baseline, initial=initial, final=final, passed=[
                'reject invalid path and unsupported action', 'cancel preserves budget',
                'kernel denial skips read', 'ordered success', 'trace without replay',
                'missing file skips remaining steps', 'resource recovery']), indent=2))
        print('PASS plan preview, admission, cancellation, execution, dependency stops and trace')


if __name__ == '__main__':
    main()
