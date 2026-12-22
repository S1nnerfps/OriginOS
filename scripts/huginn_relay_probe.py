#!/usr/bin/env python3
"""Exercise the QEMU Huginn proxy offline or with three opt-in DeepSeek cases."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
BUILD = ROOT / 'build'
PROMPT = b'\nhuginn> '
SHELL = b'\norigin$ '
CONSENT = b'\nrelay consent> '

def relay_checks(command):
    command('$h show the release note', expected=b'OriginOS Huginn MVP release.')
    command('$h find the latest release note', expected=b'OriginOS Huginn MVP release.', consent='yes')
    command('$h show the note', expected=b'\nDEYFTH Which note?')
    command('$h try an out of scope file', expected=b'\nDUMBR Invalid path.', consent='yes')
    command('$h find all the sample files', expected=b'\n/bin/ls exited with status 0\n', consent='yes')
    command('$s debug shell', marker=SHELL, expected=b'OriginOS user shell')
    command('write /demo/release-note updated fixture', marker=SHELL)
    command('exit', expected=b'\n/bin/sh exited with status 0\n')
    command('$hugr find the latest release note', expected=b'\nupdated fixture\\x0A\n', consent='yes')
    command('$o draft a calculator window', expected=b'Calculator window preview ' + b'x' * 320 + b'\\x0AESC:\\x1B',
            consent='yes')
    command('$o draft something', expected=b'\nDEYFTH Which kind of window?', consent='yes')
    command('$o quota', expected=b'\nBLINDR Cloud quota exhausted.', consent='yes')
    command('$o reject', expected=b'\nDUMBR Host proxy rejected the request.', consent='yes')
    command('$o unreachable', expected=b'\nBLINDR Host proxy is unavailable.', consent='yes')
    command('$o timeout', expected=b'\nBLINDR Host proxy request timed out.', consent='yes')
    command('$o oversize', expected=b'\nDUMBR Invalid host proxy reply.', consent='yes')
    command('$o unsupported', expected=b'\nERGI No supported operation', consent='yes')
    command('$o draft a calculator window', expected=b'Calculator window preview', consent='yes')


def memory_checks(command, restarted):
    draft = '$o window draft a calculator window'
    if restarted:
        memory = command('$s memory', expected=b'Window memory active.')
        for item in (b'global theme=muted dark', b'tools theme=slate', b'tools border=thin', b'tools font=Inter'):
            if item not in memory:
                raise RuntimeError(f'restarted memory missing {item!r}: {memory!r}')
        command(draft, expected=b'theme=slate, border=', consent='yes theme')
        command('$s forget tools theme', expected=b'Window preference forgotten.')
        command(draft, expected=b'theme=muted dark, border=', consent='yes theme')
        memory = command('$s memory', expected=b'global theme=muted dark')
        if b'tools theme=' in memory:
            raise RuntimeError('forgotten preference still present')
        return

    command('$h find the latest release note', expected=b'Host request cancelled.', consent='no')
    for entry in ('global theme muted dark', 'tools theme slate', 'tools border thin', 'tools font Inter'):
        command('$s remember ' + entry, expected=b'Window preference saved.')
    offer = command(draft, expected=b'theme=slate, border=', consent='yes theme')
    if b'Saved default theme=slate (tools)' not in offer:
        raise RuntimeError('window request omitted preference provenance')
    explicit = command('$o window theme=light -- draft a calculator window', expected=b'theme=light, border=thin',
                       consent='yes border')
    if b'Saved default theme=' in explicit:
        raise RuntimeError('explicit theme failed to suppress a remembered theme')
    command(draft, expected=b'Host request cancelled.', consent='yes unlisted')
    command('$s memory pause', expected=b'Window memory paused.')
    paused = command(draft, expected=b'Calculator window preview', consent='yes')
    if b'Saved default' in paused:
        raise RuntimeError('paused memory offered a saved field')
    # With four commits slot 1 is active. Simulate an interrupted write to
    # inactive slot 0, then abruptly stop the VM with the active slot intact.
    command('$s debug shell', marker=SHELL)
    command('write /.huginn-prefs0 damaged', marker=SHELL)
    command('exit', expected=b'\n/bin/sh exited with status 0\n')


def trial_checks(command, report, rehearsal):
    command('$s remember tools theme muted dark', expected=b'Window preference saved.')
    read = command('$h Find the latest release note and show its contents.', consent='yes')
    unsupported = command('$h Create an entirely new application.', consent='yes')
    response = command('$o window Draft a calculator window.', consent='yes theme')
    # The preceding console output includes both the prompt and offered
    # preference. They must not count as words in the generated preview.
    preview = response.partition(CONSENT + b'yes theme\n')[2].lower()
    report['matches'] = {
        'planned_file': b'\nOriginOS Huginn MVP release.' in read,
        'unsupported_intent': b'\nERGI No supported operation' in unsupported,
        'window_with_preference': (
            b'calculator' in preview and b'muted dark' in preview and
            not any(preview.startswith(status) for status in (b'ergi', b'blindr', b'dumbr', b'deyfth'))
        ),
    }
    if rehearsal:
        command('$h Find the latest release note and show its contents.', consent='yes',
                expected=b'DUMBR Host proxy rejected the request.')
        command('$o an unlisted request', consent='yes', expected=b'DUMBR Host proxy rejected the request.')


def verify_guest(temp, report, serial, host_log, restarted, mode, model):
    socket = temp / ('relay-restart.sock' if restarted else 'relay.sock')
    helper = temp / 'huginn-relay'
    disk = temp / 'disk.img'
    guest_env = dict(os.environ, ORIGIN_DISK=str(disk), ORIGIN_RELAY_SOCKET=str(socket))
    guest_env.pop('DEEPSEEK_API_KEY', None)
    if not restarted:
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        subprocess.run(['go', 'build', '-o', str(helper), './cmd/huginn-relay'], cwd=ROOT, check=True,
                       env=guest_env)
    flags = {'fixture': '-fixture-socket', 'rehearsal': '-rehearsal-socket', 'live': '-live-socket'}
    proxy = subprocess.Popen([str(helper), flags[mode], str(socket), '-model', model], stdout=host_log,
                             stderr=subprocess.STDOUT, env=os.environ if mode == 'live' else guest_env)
    guest = None
    try:
        deadline = time.monotonic() + 5
        while not socket.exists():
            if proxy.poll() is not None or time.monotonic() >= deadline:
                raise RuntimeError('host proxy did not open its Unix socket')
            time.sleep(.01)
        guest = subprocess.Popen(['bash', 'scripts/run.sh'], cwd=ROOT, stdin=subprocess.PIPE,
                                 stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0,
                                 env=guest_env)
        with selectors.DefaultSelector() as selector:
            selector.register(guest.stdout, selectors.EVENT_READ)

            def wait(marker, offset):
                deadline = time.monotonic() + (35 if mode == 'live' else 20)
                while marker not in serial[offset:]:
                    if time.monotonic() >= deadline:
                        raise TimeoutError(f'timeout waiting for {marker!r}')
                    for key, _ in selector.select(.1):
                        data = os.read(key.fd, 65536)
                        if not data:
                            raise RuntimeError(f'QEMU output ended before {marker!r}')
                        serial.extend(data)
                        if b'FAIL:' in serial or b'KERNEL TRAP' in serial:
                            raise RuntimeError('guest kernel reported a failure')

            def command(text, marker=PROMPT, expected=b'', consent=None):
                offset = len(serial)
                guest.stdin.write(text.encode('ascii') + b'\n')
                if consent is not None:
                    wait(CONSENT, offset)
                    guest.stdin.write(consent.encode('ascii') + b'\n')
                wait(marker, offset)
                response = bytes(serial[offset:]).replace(b'\r', b'')
                if expected not in response:
                    raise RuntimeError(f'{text!r}: expected {expected!r}, got {response!r}')
                report['checks'].append(text)
                return response

            def status():
                response = command('$s status')
                pages = re.search(rb'(\d+) free pages / (\d+) total', response)
                counts = re.search(rb'processes=(\d+) file_objects=(\d+) file_refs=(\d+) pipes=(\d+)', response)
                if not pages or not counts:
                    raise RuntimeError(f'missing resource counts: {response!r}')
                return [int(n) for n in pages.groups() + counts.groups()]

            boot_offset = len(serial)
            wait(PROMPT, boot_offset)
            if b'Huginn relay: dedicated VirtIO console ready' not in serial[boot_offset:] or SHELL in serial[boot_offset:]:
                raise RuntimeError('guest did not boot directly to Huginn with the dedicated port')
            report['checks'].append('cold boot with dedicated VirtIO console')
            baseline = status()
            if baseline[2:] != [2, 0, 0, 0]:
                raise RuntimeError(f'invalid Huginn resource baseline: {baseline}')
            if mode == 'fixture':
                if not restarted:
                    relay_checks(command)
                memory_checks(command, restarted)
            else:
                trial_checks(command, report, mode == 'rehearsal')
            after = status()
            report['resources'] = {'before': baseline, 'after': after}
            if baseline != after:
                raise RuntimeError(f'Huginn resource leak: {baseline} -> {after}')
            if restarted or mode != 'fixture':
                command('$s debug shell', marker=SHELL)
                command('shutdown', marker=b'OriginOS shutdown')
                report['qemu_exit_code'] = guest.wait(timeout=10)
                if report['qemu_exit_code'] != 0:
                    raise RuntimeError('guest did not shut down cleanly')
            else:
                guest.kill()
                guest.wait(timeout=10)
                report['power_cut'] = True
            if proxy.wait(timeout=5) != 0:
                raise RuntimeError('host proxy did not close cleanly')
    finally:
        for process in (guest, proxy):
            if process is not None and process.poll() is None:
                process.kill()
                process.wait(timeout=10)


def verify_fixture_calls(calls):
    original = [
        'hugr find the latest release note', 'hugr try an out of scope file',
        'hugr find all the sample files', 'hugr find the latest release note',
        'othr draft a calculator window', 'othr draft something', 'othr quota', 'othr reject',
        'othr unreachable', 'othr timeout', 'othr oversize', 'othr unsupported',
        'othr draft a calculator window',
    ]
    expected = [dict(zip(('mode', 'prompt'), request.split(' ', 1))) for request in original]
    expected += [
        {'mode': 'othr', 'prompt': 'draft a calculator window', 'window_preferences': {'theme': 'slate'}},
        {'mode': 'othr', 'prompt': 'Explicit window style: theme=light; draft a calculator window',
         'window_preferences': {'border': 'thin'}},
        {'mode': 'othr', 'prompt': 'draft a calculator window'},
        {'mode': 'othr', 'prompt': 'draft a calculator window', 'window_preferences': {'theme': 'slate'}},
        {'mode': 'othr', 'prompt': 'draft a calculator window', 'window_preferences': {'theme': 'muted dark'}},
    ]
    if calls != expected:
        raise RuntimeError(f'unexpected host proxy calls: {calls!r}')


def verify_trial_calls(calls, report, mode):
    expected = ['planned_file', 'unsupported_intent', 'window_with_preference']
    if [entry.get('case') for entry in calls] != expected:
        raise RuntimeError('unexpected evaluation request sequence or call count')
    if any(entry.get('error') for entry in calls):
        raise RuntimeError('evaluation proxy reported a completion error')
    if mode == 'live' and any(not entry.get('usage', {}).get('total_tokens') for entry in calls):
        raise RuntimeError('DeepSeek did not provide Token usage for all three samples')
    if not all(report['runs'][0]['matches'].values()):
        raise RuntimeError('one or more live evaluation cases did not match')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument('--rehearse-live', action='store_true', help='run the live cases with an offline stand-in')
    modes.add_argument('--live', action='store_true', help='send up to three fixed synthetic requests to DeepSeek')
    parser.add_argument('--model', default='deepseek-flash', help='model used in live mode')
    args = parser.parse_args()
    mode = 'live' if args.live else 'rehearsal' if args.rehearse_live else 'fixture'
    if args.live and not os.environ.get('DEEPSEEK_API_KEY', '').strip():
        parser.error('--live requires DEEPSEEK_API_KEY in the WSL host environment')
    prefix = {'fixture': 'huginn-relay', 'rehearsal': 'huginn-rehearsal', 'live': 'huginn-live'}[mode]
    backend = {'fixture': 'offline fixture', 'rehearsal': 'offline rehearsal', 'live': 'deepseek'}[mode]
    report = {'passed': False, 'backend': backend, 'runs': []}
    if args.live:
        report['model'] = args.model.strip() or 'deepseek-flash'
    serial = bytearray()
    for name, artifact in (('kernel_sha256', 'kernel.elf'), ('rootfs_sha256', 'rootfs-base.img')):
        report[name] = hashlib.sha256((BUILD / artifact).read_bytes()).hexdigest()
    host_path = BUILD / (prefix + '-host.log')
    try:
        with tempfile.TemporaryDirectory(prefix='origin-relay-') as temp, host_path.open('wb') as host_log:
            for restarted in ((False, True) if mode == 'fixture' else (False,)):
                boot = {'checks': []}
                report['runs'].append(boot)
                verify_guest(Path(temp), boot, serial, host_log, restarted, mode, args.model)
        calls = [json.loads(line) for line in host_path.read_text().splitlines()]
        report['proxy_calls'] = len(calls)
        if mode == 'fixture':
            verify_fixture_calls(calls)
        else:
            report['samples'] = calls
            verify_trial_calls(calls, report, mode)
        report['passed'] = True
        print(f'PASS Huginn QEMU ({backend}): {len(calls)} proxy calls and steady-state resources')
    except Exception as error:
        report['error'] = str(error)
        raise
    finally:
        (BUILD / (prefix + '-guest.log')).write_bytes(serial)
        (BUILD / (prefix + '.json')).write_text(json.dumps(report, indent=2) + '\n')


if __name__ == '__main__':
    main()
