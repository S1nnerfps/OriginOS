"""Read-only, bounded projection of a single Huginn plan. Never persist console text."""
import json
from pathlib import Path
import re

STEP = re.compile(rb'step=([1-4]) after=([0-3]) (demo\.list pages=(auto|[0-9]{1,2})|file\.read /demo/[a-zA-Z0-9_./-]{1,63}) (pending|running|complete|stopped|skipped|cancelled)')
RESULT = re.compile(rb'action=(demo\.list|file\.read) outcome=(complete|partial|failed) stage=(done|validate|open|read|output|close|limit|fork|wait|exit)(?: bytes=(\d{1,3})| status=-?\d+)?')
PAGES = re.compile(rb'last class=1 limit=(\d{1,2}) estimate=(\d{1,2}) peak_pages=(\d{1,2})')


class PlanView:
    def __init__(self, path):
        self.path = Path(path) if path else None
        self.sequence = 0
        self.active = False
        self.current = None

    def publish(self, data):
        try:
            temp = self.path.with_suffix('.tmp')
            temp.write_text(json.dumps(data), encoding='ascii')
            temp.replace(self.path)
        except OSError:
            # Display failures must never interrupt QEMU or terminal forwarding.
            self.path = None

    def inspect(self, line):
        if line in (b'init: Huginn stopped; restarting', b'OriginOS shutdown'):
            self.active = False
            self.publish(None)
            return
        if line.startswith(b'Plan rejected.'):
            self.active = False
            self.publish(dict(phase='rejected', steps=[]))
            return
        if match := re.fullmatch(rb'Local plan steps=([2-4])', line):
            self.sequence += 1
            self.active = True
            self.current = None
            self.data = dict(id=self.sequence, count=int(match[1]), phase='preview', steps=[])
            return
        if not self.active:
            return
        steps = self.data['steps']
        if m := STEP.fullmatch(line):
            i, dep = int(m[1]) - 1, int(m[2])
            state = m[5].decode()
            op = 'demo.list' if m[4] else 'file.read'
            if i != dep or i >= self.data['count']:
                return
            if state == 'pending':
                if i != len(steps):
                    return
                steps.append(dict(op=op, after=dep, state=state, budget=m[4].decode() if m[4] else None))
                if len(steps) < self.data['count']:
                    return
            else:
                if i >= len(steps) or steps[i]['op'] != op:
                    return
                step = steps[i]
                if step['state'] == 'pending' and state in ('running', 'cancelled', 'skipped'):
                    self.current = step
                elif step['state'] != 'running' or state not in ('complete', 'stopped'):
                    return
                self.data['phase'] = 'running'
                step['state'] = state
        elif line == b'Local plan ended':
            self.active = False
            self.data['phase'] = 'ended'
        elif not self.current:
            return
        elif line == b'/bin/ls: task resource budget denied' and self.current['op'] == 'demo.list':
            self.current['denied'] = True
        elif m := RESULT.fullmatch(line):
            if self.current['op'] != m[1].decode() or self.current['state'] not in ('complete', 'stopped'):
                return
            self.current['stage'] = m[3].decode()
            if m[4]:
                self.current['bytes'] = int(m[4])
        elif (m := PAGES.fullmatch(line)) and self.current['op'] == 'demo.list':
            self.current.update(limit=int(m[1]), estimate=int(m[2]), peak=int(m[3]))
        else:
            return
        self.publish(self.data)
