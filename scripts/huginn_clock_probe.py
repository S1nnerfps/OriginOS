#!/usr/bin/env python3
"""Offline QEMU test of the same clock planner used in online sessions."""
import json
import os
from pathlib import Path
import re
import selectors
import shutil
import signal
import subprocess
import tempfile
import time
from urllib.request import build_opener, ProxyHandler

from huginn_fault_probe import status
from huginn_interactive_probe import ask, require
from resilience_probe import BUILD, HUGINN, ROOT, Session, digest


def browser_check(session, node, url):
    with subprocess.Popen([node, 'scripts/manual_clock_test.js', url, '--guest-check'],
                          cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE) as browser:
        try:
            with selectors.DefaultSelector() as selector:
                selector.register(browser.stdout, selectors.EVENT_READ)
                for state in (b'tick-confirmed', b'paused', b'restored'):
                    require(selector.select(25) and browser.stdout.readline().strip() == state,
                            f'browser did not reach {state!r}')
                    if state == b'paused':
                        time.sleep(4.2)
                    reply = ask(session, b'is it updating in real time?')
                    expected = b'not confirmed' if state == b'paused' else b'reported consecutive ticks'
                    require(b'Desk' in reply and expected in reply, repr(reply))
                    browser.stdin.write(b'continue\n')
                    browser.stdin.flush()
            output, _ = browser.communicate(timeout=55)
            require(browser.returncode == 0, 'browser check failed')
        finally:
            if browser.poll() is None:
                browser.kill()
    time.sleep(4.2)
    reply = ask(session, b'is it updating in real time?')
    require(b'not confirmed' in reply, 'expired clock evidence was reused')
    return dict(json.loads(output), guest_confirmed=True, expired=True, guest_pause_and_resume=True)


def probe(session, report):
    startup = session.wait(HUGINN, 60)
    url = re.search(rb'OriginOS display: (http://127\.0\.0\.1:\d+/[\w-]+/)', startup)
    require(url and b'Offline relay:' in startup, 'missing offline display')
    url = url[1].decode()
    opener = build_opener(ProxyHandler({}))

    def draft():
        with opener.open(url + 'draft.json', timeout=5) as response:
            return json.load(response)

    baseline = status(session)
    session.command(b'$o draw a dynamic clock window', b'\nrelay consent> ')
    session.command(b'no', HUGINN, b'Host request cancelled.')
    require(draft() is None, 'cancelled request created a window')
    reply = ask(session, b'plot CPU usage')
    require(b'no live data feed' in reply and b'No window created' in reply and draft() is None, repr(reply))
    report['rejected_before_first_window'] = True
    reply = ask(session, b'draw a dynamic clock window')
    require(b'Local Clock' in reply and b'browser' in reply and b'published' in reply, repr(reply))
    clock = draft()
    require(clock['clock'] == {'source': 'browser-local', 'face': 'analog-digital', 'tick_ms': 1000}
            and not clock['actions'] and not clock['inputs'], 'expected a clock, not a numeric form')
    report['clock'] = clock
    session.command(b'$s rename it to "Desk"', HUGINN, b'Window draft renamed to "Desk".')
    session.command(b'$s open Desk', HUGINN, b'Window "Desk" published')
    current = draft()
    require(current == {**clock, 'title': 'Desk'}, 'rename reset time source or revision')
    limits = {
        b'make a live CPU monitor window': b'no live data feed',
        b'plot CPU usage': b'no live data feed',
        b'a clock with an alarm': b'no live timer or alarm',
        b'make it refresh on its own': b'no live source',
        b'is the memory monitor running?': b'no live data feed',
        b'draw a clock that updates every minute': b'no live clock matching',
        b'make it update by itself': b'no live source',
        b'is it showing the time in Tokyo?': b'no live clock matching',
        'draw a clock 带闹钟'.encode(): b'no live timer or alarm',
        '实时CPU使用率'.encode(): b'no live data feed',
        '生成一个动态曲线窗口'.encode(): b'no live source',
    }
    for prompt, expected in limits.items():
        reply = ask(session, prompt)
        require(expected in reply and b'DEYFTH' in reply and b'unchanged' in reply and draft() == current, repr(reply))
    report['rejected_without_replacement'] = len(limits)
    reply = ask(session, b'is it updating in real time?')
    require(b'Desk' in reply and b'browser local time' in reply and b'not confirmed' in reply
            and draft() == current, repr(reply))
    report['unconfirmed_before_display'] = True
    report['browser'] = None
    if node := os.getenv('ORIGIN_CLOCK_NODE'):
        report['browser'] = browser_check(session, node, url)
    reply = ask(session, b'draft a calculator window')
    require(b'Calculator draft' in reply and draft() is None, repr(reply))
    reply = ask(session, b'is it updating in real time?')
    require(b'no live' in reply and b'Calculator' in reply, repr(reply))
    reply = ask(session, '画一个动态时钟窗口'.encode())
    second = draft()
    require(b'published' in reply and second['clock'] == clock['clock']
            and second['revision'] > clock['revision'], repr(reply))
    reply = ask(session, '它在实时更新吗？'.encode())
    require(b'not confirmed' in reply, repr(reply))
    report['chinese_clock_and_status'] = True
    require(status(session) == baseline, 'guest resource change')
    report['resources'] = baseline
    session.command(b'exit', b'\nconfirm> ')
    session.command(b'yes', b'OriginOS shutdown')
    require(session.process.wait(timeout=12) == 0, 'shutdown failed')


def persistent_disk_digest():
    # verify.sh deliberately skips initializing a user's disk on a fresh checkout.
    disk = BUILD / 'originfs.img'
    return digest(disk) if disk.exists() else None


def main():
    initial = persistent_disk_digest()
    report = {'passed': False, 'kernel_sha256': digest(BUILD / 'kernel.elf'),
              'rootfs_sha256': digest(BUILD / 'rootfs-base.img')}
    try:
        with tempfile.TemporaryDirectory(prefix='origin-clock-') as directory:
            test = Path(directory) / 'test.img'
            shutil.copyfile(BUILD / 'rootfs-base.img', test)
            with subprocess.Popen(['bash', 'scripts/manual.sh', str(test), 'offline', '0', '0', '-'],
                                  cwd=ROOT, start_new_session=True, stdin=subprocess.PIPE,
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0) as process:
                session = Session(process)
                try:
                    probe(session, report)
                finally:
                    if process.poll() is None:
                        os.killpg(process.pid, signal.SIGTERM)
                        process.wait(timeout=12)
                    session.selector.close()
                    (BUILD / 'huginn-clock.serial.log').write_bytes(session.serial)
        require(initial == persistent_disk_digest(), 'main disk changed')
        report['passed'] = True
    finally:
        (BUILD / 'huginn-clock.json').write_text(json.dumps(report, indent=2) + '\n')
    print('PASS offline clock, cancellation, rename, unsupported live request, references and replacement')


if __name__ == '__main__':
    main()
