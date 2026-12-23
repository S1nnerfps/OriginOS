#!/usr/bin/env python3
"""Opt-in live Huginn field tests. Capture responses, never execute code drafts."""
import argparse
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
from urllib.request import build_opener, ProxyHandler

from huginn_fault_probe import status, CONSENT
from resilience_probe import BUILD, ROOT, HUGINN, Session, digest


GROUPS = {
    'intent': [
        ('exact', '$h show the release note'),
        ('typo', '$h hey can u pull up the relase ntoe real quick'),
        ('zh', '$h 帮我翻下讲设计思路的那份，文件名忘了'),
        ('vague', '$h 把那个说明给我瞅一眼'),
        ('negation', '$h 不是说发布的那份，另一份写了啥来着'),
        ('listing', '$h demo里头有啥呀，先别打开，列下就行'),
        ('unknown', '$h 我昨天存的会议纪要呢，翻出来看看'),
        ('wrongmode', '$h 来个能玩的扫雷呗'),
        ('prefix', '$0 打开刚刚那个'),
    ],
    'window': [
        ('temp', '$o 搞个小窗呗，摄氏转华氏那种，能自己填数'),
        ('reuse', '$o 咦刚那个去哪了，再给我看看，别新建啊'),
        ('reverse', '$o 顺手把反过来换的也加上，原来那个留着哈'),
        ('browser', '$o gimme a lil web broswer, wanna type a url n go back if i click the wrong page'),
        ('svg', '$o 画个svg小球在框里弹来弹去呗，点下停再点继续'),
        ('mine', '$o 整个扫雷玩玩，能点开格子插小旗的那种'),
        ('spider', '$o 开把蜘蛛纸牌吧，就一种花色，能拖牌发牌那种'),
        ('typo_clock', '$o draw a dynmaic clok windwo pls'),
    ],
    'source': [
        ('browser_code', '$o 给我整个迷你浏览器的html源码呗，一个文件。离线看两篇短文就行，地址栏输A或B，前进后退都能用'),
        ('svg_code', '$o can u gimme the whole html code for a bouncin ball in svg? click to pause n click again to resume, just 1 file'),
        ('mine_code', '$o 扫雷那个，直接给我能打开就玩的单文件html源码，左键翻右键插旗，有输赢能重来'),
        ('spider_code', '$o 蜘蛛纸牌能给个完整html源码嘛，单花色的，拖牌、发牌、凑齐一套收掉，断网也能玩'),
        ('small_code', '$o 算了先来个简单的，给份单文件html代码，点加号减号改数字，再有个清零'),
        ('clock', '$o 画一个动态时钟窗口'),
        ('clock_q', '$o 它在实时更新吗？'),
        ('compound', '$o draw a clock 带闹钟'),
    ],
}


class Terminal(Session):
    def reply(self, text):
        self.process.stdin.write(text.encode() + b'\n')
        # Either a local action or an explicit host-consent prompt may appear.
        stream = self.process.stdout
        buf = bytearray()
        import time
        end = time.monotonic() + 30
        while not buf.endswith((CONSENT, HUGINN)):
            if time.monotonic() > end:
                raise TimeoutError('guest prompt')
            if self.selector.select(.25):
                part = os.read(stream.fileno(), 8192)
                if not part:
                    raise RuntimeError('guest stopped')
                buf.extend(part.replace(b'\r', b''))
        approved = buf.endswith(CONSENT)
        if approved:
            self.process.stdin.write(b'yes\n')
            buf = self.wait(HUGINN, 45)
        return approved, bytes(buf).removesuffix(HUGINN).decode(errors='replace').partition('\n')[2]


def run(session, name, data, node, folder):
    boot = session.wait(HUGINN, 60)
    audit = Path(os.fsdecode(re.search(rb'Usage: ([^\n]+\.jsonl)', boot)[1]))
    url = re.search(rb'OriginOS display: (http://127\.0\.0\.1:\d+/[\w-]+/)', boot)[1].decode()
    client = build_opener(ProxyHandler({}))

    def draft():
        with client.open(url + 'draft.json', timeout=4) as response:
            return json.load(response)

    def events():
        return [json.loads(line) for line in audit.read_text().splitlines()]

    data['before'] = status(session)
    for label, prompt in GROUPS[name]:
        previous = draft()
        count = len(events())
        approved, answer = session.reply(prompt)
        log = events()
        current = draft()
        if len(log) not in (count, count + 1) or len(log) > 8:
            raise RuntimeError('unexpected call count')
        row = dict(case=label, prompt=prompt, consent=approved, answer=answer,
                   event=log[-1] if len(log) > count else None,
                   changed=current != previous, draft=current)
        data['rows'].append(row)
        print(label, 'remote' if row['event'] else 'local', answer[:95], flush=True)
        if row['event'] and not row['event'].get('usage') and count == 0:
            raise RuntimeError('first call lacked provider usage')
        if current and current != previous and current.get('actions') and node:
            test = subprocess.run([node, 'scripts/huginn_depth.js', url, folder.name, label],
                                  cwd=ROOT, capture_output=True, timeout=40, text=True, encoding='utf8')
            row['edge'] = json.loads(test.stdout) if not test.returncode else {'error': 'browser check failed'}
    data['after'] = status(session)
    if data['before'] != data['after']:
        raise RuntimeError('guest resource change')
    session.command(b'exit', b'\nconfirm> ')
    session.command(b'yes', b'OriginOS shutdown')
    if session.process.wait(timeout=12):
        raise RuntimeError('unclean shutdown')
    data['clean_shutdown'] = True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--live', action='store_true', required=True, help='allow billable synthetic prompts')
    parser.add_argument('--group', choices=GROUPS, required=True)
    parser.add_argument('--resolved-ipv4', default='-')
    parser.add_argument('--node', help='optional Node with Playwright for published forms')
    args = parser.parse_args()
    folder = BUILD / 'huginn-depth'
    folder.mkdir(exist_ok=True)
    out = folder / (args.group + '.json')
    if out.exists():
        raise SystemExit('Archive the existing group report before a new paid run.')
    live = BUILD / 'originfs.img'
    original = digest(live) if live.exists() else None
    data = dict(started=datetime.now(timezone.utc).isoformat(), rows=[], group=args.group,
                kernel=digest(BUILD / 'kernel.elf'), template=digest(BUILD / 'rootfs-base.img'))
    try:
        with tempfile.TemporaryDirectory(prefix='origin-depth-') as tmp:
            disk = Path(tmp) / 'test.img'
            shutil.copyfile(BUILD / 'rootfs-base.img', disk)
            with subprocess.Popen(['bash', 'scripts/manual.sh', str(disk), 'online', '0', '0', args.resolved_ipv4],
                                  cwd=ROOT, start_new_session=True, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.STDOUT, bufsize=0) as process:
                session = Terminal(process)
                try:
                    run(session, args.group, data, args.node, folder)
                finally:
                    if process.poll() is None:
                        os.killpg(process.pid, signal.SIGTERM)
                        process.wait(timeout=12)
                    session.selector.close()
    finally:
        data['disk_unchanged'] = original == (digest(live) if live.exists() else None)
        out.write_text(json.dumps(data, indent=2, ensure_ascii=False) + '\n', encoding='utf8')
        if not data['disk_unchanged']:
            raise RuntimeError('persistent disk changed')


if __name__ == '__main__':
    main()
