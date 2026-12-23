#!/usr/bin/env python3
"""Verify prediction and fallback in a guest with no host relay."""
import json
from pathlib import Path
import select
import shutil
import socket
import struct
import tempfile

from huginn_fault_probe import CONSENT, expect, same_resources, send_frame, status
from resilience_probe import BUILD, HUGINN, guest


def check_relay(root, disk):
    path = root / 'semantic.sock'
    with socket.socket(socket.AF_UNIX) as listener:
        listener.settimeout(10)
        listener.bind(str(path))
        listener.listen(1)
        with guest(disk, root / 'relay', path) as session, listener.accept()[0] as conn:
            conn.settimeout(10)
            session.wait(HUGINN, 60)
            session.command(b'$s model', HUGINN, b'Local model off approved=0')
            session.command(b'$s model on', HUGINN, b'Local model on')
            session.command(b'$h find the desgin note', b'\nconfirm> ', b'read /demo/design-note')
            session.command(b'yes', HUGINN, b'Huginn dispatches local tasks')
            session.command(b'$s find the release note', HUGINN, b'Unsupported command')
            session.command(b'$h recover plan', CONSENT)
            session.command(b'no', HUGINN, b'Host request cancelled')
            if select.select([conn], [], [], 0.2)[0]:
                raise RuntimeError('unexpected relay traffic before approval')
            plan = b'{"plan":{"action":"file.read","args":{"path":"/demo/release-note"}}}'
            with conn.makefile('rwb', buffering=0) as stream:
                expect(send_frame(session, stream, b'$h recover plan',
                                  {'mode': 'hugr', 'prompt': 'recover plan'},
                                  struct.pack('!BBI', 1, 2, len(plan)) + plan),
                       b'OriginOS Huginn MVP release')
            if select.select([conn], [], [], 0.2)[0]:
                raise RuntimeError('duplicate relay traffic')
            session.command(b'exit', b'\nconfirm> ')
            session.command(b'yes', b'OriginOS shutdown')
            if session.process.wait(timeout=12):
                raise RuntimeError('unclean shutdown')
            (BUILD / 'semantic-relay.serial.log').write_bytes(session.serial)
            print('PASS guest routing: zero frames before consent, one approved fallback')


def main():
    cases = [
        ('$h 帮我看看发布说明', b'read /demo/release-note', b'OriginOS Huginn MVP release'),
        ('$h FIND the desgin note', b'read /demo/design-note', b'Huginn dispatches local tasks'),
        ('$h list the demo files', b'list /demo', b'/bin/ls exited with status 0'),
        ('$s 看看系统状态吧', b'system status', b'free pages'),
        ('$s 任务统计呢', b'task stats', b'next page limit'),
    ]
    rejected = ['$h show notes please', '$h 发布说明还是设计说明', '$s 不要看看系统状态',
                '$h show system status', '$s show design notes', '$h run a game']
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        disk = root / 'semantic.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'logs') as session:
            session.wait(HUGINN, 60)
            baseline = status(session)
            session.command(b'$s model', HUGINN, b'Local model off')
            session.command(b'$s model on', HUGINN, b'Local model on')
            for prompt, preview, result in cases:
                session.command(prompt.encode(), b'\nconfirm> ', b'Preview: ' + preview)
                session.command(b'yes', HUGINN, result)
                same_resources(session, baseline)
            session.command(cases[0][0].encode(), b'\nconfirm> ', cases[0][1])
            response = session.command(b'no', HUGINN, b'Operation cancelled')
            assert cases[0][2] not in response
            for prompt in rejected:
                session.command(prompt.encode(), HUGINN, b'Unsupported command')
            session.command(b'$o find the design note', HUGINN, b'Cloud generation is unavailable')
            session.command(b'$h show the release note', HUGINN, cases[0][2])
            counts = f'approved={len(cases)} skipped={len(rejected)} cancelled=1'
            session.command(b'$s model', HUGINN, counts.encode())
            session.command(b'$s model off', HUGINN, b'Local model off')
            session.command(cases[0][0].encode(), HUGINN, b'Unsupported command')
            same_resources(session, baseline)
            session.command(b'exit', b'\nconfirm> ')
            session.command(b'yes', b'OriginOS shutdown')
            if session.process.wait(timeout=12):
                raise RuntimeError('unclean shutdown')
            (BUILD / 'semantic-probe.serial.log').write_bytes(session.serial)
        check_relay(root, disk)
        (BUILD / 'semantic-probe.json').write_text(json.dumps(dict(
                baseline=baseline, confirmed_relay_frames=1, counts=counts, prompts=[c[0] for c in cases],
                rejected=rejected), ensure_ascii=False, indent=2), encoding='utf-8')
        print('PASS offline guest model:', counts)


if __name__ == '__main__':
    main()
