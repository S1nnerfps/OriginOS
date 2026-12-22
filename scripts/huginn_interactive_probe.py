#!/usr/bin/env python3
"""Opt-in, four-request DeepSeek acceptance for generated Windows and follow-ups."""
import argparse
import json
import math
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
from urllib.request import build_opener, ProxyHandler, Request

from huginn_fault_probe import status
from resilience_probe import BUILD, HUGINN, ROOT, Session, digest


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def request_window(opener, url, spec, action, values):
    payload = json.dumps({'revision': spec['revision'], 'action': action, 'values': values}).encode()
    request = Request(url + 'calculate', data=payload, headers={'Content-Type': 'application/json'})
    return float(json.load(opener.open(request, timeout=5))['result'])


def ask(session, prompt):
    session.command(b'$o ' + prompt, b'\nrelay consent> ')
    session.process.stdin.write(b'yes\n')
    return session.wait(HUGINN, 40)


def probe(session, report):
    startup = session.wait(HUGINN, 40)
    url = re.search(rb'OriginOS display: (http://127\.0\.0\.1:\d+/[\w-]+/)', startup)
    audit = re.search(rb'Usage: ([^\n]+\.jsonl)', startup)
    require(url and audit, 'missing manual browser or usage log')
    url = url[1].decode()
    opener = build_opener(ProxyHandler({}))
    page = opener.open(url, timeout=5)
    require(b'id="draft"' in page.read() and "script-src 'self'" in page.headers['Content-Security-Policy'],
            'generated window surface or its CSP is missing')
    before = status(session)
    session.command(b'$s exit', b'\nconfirm> ', b'Shut down the current OriginOS instance.')
    session.command(b'no', HUGINN, b'Operation cancelled.')
    report['exit_cancel'] = True

    reply = ask(session, b"write a science cal window, including exp and do f' for f(x)")
    require(b'published. Open the OriginOS display browser page' in reply, f'no visual draft: {reply!r}')
    spec = json.load(opener.open(url + 'draft.json', timeout=5))
    values = {item['id']: item['default'] for item in spec['inputs']}
    exp_button = next((i for i, a in enumerate(spec['actions']) if 'exp(' in a['formula']), None)
    derivative = next((i for i, a in enumerate(spec['actions']) if 'derivative(' in a['formula']), None)
    require(exp_button is not None and derivative is not None, f'incomplete scientific actions: {spec!r}')
    derivative_formula = re.fullmatch(r'derivative\(\s*(\w+)\s*,\s*(\w+)\s*\)',
                                      spec['actions'][derivative]['formula'])
    require(derivative_formula is not None, f'unexpected derivative formula: {spec!r}')
    function, point = derivative_formula.groups()
    values[point], values[function] = '2', 'x^3'
    exp = request_window(opener, url, spec, exp_button, values)
    slope = request_window(opener, url, spec, derivative, values)
    require(math.isclose(exp, math.exp(2), rel_tol=1e-8) and math.isclose(slope, 12, rel_tol=1e-8),
            f'unexpected results for the generated scientific buttons: {exp}, {slope}')
    report['scientific'] = {'title': spec['title'], 'exp_at_2': exp, 'derivative_x_cubed_at_2': slope, 'draft': spec}
    session.command(b'$s opn it', HUGINN, spec['title'].encode())
    session.command(b'$s rename it to "Lab Calc"', HUGINN, b'Window draft renamed to "Lab Calc".')
    renamed = json.load(opener.open(url + 'draft.json', timeout=5))
    require(renamed == {**spec, 'title': 'Lab Calc'}, 'rename did not preserve the graphical draft')
    session.command(b'$s open lab', HUGINN, b'Window "Lab Calc" published')
    report['local_open_and_rename'] = True

    reply = ask(session, b'I need a such window')
    require(b'DEYFTH' not in reply and b'Code draft' not in reply, f'lost follow-up context: {reply!r}')
    current = json.load(opener.open(url + 'draft.json', timeout=5))
    require(current == renamed, 'the same-window follow-up discarded the renamed window')
    reply = ask(session, b'where is the window?')
    require(b'browser' in reply.lower() and b'DEYFTH' not in reply, f'lost window identity: {reply!r}')
    require(json.load(opener.open(url + 'draft.json', timeout=5)) == current, 'location response replaced the window')
    session.command(b'$s open it', HUGINN, current['title'].encode())
    report['followups'] = {'window_title': current['title'], 'location_actionable': True}

    reply = ask(session, b'Build a temperature conversion window for Celsius to Fahrenheit, with an editable Celsius field.')
    require(b'published. Open the OriginOS display browser page' in reply, f'no converter window: {reply!r}')
    converter = json.load(opener.open(url + 'draft.json', timeout=5))
    require(len(converter['inputs']) == 1, f'unexpected converter inputs: {converter!r}')
    converted = request_window(opener, url, converter, 0, {converter['inputs'][0]['id']: '100'})
    require(math.isclose(converted, 212), f'wrong converted result: {converted}')
    report['converter'] = {'title': converter['title'], 'fahrenheit_at_100c': converted}

    require(status(session) == before, 'guest resources did not return to baseline')
    report['resources'] = before
    session.command(b'$s restart session', HUGINN, b'init: Huginn stopped; restarting')
    session.command(b'exit', b'\nconfirm> ', b'Shut down the current OriginOS instance.')
    session.command(b'yes', b'OriginOS shutdown')
    require(session.process.wait(timeout=12) == 0, 'manual launcher did not shut down cleanly')
    report['shutdown_exit_code'] = 0
    events = [json.loads(line) for line in Path(os.fsdecode(audit[1])).read_text().splitlines()]
    require(len(events) == 4 and all(event.get('usage') and not event.get('error') for event in events),
            'expected four successful real API calls')
    report['online_calls'] = events


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--resolved-ipv4', default='-')
    args = parser.parse_args()
    report = {'passed': False}
    live_disk = BUILD / 'originfs.img'
    report['live_disk_before'] = digest(live_disk)
    try:
        with tempfile.TemporaryDirectory(prefix='origin-huginn-interactive-') as directory:
            disk = Path(directory) / 'test.img'
            shutil.copyfile(BUILD / 'rootfs-base.img', disk)
            with subprocess.Popen(
                ['bash', 'scripts/manual.sh', str(disk), 'online', '0', '0', args.resolved_ipv4],
                cwd=ROOT, start_new_session=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT, bufsize=0,
            ) as process:
                session = Session(process)
                try:
                    probe(session, report)
                finally:
                    if process.poll() is None:
                        os.killpg(process.pid, signal.SIGTERM)
                        process.wait(timeout=12)
                    session.selector.close()
                    (BUILD / 'huginn-interactive.serial.log').write_bytes(session.serial)
        report['live_disk_after'] = digest(live_disk)
        require(report['live_disk_before'] == report['live_disk_after'], 'main disk changed')
        report['passed'] = True
    finally:
        (BUILD / 'huginn-interactive-report.json').write_text(json.dumps(report, indent=2) + '\n')
    print('PASS generated graphs, real DeepSeek follow-ups, exit confirmation and restart')


if __name__ == '__main__':
    main()
