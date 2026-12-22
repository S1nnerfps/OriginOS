#!/usr/bin/env python3
"""Capture the guest RAMFB and test keyboard focus through the normal run entry."""
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import socket
import subprocess
import struct
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / 'build'
PROMPT = b'\nhuginn> '


def qmp_call(stream, command, **arguments):
    stream.write(json.dumps({'execute': command, 'arguments': arguments}).encode() + b'\n')
    while True:
        reply = json.loads(stream.readline())
        if 'event' in reply:
            continue
        if 'return' not in reply:
            raise RuntimeError(f'{command}: {reply}')
        return reply['return']


def capture(qmp, name, expected):
    path = BUILD / f'huginn-display-{name}.ppm'
    deadline = time.monotonic() + 4
    while True:
        qmp_call(qmp, 'screendump', filename=str(path))
        magic, extent, depth, pixels = path.read_bytes().split(b'\n', 3)
        if (magic, extent, depth) != (b'P6', b'480 320', b'255') or len(pixels) != 480 * 320 * 3:
            raise RuntimeError(f'unexpected RAMFB screenshot format: {magic!r}, {extent!r}, {depth!r}')
        observed = {}
        for x, y in expected:
            offset = (y * 480 + x) * 3
            observed[x, y] = pixels[offset:offset + 3].hex()
        if observed == expected:
            return {'file': path.name, 'pixels': {f'{x},{y}': rgb for (x, y), rgb in observed.items()}}
        if time.monotonic() >= deadline:
            raise RuntimeError(f'{name}: pixel mismatch, expected {expected}, got {observed}')
        time.sleep(.05)


def calculator_draft(guest, wait, serial, relay, request, consent, expected, reply):
    offset = len(serial)
    guest.stdin.write(request + b'\n')
    preview = wait(b'\nrelay consent> ', offset)
    if PROMPT in preview:
        raise RuntimeError(f'unexpected prompt during relay consent: {preview!r}')
    offset = len(serial)
    guest.stdin.write(consent + b'\n')
    header = relay.read(6)
    if len(header) != 6:
        raise RuntimeError(f'truncated relay header: {header!r}')
    version, kind, size = struct.unpack('!BBI', header)
    if (version, kind) != (1, 1) or not 0 < size <= 1536:
        raise RuntimeError(f'invalid relay request header: {header!r}')
    payload = json.loads(relay.read(size))
    if payload != expected:
        raise RuntimeError(f'unexpected relay request: {payload!r}')
    data = json.dumps(reply).encode()
    relay.write(struct.pack('!BBI', 1, 2, len(data)) + data)
    relay.flush()
    return wait(PROMPT, offset)


def probe(temp, serial, report):
    disk = temp / 'disk.img'
    qmp_path = temp / 'qmp.sock'
    relay_path = temp / 'relay.sock'
    shutil.copyfile(BUILD / 'rootfs-base.img', disk)
    env = dict(os.environ, ORIGIN_DISK=str(disk), ORIGIN_DISPLAY='1', ORIGIN_DISPLAY_BACKEND='none',
               ORIGIN_QMP_SOCKET=str(qmp_path), ORIGIN_RELAY_SOCKET=str(relay_path))
    with socket.socket(socket.AF_UNIX) as listener:
        listener.settimeout(10)
        listener.bind(str(relay_path))
        listener.listen(1)
        run_guest(env, listener, qmp_path, serial, report)


