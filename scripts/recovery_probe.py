#!/usr/bin/env python3
"""Run recovery and rollback on an isolated disk without a relay."""
import json
import os
from pathlib import Path
import shutil
import tempfile
from unittest.mock import patch

from huginn_fault_probe import same_resources, status
from plan_probe import CONFIRM, DESIGN, RELEASE
from resilience_probe import BUILD, HUGINN, guest
from task_probe import tasks


def probe(s, view):
    s.wait(HUGINN, 60)
    baseline = status(s)

    def snapshot():
        return json.loads(view.read_bytes())

    def run(command, approve=True):
        s.command(command, CONFIRM)
        response = s.command(b'yes' if approve else b'no', HUGINN)
        same_resources(s, baseline)
        return response

    s.command(b'$s plan retry', HUGINN, b'No failed plan')
    initial = tasks(s)
    first = run(b'$h plan list demo files & read /demo/missing then read /demo/release-note')
    assert b'stage=open' in first and RELEASE not in first
    failure = snapshot()
    assert [x['state'] for x in failure['steps']] == ['complete', 'stopped', 'skipped']
    after = tasks(s)
    assert after['started'] == after['finished'] == initial['started'] + 2
    for bad in (b'0 /demo/x', b'1 /demo/x', b'3 /demo/x', b'2 /demo/../x', b'2 /etc/x', b'2 /demo/x then shutdown'):
        s.command(b'$s plan fix ' + bad, HUGINN, b'Fix requires')
    fix = b'$s plan fix 2 /demo/design-note'
    run(fix, False)
    assert snapshot() == failure
    s.command(b'$s plan rollback', HUGINN, b'No recovery checkpoint')
    repaired = run(fix)
    assert DESIGN in repaired and RELEASE in repaired and b'demo.list' not in repaired
    success = snapshot()
    assert success['steps'][0]['retained'] and all(x['state'] == 'complete' for x in success['steps'])
    assert tasks(s)['started'] == after['started']
    s.command(b'$s plan retry', HUGINN, b'No failed plan')
    run(b'$s plan rollback', False)
    assert snapshot() == success
    restored = run(b'$s plan rollback')
    assert b'/demo/missing stopped' in restored and DESIGN not in restored and RELEASE not in restored
    assert snapshot() == failure
    s.command(b'$s result', HUGINN, b'outcome=failed stage=open')
    s.command(b'$s plan rollback', HUGINN, b'No recovery checkpoint')

    # Correct twice, including a failed replacement. A cancelled third edit
    # must not overwrite either the active path or the undo checkpoint.
    run(b'$s plan fix 2 /demo/missing-again')
    run(fix, False)
    s.command(b'$s plan', HUGINN, b'/demo/missing-again stopped')
    run(b'$s plan rollback')
    assert snapshot() == failure
    run(b'$s plan fix 2 /demo/missing-again')
    run(fix)
    run(b'$s plan rollback')
    s.command(b'$s plan', HUGINN, b'/demo/missing-again stopped')
    assert b'stage=open' in run(b'$s plan retry')

    # The successful sibling is step two here. Reuse it while retrying the
    # failed listing under a fresh one-shot limit, then resume the next group.
    s.command(b'$s budget 1', HUGINN)
    limited = run(b'$h plan list demo files & read /demo/design-note then read /demo/release-note')
    assert b'budget denied' in limited and DESIGN in limited and RELEASE not in limited
    s.command(b'$s budget 64', HUGINN)
    run(b'$s plan retry', False)
    preview = s.command(b'$s plan retry', CONFIRM, b'pages=64 pending')
    assert b'design-note complete' in preview
    assert snapshot()['steps'][1]['retained']
    reply = s.command(b'yes', HUGINN, b'/bin/ls exited with status 0')
    assert DESIGN not in reply and RELEASE in reply
    final = tasks(s)
    assert final['started'] == final['finished'] == after['started'] + 1
    assert final['denied'] == after['denied'] + 1
    run(b'$s plan rollback')
    assert b'pages=auto pending' in s.command(b'$s plan retry', CONFIRM)
    s.command(b'no', HUGINN)
    run(b'$h plan list demo files then read /demo/design-note', False)
    s.command(b'$s plan retry', HUGINN, b'No failed plan')
    s.command(b'$s plan rollback', HUGINN, b'No recovery checkpoint')
    # Two failed siblings must remain independent, even when repaired one at a time.
    run(b'$h plan read /demo/none & read /demo/other then list demo files')
    half = run(b'$s plan fix 1 /demo/design-note')
    assert DESIGN in half and b'stage=open' in half
    assert [row['state'] for row in snapshot()['steps']] == ['complete', 'stopped', 'skipped']
    full = run(b'$s plan fix 2 /demo/release-note')
    assert DESIGN not in full and RELEASE in full and b'/bin/ls exited with status 0' in full
    run(b'$s plan rollback')
    s.command(b'$s plan', HUGINN, b'/demo/other stopped')
    end = tasks(s)
    assert end['started'] == end['finished'] == final['started'] + 5
    same_resources(s, baseline)
    s.command(b'exit', CONFIRM)
    s.command(b'yes', b'OriginOS shutdown')
    assert s.process.wait(timeout=12) == 0
    return dict(baseline=baseline, failure=failure, repaired=success, before=initial, after=final, end=end)


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk, view = root / 'recovery.img', root / 'plan.json'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with patch.dict(os.environ, ORIGIN_PLAN_VIEW=str(view)), guest(disk, root / 'logs') as s:
            try:
                report = probe(s, view)
            finally:
                (BUILD / 'recovery-probe.serial.log').write_bytes(s.serial)
    (BUILD / 'recovery-probe.json').write_text(json.dumps(report, indent=2))
    print('PASS correction, selective resume, undo, permissions, budgets, snapshots and resources')


if __name__ == '__main__':
    main()
