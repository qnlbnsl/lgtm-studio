import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { chromium } from '@playwright/test';

test('capture probes serve the message module and own readiness until their report', async t => {
  const folder = await mkdtemp(join(tmpdir(), 'sample-probes-'));
  t.after(() => rm(folder, {recursive:true, force:true}));
  const output = join(folder, 'links.json');
  const browser = await chromium.launch();
  t.after(() => browser.close());

  for (const name of ['check-placements', 'start-check', 'list-links']) {
    await t.test(name, {timeout:20000}, async t => {
      const links = name === 'list-links';
      const listener = createServer().listen(0, '127.0.0.1');
      await once(listener, 'listening');
      const port = listener.address().port;
      await new Promise(resolve => listener.close(resolve));
      const args = [name + '.mjs', '--port', String(port)];
      if (links) args.push('--out', output);
      const host = spawn(process.execPath, args, {cwd:new URL('./', import.meta.url), stdio:['ignore','pipe','inherit']});
      t.after(() => host.kill());
      await Promise.race([once(host.stdout, 'data'), once(host, 'exit').then(() => assert.fail('Probe failed to start'))]);
      const origin = 'http://127.0.0.1:' + port;
      const module = await fetch(origin + '/assets/shared/chunks/website.messages.mjs');
      assert.equal(module.status, 200);
      assert.equal(module.headers.get('content-type'), 'text/javascript');
      await module.body.cancel();

      const page = await browser.newPage({viewport:{width:1280,height:800}});
      t.after(() => page.close());
      // Observe the exact point before pages.js sees DOMContentLoaded.
      await page.addInitScript(() => document.addEventListener('DOMContentLoaded', () => {
        window.beforeSample = document.body.dataset.stateReady;
      }));
      // End on a single report in each server, without navigating to the next job.
      await page.goto(origin + (links ? '/?at=2' : '/?check=0&count=1&first=1'));
      assert.equal(await page.evaluate(() => window.beforeSample), 'false');
      await page.waitForSelector('body[data-state-ready="true"]', {timeout:10000});
      if (links) {
        assert.match(await page.locator('body').innerText(), /^(next 3|done)$/);
        const reports = JSON.parse(await readFile(output, 'utf8'));
        assert.equal(reports.length, 1);
        assert.deepEqual(reports[0].problems, []);
      } else {
        const report = await page.evaluate(() => document.documentElement.style.getPropertyValue('--check'));
        const result = JSON.parse(report);
        assert.equal((result.results ?? result).length, 1);
        if (name === 'check-placements') assert.equal(result.results[0].result, 'no fault');
        else assert.deepEqual(result[0].slice(4), []);
      }
    });
  }
});
