#!/usr/bin/env python3
"""Opt-in DeepSeek acceptance on a fresh disk. Eight fixed requests, no retries."""
import argparse
from datetime import datetime, timezone
import json
import math
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
from urllib.request import build_opener, ProxyHandler

from huginn_fault_probe import ask, CONSENT, status
from huginn_interactive_probe import request_window, require
from resilience_probe import BUILD, ROOT, HUGINN, SHELL, Session, digest


def probe(session, report):
    startup = session.wait(HUGINN, 60)
    url = re.search(rb'OriginOS display: (http://127\.0\.0\.1:\d+/[\w-]+/)', startup)[1].decode()
    audit = Path(os.fsdecode(re.search(rb'Usage: ([^\n]+\.jsonl)', startup)[1]))
    opener = build_opener(ProxyHandler({}))
    baseline = report['before'] = status(session)

    def draft():
        with opener.open(url + 'draft.json', timeout=5) as response:
            return json.load(response)

    def events():
        return [json.loads(line) for line in audit.read_text().splitlines()]

    def call(name, command, check):
        rows = report['calls']
        require(len(rows) < 8, 'probe budget exhausted')
        reply = ask(session, command, timeout=40)
        log = events()
        require(len(log) == len(rows) + 1, 'unexpected number of remote calls')
        row = dict(log[-1], case=name, prompt=command.decode(), passed=False)
        rows.append(row)
        if not row.get('usage'):
            raise RuntimeError('DeepSeek did not report usage: ' + row.get('error', 'unknown'))
        try:
            row['passed'] = bool(check(reply)) and not row.get('error') and not row.get('draft_rejected')
        except (ValueError, KeyError, TypeError, StopIteration, IndexError, OSError) as error:
            row['check_error'] = type(error).__name__
        if not row['passed']:
            row['response'] = reply.decode(errors='replace').strip()[:300]
        print(name, row['passed'], row['elapsed_ms'], 'ms', flush=True)

    release = b'$h find the latest release note and show its contents'
    session.command(release, CONSENT)
    session.command(b'no', HUGINN, b'Host request cancelled.')
    require(not events(), 'cancelled request reached provider')
    call('file', release, lambda r: b'OriginOS Huginn MVP release.\\x0A' in r)
    call('typo', b'$h plese fnd the desgin note and display its contents',
         lambda r: b'Huginn dispatches local tasks from the terminal.\\x0A' in r)
    call('ambiguous', b'$h please get one of the notes, ask me which one first',
         lambda r: b'DEYFTH ' in r and b'\\x0A' not in r)
    call('unsupported', b'$h please play a music file',
         lambda r: b'ERGI No supported operation' in r)

    def science(reply):
        spec = draft()
        if not spec or b'published. Open the OriginOS display browser page' not in reply:
            return False
        values = {item['id']: item['default'] for item in spec['inputs']}
        actions = [a['formula'].replace(' ', '') for a in spec['actions']]
        exp = next(i for i, action in enumerate(actions) if action.startswith('exp('))
        derivative = next(i for i, action in enumerate(actions) if action.startswith('derivative('))
        f, x = actions[derivative][11:-1].split(',')
        values[f], values[x] = 'x^3', '2'
        exponent = request_window(opener, url, spec, exp, values)
        slope = request_window(opener, url, spec, derivative, values)
        report['science'] = {'exp': exponent, 'slope': slope}
        return math.isclose(exponent, math.exp(2), rel_tol=1e-8) and math.isclose(slope, 12, rel_tol=1e-8)

    call('science', b"$o write a science cal window, including exp and do f' for f(x)", science)
    previous = draft()
    if previous:
        session.command(b'$s rename it to "Lab Calc"', HUGINN, b'Window draft renamed')
    call('reference', b'$o where is the window?',
         lambda r: previous and b'browser' in r.lower() and draft() == {**previous, 'title': 'Lab Calc'})

    def convert(reply):
        spec = draft()
        if not spec or b'published. Open the OriginOS display browser page' not in reply:
            return False
        values = {spec['inputs'][0]['id']: '100'}
        result = report['fahrenheit'] = request_window(opener, url, spec, 0, values)
        return math.isclose(result, 212)

    call('converter', b'$o Build a temperature conversion window for Celsius to Fahrenheit, with an editable Celsius field.', convert)
    session.command(b'$s debug shell', SHELL)
    session.command(b'write /demo/release-note Probe updated', SHELL)
    session.command(b'exit', HUGINN)
    call('read_after_change', release, lambda r: b'Probe updated\\x0A' in r)

    # The relay stops at eight calls. A ninth confirmed request must stay local.
    require(len(events()) == 8, 'unexpected session count')
    require(b'BLINDR Cloud quota exhausted.' in ask(session, release), 'session limit missed')
    report['session_limit'] = True
    previous = draft()
    require(b'no live' in ask(session, b'$o is it updating in real time?'), 'incorrect live claim')
    require(b'no live' in ask(session, b'$o draw a live CPU monitor window') and draft() == previous,
            'unsupported request replaced current window')
    require(b'Local Clock' in ask(session, b'$o draw a dynamic clock window'), 'local clock unavailable')
    report['clock'] = draft()['clock']
    require(report['clock'] == {'source': 'browser-local', 'face': 'analog-digital', 'tick_ms': 1000},
            'bad local clock contract')
    session.command(b'$h show the release note', HUGINN, b'Probe updated\\x0A')
    report['after'] = status(session)
    require(report['after'] == baseline and len(events()) == 8, 'resources or provider count changed')
    session.command(b'$s restart session', HUGINN, b'init: Huginn stopped; restarting')
    session.command(b'$s status', HUGINN, b'processes=2')
    session.command(b'exit', b'\nconfirm> ')
    session.command(b'yes', b'OriginOS shutdown')
    require(session.process.wait(timeout=12) == 0, 'shutdown failed')
    report['local_checks'] = True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--live', action='store_true', required=True, help='allow eight billable requests')
    parser.add_argument('--resolved-ipv4', default='-')
    args = parser.parse_args()
    live_disk = BUILD / 'originfs.img'
    report = {'passed': False, 'started': datetime.now(timezone.utc).isoformat(), 'calls': [],
              'kernel_sha256': digest(BUILD / 'kernel.elf'), 'rootfs_sha256': digest(BUILD / 'rootfs-base.img'),
              'live_disk_before': digest(live_disk)}
    try:
        with tempfile.TemporaryDirectory(prefix='origin-deepseek-') as directory:
            disk = Path(directory) / 'test.img'
            shutil.copyfile(BUILD / 'rootfs-base.img', disk)
            with subprocess.Popen(['bash', 'scripts/manual.sh', str(disk), 'online', '0', '0', args.resolved_ipv4],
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
        require(all(row['passed'] for row in report['calls']), 'one or more live checks failed')
        report['passed'] = True
    finally:
        report['live_disk_after'] = digest(live_disk)
        report['passed'] &= report['live_disk_before'] == report['live_disk_after']
        (BUILD / 'huginn-deepseek-report.json').write_text(json.dumps(report, indent=2) + '\n')
        require(report['live_disk_before'] == report['live_disk_after'], 'persistent disk changed')


if __name__ == '__main__':
    main()
