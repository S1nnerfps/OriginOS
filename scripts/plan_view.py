"""Read-only, bounded projection of a single Huginn plan. Never persist console text."""
import json
from pathlib import Path
import re

STEP = re.compile(rb'step=([1-4]) after=([0-3]) (demo\.list pages=(auto|[0-9]{1,2})|file\.read /demo/[a-zA-Z0-9_./-]{1,63}) (pending|running|complete|stopped|skipped|cancelled)')
RESULT = re.compile(rb'action=(demo\.list|file\.read) outcome=(complete|partial|failed) stage=(done|validate|open|read|output|close|limit|fork|wait|exit)(?: bytes=(\d{1,3})| status=-?\d+)?')
PAGES = re.compile(rb'last class=[14] limit=(\d{1,2}) estimate=(\d{1,2}) peak_pages=(\d{1,2})')


class PlanView:
    def __init__(self, path):
        self.path = Path(path) if path else None
        self.data = self.undo = self.preview_base = None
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
            self.data = self.undo = self.preview_base = None
            self.publish(None)
            return
        if line.startswith(b'Plan rejected.'):
            self.active = False
            self.data = self.undo = self.preview_base = None
            self.publish(dict(phase='rejected', steps=[]))
            return
        if line == b'Local recovery rolled back' and self.undo:
            self.data, self.undo = self.undo, None
            self.active = False
            self.publish(self.data)
            return
        if line == b'Local recovery cancelled' and self.preview_base:
            self.data, self.preview_base = self.preview_base, None
            self.active = False
            self.publish(self.data)
            return
        if line == b'Local recovery approved' and self.preview_base:
            self.undo, self.preview_base = self.preview_base, None
            return
        if match := re.fullmatch(rb'Local (plan|recovery) steps=([2-4])', line):
            recovery = match[1] == b'recovery'
            if recovery:
                self.preview_base = self.data
            else:
                self.undo = self.preview_base = None
            self.sequence += 1
            self.active = True
            self.current = None
            self.data = dict(id=self.sequence, count=int(match[2]), phase='preview', steps=[], recovery=recovery)
            return
        if not self.active:
            return
        steps = self.data['steps']
        if pair := re.fullmatch(rb'Plan workers admitted: (\d{1,20}) (\d{1,20})', line):
            pending = [s for s in steps if s['state'] == 'pending']
            if len(pending) < 2 or pending[0]['after'] != pending[1]['after']:
                return
            for step, pid in zip(pending, pair.groups()):
                step['pid'] = pid.decode()
        elif line == b'Plan workers: serial fallback':
            for row in [s for s in steps if s['state'] == 'pending'][:2]:
                row['serial'] = True
        elif m := STEP.fullmatch(line):
            i, dep = int(m[1]) - 1, int(m[2])
            state = m[5].decode()
            op = 'demo.list' if m[4] else 'file.read'
            if i >= self.data['count'] or dep not in (i, i - 1):
                return
            if dep != i and (i == 0 or len(steps) < i or steps[i - 1]['after'] != dep):
                return
            if state == 'pending' or (self.preview_base and state == 'complete'):
                if i != len(steps):
                    return
                if state == 'complete':
                    if i >= len(self.preview_base['steps']):
                        return
                    steps.append(dict(self.preview_base['steps'][i], retained=True))
                else:
                    steps.append(dict(op=op, after=dep, state=state, budget=m[4].decode() if m[4] else None))
                if len(steps) < self.data['count']:
                    return
            else:
                if i >= len(steps) or steps[i]['op'] != op or steps[i]['after'] != dep:
                    return
                step = steps[i]
                if step['state'] == 'pending' and state in ('running', 'cancelled', 'skipped'):
                    self.current = step
                elif step['state'] != 'running' or state not in ('complete', 'stopped'):
                    return
                self.current = step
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
        elif (m := PAGES.fullmatch(line)) and (self.current['op'] == 'demo.list' or 'pid' in self.current):
            self.current.update(limit=int(m[1]), estimate=int(m[2]), peak=int(m[3]))
        else:
            return
        self.publish(self.data)
