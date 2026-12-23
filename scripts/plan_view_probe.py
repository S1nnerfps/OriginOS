#!/usr/bin/env python3
"""Verify the live plan snapshot in a disposable offline manual session."""
import json
import os
from pathlib import Path
import re
import shutil
import signal
import subprocess
import tempfile
from urllib.request import ProxyHandler, build_opener

from huginn_fault_probe import same_resources, status
from plan_probe import CONFIRM, PROMPT
from resilience_probe import BUILD, HUGINN, ROOT, Session

# Optional browser probe; specify a Node executable with Playwright installed.
BROWSER = r"""
const {chromium} = require('playwright');
(async () => {
  const browser = await chromium.launch(process.platform === 'win32' ? {channel:'msedge'} : {});
  try {
    const page = await browser.newPage({viewport:{width:900,height:900}});
    page.setDefaultTimeout(8000);
    await page.goto(process.argv[1]);
    const panel = page.locator('#plan');
    for (const [word,file] of [['待确认','pending'],['内核拒绝派发','denied'],['全部完成','success']]) {
      await panel.getByText(word,{exact:false}).first().waitFor();
      await panel.screenshot({path:'build/plan-'+file+'.png'});
      console.log(file);
    }
    await page.setViewportSize({width:375,height:750});
    if (!await panel.evaluate(el => el.scrollWidth <= el.clientWidth)) throw Error('mobile overflow');
    await page.route('**/plan.json', r => r.abort());
    await panel.getByText(/连接中断/).waitFor();
    await page.unroute('**/plan.json');
    await panel.getByText(/全部完成/).waitFor();
  } finally { await browser.close(); }
})().catch(err => {console.error(err);process.exitCode=1});
"""


def probe(s, report):
    url = re.search(rb'OriginOS display: (http://127\.0\.0\.1:\d+/[\w-]+/)', s.wait(HUGINN, 60))[1].decode()
    opener = build_opener(ProxyHandler({}))

    def snapshot(name):
        with opener.open(url + 'plan.json', timeout=4) as response:
            raw = response.read()
        assert b'/demo' not in raw and b'Huginn dispatches' not in raw
        report[name] = json.loads(raw)
        return report[name]

    assert snapshot('initial') is None
    before = status(s)
    s.command(b'$s model on', HUGINN)
    s.command(b'$h list demo files then shutdown', HUGINN, b'Plan rejected')
    assert snapshot('invalid')['phase'] == 'rejected'
    s.command(PROMPT, CONFIRM)
    s.command(b'no', HUGINN)
    assert all(row['state'] == 'cancelled' for row in snapshot('cancel')['steps'])
    s.command(b'$s budget 1', HUGINN)
    s.command(PROMPT, CONFIRM)
    pending = snapshot('preview')
    assert pending['phase'] == 'preview' and pending['steps'][1]['after'] == 1
    node = os.getenv('ORIGIN_PLAN_NODE')
    browser = subprocess.Popen([node, '-e', BROWSER, url], cwd=ROOT, stdout=subprocess.PIPE) if node else None
    try:
        if browser:
            assert browser.stdout.readline().strip() == b'pending'
        s.command(b'yes', HUGINN, b'budget denied')
        first, second = snapshot('denied')['steps']
        assert first['denied'] and first['limit'] == 1 and second['state'] == 'skipped'
        if browser:
            assert browser.stdout.readline().strip() == b'denied'
        s.command(PROMPT, CONFIRM)
        s.command(b'yes', HUGINN, b'Huginn dispatches')
        success = snapshot('success')
        first, second = success['steps']
        assert success['phase'] == 'ended' and first['state'] == second['state'] == 'complete'
        assert first['peak'] > 0 and first['estimate'] > 0 and second['bytes'] > 0
        s.command(b'$s plan', HUGINN)
        assert snapshot('replay') == success
        if browser:
            assert browser.wait(timeout=25) == 0
            report['browser'] = True
    finally:
        if browser and browser.poll() is None:
            browser.kill()
            browser.wait()
    s.command(b'$h plan read /demo/missing then list demo files', CONFIRM)
    s.command(b'yes', HUGINN)
    assert snapshot('missing')['steps'][0]['stage'] == 'open'
    same_resources(s, before)
    s.command(b'$s restart session', HUGINN)
    assert snapshot('restart') is None
    s.command(b'exit', CONFIRM)
    s.command(b'yes', b'OriginOS shutdown')
    assert s.process.wait(timeout=12) == 0


def main():
    report = {}
    with tempfile.TemporaryDirectory() as temp:
        disk = Path(temp) / 'plan.img'
        shutil.copyfile(BUILD / 'rootfs-base.img', disk)
        with subprocess.Popen(['bash', 'scripts/manual.sh', str(disk), 'offline', '0', '0', '-'],
                              cwd=ROOT, start_new_session=True, stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE, stderr=subprocess.STDOUT, bufsize=0) as process:
            s = Session(process)
            try:
                probe(s, report)
            finally:
                if process.poll() is None:
                    os.killpg(process.pid, signal.SIGTERM)
                    process.wait(timeout=12)
                s.selector.close()
                (BUILD / 'plan-view.serial.log').write_bytes(s.serial)
    (BUILD / 'plan-view.json').write_text(json.dumps(report, indent=2))
    print('PASS live plan snapshots, admission, steps, privacy and reset; browser:', report.get('browser', False))


if __name__ == '__main__':
    main()
