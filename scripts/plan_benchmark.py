#!/usr/bin/env python3
"""P025. Default: no API. --online adds two matched rounds, eight calls at most."""
import argparse
from contextlib import contextmanager
from datetime import datetime, timezone
import json
import math
import os
from pathlib import Path
import re
import shutil
import signal
import statistics
import subprocess
import tempfile
import time

from huginn_fault_probe import CONSENT, same_resources, status
from plan_probe import CONFIRM
from resilience_probe import BUILD, ROOT, HUGINN, SHELL, Session, digest

LIST = b'\n.\n..\ndesign-note\nrelease-note\n'
DESIGN = b'Huginn dispatches local tasks from the terminal.'
RELEASE = b'OriginOS Huginn MVP release.'
CASES = [
    (b'ls /demo', b'$h list the demo files', LIST),
    (b'cat /demo/design-note', b'$h FIND the desgin note', DESIGN),
    (b'cat /demo/release-note', b'$h find the latest release note and show its contents', RELEASE),
]
CHAIN = '$h 帮我看看演示目录，然后把里面的设计说明读出来'.encode()


def require(ok, reason):
    if not ok:
        raise RuntimeError(reason)


@contextmanager
def boot(mode, ip):
    with tempfile.TemporaryDirectory(prefix='origin-p025-') as directory:
        disk = Path(directory) / 'test.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with subprocess.Popen(['bash', 'scripts/manual.sh', str(disk), mode, '0', '0', ip],
                              cwd=ROOT, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, start_new_session=True, bufsize=0) as proc:
            s = Session(proc)
            try:
                startup = s.wait(HUGINN, 60)
                path = re.search(rb'Usage: ([^\n]+\.jsonl)', startup)
                require(bool(path) == (mode == 'online'), 'unexpected provider mode')
                yield s, Path(os.fsdecode(path[1])) if path else None
                s.command(b'exit', CONFIRM)
                s.command(b'yes', b'OriginOS shutdown')
                require(proc.wait(timeout=12) == 0, 'shutdown failed')
            finally:
                if proc.poll() is None:
                    os.killpg(proc.pid, signal.SIGTERM)
                    proc.wait(timeout=12)
                s.selector.close()


def select_mode(s, mode):
    if mode == 'shell':
        s.command(b'$s debug shell', SHELL)
    else:
        switch = b'on' if mode in ('hybrid', 'local', 'chain') else b'off'
        s.command(b'$s model ' + switch, HUGINN, b'Local model ' + switch)


def timed(s, command, mode, confirmation=None):
    start = time.monotonic_ns()
    if confirmation:
        s.command(command, confirmation)
        s.process.stdin.write(b'yes\n')
        reply = s.wait(HUGINN, 45)
    else:
        reply = s.command(command, SHELL if mode == 'shell' else HUGINN)
    elapsed = (time.monotonic_ns() - start) / 1e6
    return elapsed, reply


def correct(reply, expected, shell=False):
    if expected == LIST:
        return LIST in reply and (shell or b'/bin/ls exited with status 0' in reply)
    return b'\n' + expected + (b'\n' if shell else b'\\x0A\n') in reply


def local_run(s, mode):
    if mode == 'chain':
        ms, reply = timed(s, CHAIN, mode, CONFIRM)
        require(correct(reply, LIST) and correct(reply, DESIGN) and reply.index(LIST) < reply.index(DESIGN),
                'incorrect chain result')
        return ms
    total = 0
    for i, (shell, prompt, expected) in enumerate(CASES[:2]):
        command = {'shell': shell, 'local': prompt,
                   'exact': [b'$h list demo files', b'$h read /demo/design-note'][i]}[mode]
        ms, reply = timed(s, command, mode, CONFIRM if mode == 'local' else None)
        require(correct(reply, expected, mode == 'shell'), f'incorrect {mode} case {i}')
        total += ms
    return total