def run_guest(env, listener, qmp_path, serial, report):
    guest = subprocess.Popen(['bash', 'scripts/run.sh'], cwd=ROOT, env=env, stdin=subprocess.PIPE,
                             stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0)
    try:
        with listener.accept()[0] as connection, selectors.DefaultSelector() as selector:
            connection.settimeout(10)
            selector.register(guest.stdout, selectors.EVENT_READ)

            def wait(marker, offset=0):
                deadline = time.monotonic() + 20
                while marker not in serial[offset:]:
                    if time.monotonic() >= deadline:
                        raise TimeoutError(f'timeout waiting for {marker!r}')
                    for key, _ in selector.select(.1):
                        data = os.read(key.fd, 65536)
                        if not data:
                            raise RuntimeError(f'guest exited before {marker!r}')
                        serial.extend(data)
                        if b'FAIL:' in serial or b'KERNEL TRAP' in serial:
                            raise RuntimeError('guest kernel reported a failure')
                return bytes(serial[offset:]).replace(b'\r', b'')

            def send(data, marker):
                offset = len(serial)
                guest.stdin.write(data)
                return wait(marker, offset)

            def resources():
                response = send(b'$s status\n', PROMPT)
                pages = re.search(rb'(\d+) free pages / (\d+) total', response)
                counts = re.search(rb'processes=(\d+) file_objects=(\d+) file_refs=(\d+) pipes=(\d+)', response)
                if not pages or not counts:
                    raise RuntimeError(f'missing resource counts: {response!r}')
                return [int(n) for n in pages.groups() + counts.groups()]

            wait(PROMPT)
            if b'Huginn display: RAMFB 480x320 ready' not in serial:
                raise RuntimeError('RAMFB did not initialize')
            baseline = resources()
            if baseline[2:] != [2, 0, 0, 0]:
                raise RuntimeError(f'invalid Huginn resource baseline: {baseline}')
            with socket.socket(socket.AF_UNIX) as sock:
                sock.settimeout(6)
                sock.connect(str(qmp_path))
                with sock.makefile('rwb', buffering=0) as qmp:
                    if 'QMP' not in json.loads(qmp.readline()):
                        raise RuntimeError('missing QMP greeting')
                    qmp_call(qmp, 'qmp_capabilities')
                    first = send(b'$s display\n', b'Display theme: dark')
                    if b'Display focus: Light' not in first or PROMPT in first:
                        raise RuntimeError(f'display did not acquire focus: {first!r}')
                    report['frames']['first'] = capture(qmp, 'first', {
                        (0, 0): '0c1118', (64, 170): '9bdfc9', (188, 170): '394e5a',
                    })
                    moved = send(b'\t', b'Display theme: dark')
                    if b'Display focus: Dark' not in moved or PROMPT in moved:
                        raise RuntimeError(f'Tab was not routed to the active display: {moved!r}')
                    report['frames']['tab'] = capture(qmp, 'tab', {
                        (64, 170): '394e5a', (188, 170): '9bdfc9',
                    })
                    send(b'\t', b'Display theme: dark')
                    returned = send(b'\n', PROMPT)
                    if b'/bin/display exited with status 0' not in returned:
                        raise RuntimeError(f'Enter on Exit did not return to Huginn: {returned!r}')
                    report['frames']['idle'] = capture(qmp, 'idle', {
                        (0, 0): '0c1118', (188, 170): '0c1118',
                    })
                    send(b'$s display\n', b'Display theme: dark')
                    send(b'\n', b'Display theme: light')
                    report['frames']['light'] = capture(qmp, 'light', {
                        (0, 0): 'eaf0ed', (64, 170): '176451', (188, 170): 'b5c7c7',
                    })
                    if b'/bin/display exited with status 0' not in send(b'q', PROMPT):
                        raise RuntimeError('q did not return to Huginn')
                    with connection.makefile('rwb') as relay:
                        def draft(request, expected, reply):
                            return calculator_draft(guest, wait, serial, relay, request, b'yes',
                                                    expected, reply)

                        check_calculator(qmp, send, draft, report)
            after = resources()
            report['resources'] = {'before': baseline, 'after': after}
            if baseline != after:
                raise RuntimeError(f'display session resource leak: {baseline} -> {after}')
            send(b'$s shutdown\n', b'\nconfirm> ')
            send(b'yes\n', b'OriginOS shutdown')
            report['qemu_exit_code'] = guest.wait(timeout=10)
            if report['qemu_exit_code'] != 0:
                raise RuntimeError('guest shutdown failed')
    finally:
        if guest.poll() is None:
            guest.kill()
            guest.wait(timeout=10)


