// Optional Playwright check invoked by huginn_clock_probe.py against a real session.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');

async function main() {
  const browser = await chromium.launch(process.platform === 'win32' ? { channel: 'msedge' } : {});
  try {
    const page = await browser.newPage({viewport: {width: 920, height: 1050}});
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    const confirmed = () => page.waitForResponse(response =>
      response.url().endsWith('/tick') && response.status() === 200, {timeout: 12000});
    const receipt = confirmed();
    await page.goto(process.argv[2]);
    await page.locator('#clock time').waitFor();
    const read = () => page.evaluate(() => ({
      text: document.querySelector('#clock time').textContent,
      actual: new Date().toTimeString().slice(0, 8),
      hands: ['hour', 'minute', 'second'].map(id =>
        Number(document.getElementById(id).getAttribute('transform').slice(7, -1))),
    }));
    const start = await read();
    await page.waitForFunction(old => document.querySelector('#clock time').textContent !== old, start.text);
    const end = await read();
    assert.notEqual(end.hands[2], start.hands[2]);
    assert.equal(end.text, end.actual);
    assert.equal(await page.locator('#ticks line').count(), 60);
    await receipt;
    // Keep rendering while the guest independently asks its relay for status.
    async function guestCheck(state) {
      if (!process.argv.includes('--guest-check')) return;
      console.log(state);
      await new Promise((resolve, reject) => {
        const timeout = setTimeout(() => reject(new Error('guest status check timed out')), 12000);
        process.stdin.resume();
        process.stdin.once('data', () => {
          clearTimeout(timeout);
          process.stdin.pause();
          resolve();
        });
      });
    }
    await guestCheck('tick-confirmed');
    await page.locator('#draft').screenshot({path: 'build/huginn-clock.png'});

    // Losing the receipt channel alone must not stop the local clock.
    await page.route('**/tick', route => route.fulfill({status: 503}));
    await page.getByText(/无法向终端回传/).waitFor();
    const warning = page.locator('#window-warning');
    assert.ok(await warning.isHidden());
    await page.unroute('**/tick');
    await confirmed();
    await page.getByText(/每秒更新/).waitFor();

    // Leave POST /tick reachable. A page unable to poll the current window
    // must still stop sending evidence for the previous one.
    await page.route('**/draft.json', route => route.fulfill({status: 503}));
    await page.getByText(/无法连接 OriginOS 窗口服务/).waitFor();
    await page.getByText(/已暂停/).waitFor();
    const paused = (await read()).text;
    await guestCheck('paused');
    assert.equal((await read()).text, paused);
    const restored = confirmed();
    await page.unroute('**/draft.json');
    await restored;
    assert.ok(await warning.isHidden());
    assert.notEqual((await read()).text, paused);
    await guestCheck('restored');

    // Advance browser time through noon without changing the host clock.
    await page.clock.install({time: new Date(2026, 0, 1, 11, 59, 50)});
    await page.clock.pauseAt(new Date(2026, 0, 1, 11, 59, 59));
    await page.reload();
    await page.locator('#clock time').waitFor();
    assert.equal((await read()).text, '11:59:59');
    await page.clock.runFor(1000);
    const noon = await read();
    assert.equal(noon.text, '12:00:00');
    assert.deepEqual(noon.hands, [0, 0, 0]);

    // Inject a subsequent numeric draft through the normal polling response.
    const form = {revision: 20, title: 'Manual', theme: 'light',
      inputs: [{id: 'a', label: 'Amount', default: '1'}],
      actions: [{label: 'Calculate', formula: 'a'}]};
    let replacement = form;
    await page.route('**/draft.json', route => route.fulfill({json: replacement}));
    await page.clock.resume();
    await page.getByRole('button', {name: 'Calculate'}).waitFor();
    const field = page.getByLabel('Amount');
    await field.fill('42');
    assert.equal(await page.locator('#clock').isHidden(), true);
    const stopped = (await read()).text;
    await page.clock.fastForward(3000);
    assert.equal((await read()).text, stopped);
    replacement = {revision: 21, title: 'Unknown', clock: {source: 'missing'}};
    await page.getByText(/缺少受支持的时间源/).waitFor();
    assert.equal(await page.locator('#clock').isHidden(), true);
    assert.equal(await page.locator('#draft-title').textContent(), 'Manual');
    assert.equal(await field.inputValue(), '42');
    replacement = {...form, revision: 21, actions: [null]};
    await page.getByText(/公式按钮不完整/).waitFor();
    replacement = {...form, actions: [{label: 'Changed', formula: 'a+1'}]};
    await page.getByText(/内容发生冲突/).waitFor();
    replacement = {...form, revision: 19};
    await page.getByText(/已失效的旧窗口/).waitFor();
    replacement = {...form, title: 'Renamed'};
    await page.getByRole('heading', {name: 'Renamed'}).waitFor();
    assert.ok(await warning.isHidden());
    assert.equal(await field.inputValue(), '42');
    replacement = null;
    await page.locator('#draft').waitFor({state: 'hidden'});
    replacement = form;
    await page.getByText(/已失效的旧窗口/).waitFor();
    assert.ok(await page.locator('#draft').isHidden());
    assert.deepEqual(errors, []);
    console.log(JSON.stringify({start, end, noon, stopped, invalidSourceRejected: true, receipt: true,
      receiptFailureVisible: true, recovered: true, preservedInput: true, staleDraftRejected: true}));
  } finally {
    await browser.close();
  }
}

main().catch(error => { console.error(error); process.exitCode = 1; });
