#!/usr/bin/env python3
"""Check concurrent plan groups in a disposable guest and its live projection."""
import json
import os
from pathlib import Path
import re
import shutil
import tempfile
from unittest.mock import patch

from huginn_fault_probe import same_resources, status
from plan_probe import CONFIRM, DESIGN, RELEASE
from resilience_probe import BUILD, HUGINN, SHELL, guest
from task_probe import tasks

PAIR = b'$h plan list demo files & read /demo/design-note then read /demo/release-note'
ADMITTED = rb'Plan workers admitted: (\d+) (\d+)'


def check(s, view):
    s.wait(HUGINN, 60)
    before = status(s)
    initial = tasks(s)

    def run(command, approve=True):
        s.command(command, CONFIRM)
        reply = s.command(b'yes' if approve else b'no', HUGINN)
        same_resources(s, before)
        state = json.loads(view.read_bytes())
        assert state['phase'] == 'ended'
        return reply, state['steps']

    cancelled, steps = run(PAIR, False)
    assert not re.search(ADMITTED, cancelled) and all(x['state'] == 'cancelled' for x in steps)
    s.command(b'$s model on', HUGINN)
    reply, group = run('$h 帮我看看演示目录，同时看看设计说明，然后看看发布说明'.encode())
    ids = re.search(ADMITTED, reply).groups()
    assert ids[0] != ids[1] and [r['pid'] for r in group[:2]] == [n.decode() for n in ids]
    assert [r['after'] for r in group] == [0, 0, 2]
    assert all(r['state'] == 'complete' for r in group)
    assert reply.index(b'design-note running') < reply.index(b'\n.\n..\n') < reply.index(DESIGN)
    assert reply.index(DESIGN) < reply.index(b'design-note complete') < reply.index(RELEASE)
    assert group[1]['bytes'] == 49 and group[2]['bytes'] == 29
    s.command(b'$s plan', HUGINN, b'step=3 after=2')
    assert json.loads(view.read_bytes())['steps'] == group
    admitted = tasks(s)
    assert admitted['started'] == admitted['finished'] == initial['started'] + 2
    assert admitted['class'] == 4
    s.command(b'$s workers 1', HUGINN, b'Plan workers: 1')
    reply, serial = run(PAIR)
    assert b'serial fallback' in reply and DESIGN in reply and RELEASE in reply
    assert all(row['serial'] for row in serial[:2]) and not re.search(ADMITTED, reply)
    s.command(b'$s workers auto', HUGINN)
    s.command(b'$s budget 1', HUGINN)
    reply, limited = run(PAIR)
    assert b'budget denied' in reply and DESIGN in reply and RELEASE not in reply
    assert [r['state'] for r in limited] == ['stopped', 'complete', 'skipped']
    s.command(b'$s result', HUGINN, b'outcome=failed stage=fork')
    reply, failed = run(b'$h plan read /demo/missing & read /demo/design-note then list demo files')
    assert failed[0]['stage'] == 'open' and DESIGN in reply and failed[2]['state'] == 'skipped'
    s.command(b'$s result', HUGINN, b'outcome=failed stage=open')
    s.command(b'$s debug shell', SHELL)
    for c in (b'a', b'b'):
        for _ in range(8):
            s.command(b'append /demo/' + c + b' ' + c * 59, SHELL)
    s.command(b'exit', HUGINN)
    start = tasks(s)
    for _ in range(8):
        reply, steps = run(b'$h plan read /demo/a & read /demo/b then read /demo/b & read /demo/a')
        assert len(re.findall(ADMITTED, reply)) == 2 and all(x['state'] == 'complete' for x in steps)
        assert [x['after'] for x in steps] == [0, 0, 2, 2]
        assert all(x['bytes'] > 256 for x in steps)
        assert re.findall(rb'([ab])\1{58}', reply) == [b'a']*8 + [b'b']*16 + [b'a']*8
    final = tasks(s)
    assert final['started'] == final['finished'] == start['started'] + 32
    for key in ('rejected_read', 'rejected_write', 'rejected_wait'):
        assert final[key] == initial[key]
    s.command(b'exit', CONFIRM)
    s.command(b'yes', b'OriginOS shutdown')
    assert s.process.wait(timeout=12) == 0
    return dict(baseline=before, pair=group, limited=limited, failed=failed, pressure_rounds=8,
                pressure_start=start, final=final)


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'parallel.img'
        view = root / 'plan.json'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with patch.dict(os.environ, ORIGIN_PLAN_VIEW=str(view)), guest(disk, root / 'logs') as s:
            try:
                report = check(s, view)
            finally:
                (BUILD / 'parallel-probe.serial.log').write_bytes(s.serial)
    (BUILD / 'parallel-probe.json').write_text(json.dumps(report, indent=2))
    print('PASS parallel workers, ordered pipes, barriers, fallback, resource recovery and view')


if __name__ == '__main__':
    main()
