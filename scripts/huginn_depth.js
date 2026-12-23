// Test only the fixed OriginOS renderer. Never inject provider source into it.
const {chromium} = require('playwright');
const path = require('node:path');

async function main() {
  const [url, folder, label] = process.argv.slice(2);
  if (!/^http:\/\/127\.0\.0\.1:\d+\/[\w-]+\/$/.test(url) ||
      folder !== 'huginn-depth' || !/^\w+$/.test(label)) throw Error('invalid session');
  const browser = await chromium.launch(process.platform === 'win32' ? {channel:'msedge'} : {});
  try {
    const page = await browser.newPage();
    page.setDefaultTimeout(5000);
    await page.goto(url);
    await page.locator('#actions button').first().waitFor();
    const fields = await page.locator('#fields input').all();
    const buttons = await page.locator('#actions button').all();
    const samples = [];
    for (const value of ['0', '32', '100', '212', '-40', 'oops']) {
      for (const field of fields) await field.fill(value);
      for (const button of buttons) {
        const reply = page.waitForResponse(r => r.url() === url + 'calculate');
        await button.click();
        const response = await reply;
        const result = await response.json();
        await page.waitForFunction(s => document.querySelector('#result').textContent === s,
                                   result.result ?? result.error);
        samples.push({value, action:await button.textContent(), status:response.status(), ...result});
      }
      if (value === '100') await page.locator('#draft').screenshot({
        path: path.join('build', folder, label + '.png')
      });
    }
    console.log(JSON.stringify(samples));
  } finally {
    await browser.close();
  }
}
main().catch(() => {process.exitCode = 1;});
