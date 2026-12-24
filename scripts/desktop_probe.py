#!/usr/bin/env python3
"""Exercise the guest desktop with RAMFB, UART and QMP only. No relay."""
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile

from huginn_display_probe import capture, qmp_call
from huginn_fault_probe import same_resources, status
from manual_services import png
from resilience_probe import BUILD, HUGINN, ROOT, Session, guest

DARK = '0c1118'
FOCUS = '9bdfc9'
EDGE = '394e5a'
ENTRY = b'Desktop focus=plan x=14 y=48 value=0 dark\n'


def probe(s, qmp, frames):
    def frame(name, expected):
        result = capture(qmp, 'desktop-' + name, expected)
        data = (BUILD / result['file']).read_bytes()
        (BUILD / ('desktop-' + name + '.png')).write_bytes(png(data))
        frames[name] = result
        return data

    def key(k, marker):
        s.process.stdin.write(k)
        return s.wait(marker)

    def leave():
        assert b'/bin/display exited with status 0' in key(b'q', HUGINN)
        same_resources(s, baseline)

    baseline = status(s)
    s.command(b'$s desktop', ENTRY)
    frame('empty', {(14, 48): FOCUS, (282, 64): EDGE, (28, 112): '16222c'})
    leave()
    s.command(b'$h plan list demo files & read /demo/missing then read /demo/release-note', b'confirm> ')
    s.command(b'yes', HUGINN, b'stage=open')
    s.command(b'$s desktop', ENTRY)
    frame('failure', {(28, 112): FOCUS, (102, 112): 'ff997c', (176, 112): 'adc0c9'})
    leave()
    s.command(b'$s plan fix 2 /demo/design-note', b'confirm> ')
    s.command(b'yes', HUGINN, b'Local plan ended')
    s.command(b'$s desktop', ENTRY)
    frame('plan', {(28, 112): FOCUS, (102, 112): FOCUS, (176, 112): FOCUS})
    key(b'2\t', b'focus=calc x=282 y=64 value=0 dark\n')
    frame('switch', {(14, 48): EDGE, (282, 64): FOCUS})
    key(b'6*7=', b'value=42 dark\n')
    calculated = frame('result', {(282, 64): FOCUS, (412, 109): DARK, (433, 109): 'edf5f7'})
    key(b'\x1b[C', b'focus=calc x=292 y=64 value=42 dark\n')
    key(b'\x1bOB', b'focus=calc x=292 y=80 value=42 dark\n')
    frame('bottom-right', {(292, 80): FOCUS, (475, 279): FOCUS})
    key(b'r', b'focus=calc x=282 y=64 value=42 dark\n')
    key(b'\x1b[D\x1b[D', b'focus=calc x=250 y=64 value=42 dark\n')
    frame('overlap', {(250, 64): FOCUS, (282, 64): FOCUS})
    key(b'\t', b'focus=plan x=14 y=48 value=42 dark\n')
    frame('raised', {(250, 68): '233f40', (250, 64): 'adc0c9', (282, 64): EDGE})
    key(b'm', b'focus=calc x=250 y=64 value=42 dark\n')
    frame('minimized', {(14, 48): DARK, (250, 64): FOCUS})
    key(b'\t', b'focus=plan x=14 y=48 value=42 dark\n')
    key(b'aw', b'focus=plan x=4 y=32 value=42 dark\n')
    frame('clamped', {(4, 32): FOCUS})
    key(b't', b'value=42 light\n')
    frame('light', {(4, 32): '176451', (0, 27): 'eaf0ed'})
    key(b'rt\t', b'focus=calc x=282 y=64 value=42 dark\n')
    assert calculated == frame('restored', {(282, 64): FOCUS, (14, 48): EDGE})
    leave()
    frame('idle', {(14, 48): DARK, (282, 64): DARK, (12, 6): DARK})
    s.command(b'$s result', HUGINN, b'action=display.session outcome=complete')
    s.command(b'$h plan read /demo/design-note & read /demo/release-note then list demo files then read /demo/missing',
              b'confirm> ')
    s.command(b'yes', HUGINN, b'stage=open')
    s.command(b'$s desktop', ENTRY)
    frame('four', {(28, 112): FOCUS, (196, 112): 'ff997c', (29, 213): '23333e'})
    leave()
    s.command(b'$s debug shell', b'origin$ ')
    s.command(b'display desktop RD3', b'origin$ ', b'invalid plan snapshot')
    s.command(b'exit', HUGINN)
    same_resources(s, baseline)
    s.command(b'exit', b'confirm> ')
    s.command(b'yes', b'OriginOS shutdown')
    assert s.process.wait(timeout=12) == 0


def main():
    frames = {}
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        disk, sock = root / 'desktop.img', root / 'qmp.sock'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with guest(disk, root / 'no-ramfb') as s:
            s.wait(HUGINN, 60)
            s.command(b'$s desktop', HUGINN, b'Guest display is unavailable')
            s.command(b'exit', b'confirm> ')
            s.command(b'yes', b'OriginOS shutdown')
            assert s.process.wait(timeout=12) == 0
        env = dict(os.environ, ORIGIN_DISK=str(disk), ORIGIN_DISPLAY='1', ORIGIN_DISPLAY_BACKEND='none',
                   ORIGIN_QMP_SOCKET=str(sock), ORIGIN_RELAY_SOCKET='', ORIGIN_RUN_LOG_DIR=str(root / 'logs'))
        with subprocess.Popen(['bash', 'scripts/run.sh'], cwd=ROOT, env=env, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0) as proc:
            s = Session(proc)
            try:
                s.wait(HUGINN, 60)
                with socket.socket(socket.AF_UNIX) as conn:
                    conn.settimeout(8)
                    conn.connect(str(sock))
                    with conn.makefile('rwb', buffering=0) as qmp:
                        assert 'QMP' in json.loads(qmp.readline())
                        qmp_call(qmp, 'qmp_capabilities')
                        probe(s, qmp, frames)
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    proc.wait(timeout=12)
                s.selector.close()
                (BUILD / 'desktop-probe.serial.log').write_bytes(s.serial)
    (BUILD / 'desktop-probe.json').write_text(json.dumps(frames, indent=2))
    print('PASS native desktop, offline, focus, order, geometry, calculator, restore, release:', len(frames))


if __name__ == '__main__':
    main()
