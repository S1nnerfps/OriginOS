// Replay an audited QEMU sample against the actual local display service.
const {chromium} = require('playwright');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const [url, report, out] = process.argv.slice(2);
if (!/^http:\/\/127\.0\.0\.1:\d+\/[\w-]+\/$/.test(url)) throw Error('local display required');
const rows = JSON.parse(fs.readFileSync(report,'utf8')).rows;
const sample = name => rows.find(r => r.case === name).draft;

(async () => {
  const browser = await chromium.launch(process.platform === 'win32' ? {channel:'msedge'} : {});
  try {
    const p = await browser.newPage({viewport:{width:980,height:760}});
    p.setDefaultTimeout(4500);
    const errors = [];
    p.on('pageerror', e => errors.push(e.message));
    let spec = sample('map');
    await p.route('**/draft.json', route => route.fulfill({json:spec}));
    await p.goto(url);
    const svg = p.locator('#vector svg');
    const shot = name => p.locator('#draft').screenshot({path:out+'/'+name+'.png'});
    await svg.waitFor();
    assert.deepEqual(await svg.locator('text').allTextContents(), ['输入','预测态','内核']);
    await shot('map');
    spec = sample('drag');
    const target = svg.locator('[data-drag]');
    await target.waitFor();
    const box = await target.boundingBox();
    await p.mouse.move(box.x+15,box.y+15);
    await p.mouse.down();
    await p.mouse.move(box.x+95,box.y+55,{steps:5});
    await p.mouse.up();
    assert.ok(Math.abs((await target.boundingBox()).x-box.x-80)<2);
    await shot('drag');
    spec = sample('ball');
    const circle = svg.locator('circle').first();
    await circle.waitFor();
    const pos = () => circle.evaluate(c=>[c.cx.baseVal.value,c.cy.baseVal.value]);
    const start = await pos();
    for(let i=0;i<25;i++){
      await p.waitForTimeout(110);
      const [x,y] = await pos();
      const ball = spec.vector.shapes.find(s=>s.velocity);
      const r = ball.p[2];
      assert.ok(x>=r && x<=640-r && y>=r && y<=360-r);
    }
    assert.notDeepEqual(await pos(),start);
    await svg.click();
    const held = await pos();
    await p.waitForTimeout(600);
    assert.deepEqual(await pos(),held);
    await shot('ball');
    await p.getByRole('button',{name:'继续'}).click();
    await p.waitForTimeout(250);
    assert.notDeepEqual(await pos(),held);
    spec = {...spec,revision:spec.revision+1,vector:{...spec.vector,shapes:[{kind:'script',p:[0,0],color:'#ffffff'}]}};
    await p.locator('#window-warning').waitFor();
    assert.equal(await svg.locator('script').count(),0);
    const frozen = await pos();
    await p.waitForTimeout(550);
    assert.deepEqual(await pos(),frozen);
    spec = sample('ball');
    await p.locator('#window-warning').waitFor({state:'hidden'});
    await p.waitForTimeout(250);
    assert.notDeepEqual(await pos(),frozen);
    spec = sample('clock');
    await p.locator('#clock').waitFor();
    assert.equal(await svg.count(),0);
    assert.deepEqual(errors,[]);
    console.log('PASS diagram, drag, bounce, pause, resume, invalid replacement, recovery, clock');
  } finally { await browser.close(); }
})().catch(e=>{console.error(e.message);process.exitCode=1;});
