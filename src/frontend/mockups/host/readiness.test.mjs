import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { chromium } from '@playwright/test';

const pages = readFileSync(new URL('../site/assets/pages.js',import.meta.url));
const entry = '<script type="module" src="./entry.js"></script>';

test('saved pages wait for their existing entry and keep failed states incomplete', async t => {
  const browser = await chromium.launch({args:['--host-resolver-rules=MAP * ~NOTFOUND']});
  t.after(() => browser.close());
  async function open(module, scripts=entry, attributes='') {
    const page = await browser.newPage();
    const requests = [];
    await page.route('**/*', route => {
      const path = new URL(route.request().url()).pathname;
      requests.push(path);
      if (path === '/') return route.fulfill({contentType:'text/html', body:
        '<!doctype html><script src="./pages.js"></script><body '+attributes+'><div>Git</div>'+scripts+'</body>'});
      if (path === '/pages.js') return route.fulfill({contentType:'text/javascript',body:pages});
      if (path === '/entry.js') return route.fulfill({contentType:'text/javascript',body:module});
      return route.abort();
    });
    await page.goto('https://sample.invalid/');
    return {page, requests};
  }
  const ready = page => page.locator('body').getAttribute('data-state-ready');
  const {page,requests} = await open(`
    window.starts=(window.starts||0)+1;
    await new Promise(resolve=>window.resume=resolve);
    document.body.insertAdjacentHTML('beforeend','<button>Open</button>');
    requestAnimationFrame(()=>window.firstFrame=document.body.dataset.stateReady);
  `);
  assert.equal(await ready(page), 'false');
  assert.equal(await page.locator('body').innerText(), 'Git');
  await page.evaluate(() => window.resume());
  await page.waitForSelector('body[data-state-ready="true"]', {timeout:3000});
  assert.equal(await page.evaluate(() => window.firstFrame), 'false');
  assert.equal(await page.evaluate(() => window.starts), 1);
  assert.equal(requests.filter(p=>p==='/entry.js').length, 1);
  assert.equal(await page.locator('button').innerText(), 'Open');

  const failed = await open('await Promise.reject(new Error("sample failed"));');
  const frames = page => page.evaluate(() => new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
  await frames(failed.page);
  assert.equal(await ready(failed.page), 'false');
  assert.equal(failed.requests.filter(p=>p==='/entry.js').length, 1);
  for (const [scripts,attributes,expected] of [['','',null],[entry+entry,'',null],[entry,'data-state-ready="custom"','custom']]) {
    const sample = await open('',scripts,attributes);
    await frames(sample.page);
    assert.equal(await ready(sample.page), expected);
  }
});