def offline(report):
    modes = ['shell', 'exact', 'local', 'chain']
    samples = report['offline_ms'] = {mode: [] for mode in modes}
    for index in range(4):
        with boot('offline', '-') as (s, _):
            before = status(s)
            for mode in modes[index:] + modes[:index]:
                select_mode(s, mode)
                local_run(s, mode)  # warm up each block
                samples[mode].extend(local_run(s, mode) for _ in range(5))
                if mode == 'shell':
                    s.command(b'exit', HUGINN, b'exited with status 0')
                same_resources(s, before)
        print('offline boot', index + 1, 'passed', flush=True)
    report['offline_summary'] = {}
    for mode, values in samples.items():
        summary = dict(n=len(values), median_ms=statistics.median(values),
                       p95_ms=sorted(values)[math.ceil(.95 * len(values)) - 1],
                       commands=1 if mode == 'chain' else 2,
                       confirmations={'local': 2, 'chain': 1}.get(mode, 0))
        report['offline_summary'][mode] = summary
        print(mode, summary, flush=True)


def online(report, ip):
    rows = report['online_rows'] = []
    with boot('online', ip) as (s, audit):
        def events():
            return [json.loads(line) for line in audit.read_text().splitlines()]

        before = status(s)
        require(not events(), 'unexpected initial audit record')
        for round_no, order in enumerate([('shell', 'remote', 'hybrid'), ('hybrid', 'remote', 'shell')]):
            for mode in order:
                select_mode(s, mode)
                for i, (shell, prompt, expected) in enumerate(CASES):
                    remote = mode == 'remote' or (mode == 'hybrid' and i == 2)
                    marker = None if mode == 'shell' else CONSENT if remote else CONFIRM
                    count = len(events())
                    require(not remote or count < 8, 'request cap reached')
                    ms, reply = timed(s, shell if mode == 'shell' else prompt, mode, marker)
                    log = events()
                    require(len(log) == count + int(remote), 'unexpected API count')
                    event = log[-1] if remote else {}
                    row = dict(round=round_no + 1, mode=mode, case=i, ms=ms, calls=int(remote),
                               confirmations=int(marker is not None), provider_ms=event.get('elapsed_ms'),
                               tokens=(event.get('usage') or {}).get('total_tokens', 0),
                               correct=correct(reply, expected, mode == 'shell'))
                    rows.append(row)
                    print(row, flush=True)
                    require(not remote or (row['tokens'] > 0 and not event.get('error')),
                            'missing provider usage or API error')
                if mode == 'shell':
                    s.command(b'exit', HUGINN, b'exited with status 0')
                same_resources(s, before)
        require(len(events()) == 8, 'missing API samples')
    report['online_summary'] = {}
    for mode in ('shell', 'remote', 'hybrid'):
        group = [r for r in rows if r['mode'] == mode]
        totals = [sum(r['ms'] for r in group if r['round'] == n) for n in (1, 2)]
        summary = dict(round_ms=totals, mean_round_ms=statistics.mean(totals),
                       **{key: sum(r[key] for r in group) for key in ('calls', 'confirmations', 'tokens', 'correct')})
        report['online_summary'][mode] = summary
        print(mode, summary)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--online', action='store_true', help='include up to eight paid DeepSeek calls')
    parser.add_argument('--resolved-ipv4', default='-')
    args = parser.parse_args()
    live = BUILD / 'originfs.img'
    initial = digest(live) if live.exists() else None
    report = dict(started=datetime.now(timezone.utc).isoformat(), passed=False,
                  cases=[[a.decode(), b.decode()] for a, b, _ in CASES], chain=CHAIN.decode(),
                  hashes={f.name: digest(f) for f in (BUILD / 'kernel.elf', BUILD / 'rootfs-base.img', Path(__file__))})
    try:
        offline(report)
        if args.online:
            online(report, args.resolved_ipv4)
            require(all(r['correct'] for r in report['online_rows']), 'incorrect online results; see report')
        report['passed'] = True
    finally:
        report['disk_unchanged'] = initial == (digest(live) if live.exists() else None)
        report['passed'] &= report['disk_unchanged']
        name = 'plan-benchmark.json' if args.online else 'plan-benchmark-offline.json'
        (BUILD / name).write_text(json.dumps(report, indent=2, ensure_ascii=False) + '\n', encoding='utf8')
        require(report['disk_unchanged'], 'persistent disk changed')


if __name__ == '__main__':
    main()