def check_calculator(qmp, send, draft, report):
    def expect(response, marker):
        if marker not in response:
            raise RuntimeError(f'expected {marker!r}, got {response!r}')

    expect(send(b'$s open draft\n', PROMPT), b'DEYFTH No window draft')
    expect(send(b'$s remember tools theme light\n', PROMPT), b'Window preference saved')
    calculator = {'window': {'kind': 'calculator'}}
    request = {'mode': 'othr', 'prompt': 'draft a calculator window'}
    wrong_mode = {'mode': 'hugr', 'prompt': 'draft a calculator window'}
    expect(draft(b'$h draft a calculator window', wrong_mode, calculator), b'DUMBR Invalid host proxy reply')
    expect(send(b'$s open draft\n', PROMPT), b'DEYFTH No window draft')
    # A plain generation request accepts a typed draft and applies the locally
    # remembered theme, even though the outbound request has no preferences.
    expect(draft(b'$o draft a calculator window', request, calculator), b'Calculator draft (light)')
    report['frames']['draft-idle'] = capture(qmp, 'draft-idle', {
        (0, 0): '0c1118', (64, 118): '0c1118',
    })
    opened = send(b'$s open draft\n', b'Calculator value: 0\n')
    expect(opened, b'Calculator active (light)')
    expect(opened, b'Calculator focus: 0')
    if PROMPT in opened:
        raise RuntimeError(f'calculator did not take TTY focus: {opened!r}')
    report['frames']['calculator'] = capture(qmp, 'calculator', {
        (0, 0): 'eaf0ed', (64, 118): '176451', (154, 118): 'b5c7c7',
    })
    expect(send(b'\t', b'Calculator value: 0\n'), b'Calculator focus: 1')
    report['frames']['calculator-tab'] = capture(qmp, 'calculator-tab', {
        (64, 118): 'b5c7c7', (154, 118): '176451',
    })
    send(b'\n', b'Calculator value: 1\n')
    send(b'2+3=', b'Calculator value: 15\n')
    report['frames']['calculator-result'] = capture(qmp, 'calculator-result', {
        (80, 77): 'e6eeea', (98, 74): '182c30', (154, 118): '176451',
    })
    send(b'/0=', b'Calculator value: ERROR\n')
    send(b'c', b'Calculator value: 0\n')
    expect(send(b'q', PROMPT), b'/bin/display exited with status 0')
    explicit = {'mode': 'othr', 'prompt': 'Explicit window style: theme=dark; draft a calculator window'}
    expect(draft(b'$o window theme=dark -- draft a calculator window', explicit, calculator),
           b'Calculator draft (dark)')
    expect(send(b'$s open draft\n', b'Calculator value: 0\n'), b'Calculator active (dark)')
    report['frames']['calculator-dark'] = capture(qmp, 'calculator-dark', {
        (0, 0): '0c1118', (64, 118): '9bdfc9',
    })
    expect(send(b'q', PROMPT), b'/bin/display exited with status 0')
    invalid = {'window': {'kind': 'calculator', 'theme': 'light'}}
    expect(draft(b'$o draft a calculator window', request, invalid), b'DUMBR Invalid host proxy reply')
    expect(send(b'$s open draft\n', b'Calculator value: 0\n'), b'Calculator active (dark)')
    expect(send(b'q', PROMPT), b'/bin/display exited with status 0')
    # Start with empty quotes, insert "cl", move before the l, then finish "calc2".
    # Verify the stored name as well as the terminal echo.
    edited = send(b'$s rename it to ""\x1b[Dcl\x1b[Da\x1b[Cc2\n', PROMPT)
    expect(edited, b'Calculator draft renamed to "calc2".')
    expect(send(b'$s open calc2\n', b'Calculator value: 0\n'), b'Calculator active (dark)')
    expect(send(b'q', PROMPT), b'/bin/display exited with status 0')
    report['edited_title'] = 'calc2'
    report['calculator'] = {'result': 15, 'plain_generation': True,
                            'themes': ['remembered light', 'explicit dark'],
                            'invalid_reply_rejected': True, 'focus_returned': True}


def main():
    serial = bytearray()
    report = {'passed': False, 'frames': {}}
    for field, artifact in (('kernel_sha256', 'kernel.elf'), ('rootfs_sha256', 'rootfs-base.img')):
        report[field] = hashlib.sha256((BUILD / artifact).read_bytes()).hexdigest()
    try:
        with tempfile.TemporaryDirectory(prefix='origin-display-') as directory:
            probe(Path(directory), serial, report)
        report['passed'] = True
        print('PASS Huginn QEMU display: RAMFB pixels, consent and calculator controls, focus and resources restored')
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (BUILD / 'huginn-display-guest.log').write_bytes(serial)
        (BUILD / 'huginn-display.json').write_text(json.dumps(report, indent=2) + '\n')


if __name__ == '__main__':
    main()
