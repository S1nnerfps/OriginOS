// One private browser per job. Only the fixed entry point is ever fulfilled.
// The controlling process keeps stdin open for the lifetime of the session.
'use strict';
const path = require('node:path');
const os = require('node:os');
const readline = require('node:readline');
const entry = 'https://origin-program.invalid/';
const policy = [
  "sandbox allow-scripts", "default-src 'none'", "script-src 'unsafe-inline'",
  "style-src 'unsafe-inline'", "img-src data:", "base-uri 'none'",
  "form-action 'none'", "frame-ancestors 'none'", "worker-src 'none'"
].join('; ');

function chromium() {
  try { return require('playwright').chromium; }
  catch {
    // The desktop runtime also ships Playwright outside the project tree.
    return require(path.join(os.homedir(), '.cache', 'codex-runtimes', 'codex-primary-runtime',
      'dependencies', 'node', 'node_modules', 'playwright')).chromium;
  }
}

async function launch(source, visible, report) {
  const browser = await chromium().launch({
    ...(process.platform === 'win32' ? {channel: 'msedge'} : {}),
    headless: !visible, chromiumSandbox: true, timeout: 10000,
    args: ['--disable-background-networking', '--disable-extensions',
           '--force-webrtc-ip-handling-policy=disable_non_proxied_udp']
  });
  activeBrowser = browser;
  let result = 'failed';
  try {
    const ctx = await browser.newContext({offline:true, acceptDownloads:false,
      permissions:[], viewport:visible ? null : {width:1280,height:850}});
    const page = await ctx.newPage();
    let failure, served = false;
    let finish;
    const closed = new Promise(resolve => { finish = resolve; });
    function fail(reason) { failure ||= reason; finish(); }
    page.on('pageerror', () => fail('exception'));
    page.on('crash', () => fail('crash'));
    page.on('close', () => finish());
    page.on('download', () => fail('blocked'));
    page.on('dialog', dialog => { fail('blocked'); dialog.dismiss().catch(()=>{}); });
    page.on('framenavigated', frame => {
      if (frame !== page.mainFrame() || frame.url().split('#')[0] !== entry) fail('blocked');
    });
    ctx.on('page', () => fail('blocked'));
    await ctx.route('**/*', route => {
      if (served || route.request().url() !== entry || !route.request().isNavigationRequest()) {
        fail('blocked');
        return route.abort();
      }
      served = true;
      return route.fulfill({contentType:'text/html; charset=utf-8', body:source, headers:{
        'Content-Security-Policy':policy, 'X-DNS-Prefetch-Control':'off',
        'Referrer-Policy':'no-referrer', 'X-Content-Type-Options':'nosniff',
        'Permissions-Policy':'camera=(), microphone=(), geolocation=(), usb=(), display-capture=()'
      }});
    });
    await page.addInitScript(() => {
      // Raise a host-observable page exception on blocked resource loads.
      const raise = () => { throw new Error('Resource policy violation'); };
      window.addEventListener('securitypolicyviolation', raise, true);
      window.addEventListener('unhandledrejection', raise, true);
    });
    try {
      await page.goto(entry, {timeout:4500});
      await page.waitForTimeout(900);
      const content = await page.locator('body').evaluate(body =>
        !!body.innerText.trim() || !!body.querySelector('canvas,svg,img,input,button,textarea'),
        undefined, {timeout:2000});
      if (!content) fail('empty');
      if (!failure && visible) {
        report('running');
        await closed;
      }
      result = failure || (visible ? 'closed' : 'passed');
    } catch { result = failure || 'failed'; }
  } finally { await browser.close(); }
  return result;
}

const input = readline.createInterface({input:process.stdin});
const visible = process.argv[2] === 'run';
const send = state => process.stdout.write(state + '\n');
let timer, activeBrowser;
async function shutdown() {
  const fallback = setTimeout(() => process.exit(1), 2000);
  if (activeBrowser) await activeBrowser.close().catch(()=>{});
  clearTimeout(fallback);
  process.exit(0);
}
function deadline(ms) {
  clearTimeout(timer);
  timer = setTimeout(() => { send('timeout'); shutdown(); }, ms);
}
deadline(18000);
input.on('close', shutdown);
input.once('line', async line => {
  try {
    const source = JSON.parse(line);
    if (typeof source !== 'string' || Buffer.byteLength(source)>65536) throw Error();
    send(await launch(source, visible, state => { deadline(30*60*1000); send(state); }));
  } catch { send('unavailable'); }
  clearTimeout(timer);
  input.close();
});
