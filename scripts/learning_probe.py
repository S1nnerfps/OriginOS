#!/usr/bin/env python3
"""Exercise explicit correction and per-example feedback in a guest without a relay."""
import json
from pathlib import Path
import shutil
import tempfile

from huginn_fault_probe import same_resources, status
from plan_probe import CONFIRM, DESIGN, RELEASE
from resilience_probe import BUILD, HUGINN, guest


def check(s):
    s.wait(HUGINN, 60)
    before = status(s)
    thresholds = []

    def run(command, marker):
        return s.command(command.encode(), HUGINN, marker)

    def approve(command, preview, marker, yes=True):
        s.command(command.encode(), CONFIRM, preview)
        return run('yes' if yes else 'no', marker)

    def threshold(n):
        reply = run('$s model lessons', f'threshold={n}'.encode())
        assert reply.count(b'threshold=') == 1
        thresholds.append(n)

    original = '$h my little handbook'
    typo = '$h my little handbok'
    run('$s model teach release my little handbook', b'Enable with')
    run('$s model on', b'Local model on')
    run(original, b'Unsupported command')
    approve('$s 看看上次结果吧', b'last operation result', b'No operation result')
    approve('$s 支持哪些操作呢', b'list capabilities', b'file.read mode=hugr')
    run('$s model teach release my little handbook', b'Session lesson saved')
    threshold(700)
    cancelled = approve(original, b'read /demo/release-note', b'Operation cancelled', False)
    assert RELEASE not in cancelled
    threshold(1000)
    run(typo, b'Unsupported command')
    run('$s model teach design my little handbook', b'Session lesson saved')
    threshold(700)
    approve(typo, b'read /demo/design-note', DESIGN)
    threshold(650)
    approve(original, b'Matched session lesson', DESIGN)
    threshold(600)
    run('$s my little handbook', b'Unsupported command')
    run('$o my little handbook', b'Cloud generation is unavailable')
    run('$s model teach shell my little handbook', b'Lesson rejected')
    run('$s model teach tasks 不要启动任务', b'Lesson rejected')
    run('$s model teach list 看看我的样例集', b'Session lesson saved')
    response = approve('$h 看看我的样例集，然后my little handbook',
                       b'step=2 after=1 file.read /demo/design-note', DESIGN)
    assert response.index(b'/bin/ls exited with status 0') < response.index(DESIGN)
    run('$s model off', b'Local model off')
    run(original, b'Unsupported command')
    run('$s model on', b'Local model on')
    approve(original, b'Matched session lesson', DESIGN)
    run('$s model clear', b'Session lessons cleared')
    run('$s model lessons', b'No session lessons')
    run(original, b'Unsupported command')
    run('$s model teach design my little handbook', b'Session lesson saved')
    same_resources(s, before)
    run('$s restart session', b'huginn')
    run('$s model', b'Local model off')
    run('$s model lessons', b'No session lessons')
    same_resources(s, before)
    s.command(b'exit', CONFIRM)
    s.command(b'yes', b'OriginOS shutdown')
    if s.process.wait(timeout=12):
        raise RuntimeError('unclean shutdown')
    return dict(baseline=before, thresholds=thresholds, correction='release -> design',
                typo=True, chain=True, cleared=True, restart_reset=True)


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'learning.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'logs') as session:
            try:
                report = check(session)
            finally:
                (BUILD / 'learning-probe.serial.log').write_bytes(session.serial)
        (BUILD / 'learning-probe.json').write_text(json.dumps(report, indent=2))
        print('PASS session learning, correction, threshold, mode boundaries, plan and restart', report)


if __name__ == '__main__':
    main()
