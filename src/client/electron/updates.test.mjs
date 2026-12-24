import assert from 'node:assert/strict';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { newer, watchUpdates } from './updates.mjs';

function fixture(t) {
  const appPath = mkdtempSync(join(tmpdir(), 'studio-updates-'));
  const stop = new AbortController();
  t.after(() => { stop.abort(); rmSync(appPath, { recursive: true, force: true }); });
  const f = { offers: [], opened: [], restarts: 0, latest: 'v1.2.0', install: version => writeFileSync(join(appPath, 'package.json'), JSON.stringify({ version })) };
  f.install('1.2.0');
  f.watch = () => watchUpdates({ version: '1.2.0', appPath, signal: stop.signal, changed: offer => f.offers.push(offer),
    openExternal: async url => f.opened.push(url), restart: async () => { f.restarts++; },
    fetch: async (_url, options) => {
      assert.equal(options.credentials, 'omit');
      if (!f.latest) throw new Error('offline');
      return { ok: true, json: async () => ({ tag_name: f.latest }) };
    } });
  return f;
}
const settle = () => new Promise(resolve => setTimeout(resolve, 20));

test('only a later version of three numbers is newer', () => {
  assert.equal(newer('1.10.0', '1.9.9'), true);
  assert.equal(newer('2.0.0', '1.9.9'), true);
  for (const version of ['1.2.0', '1.1.9', undefined, 'undefined', '1.3.0-rc1', '1.3']) assert.equal(newer(version, '1.2.0'), false);
});

test('a new release is offered once, opens its page, and stays quiet after Later', async t => {
  const f = fixture(t), updates = f.watch();
  await settle();
  assert.deepEqual(f.offers, []);
  f.latest = 'v1.3.0';
  await updates.check(); await updates.check();
  assert.deepEqual(f.offers, [{ version: '1.3.0', installed: false }]);
  await updates.accept();
  assert.deepEqual(f.opened, ['https://github.com/qnlbnsl/lgtm-studio/releases/tag/v1.3.0']);
  updates.later();
  await updates.check();
  assert.deepEqual(f.offers.slice(1), [undefined]);
  f.latest = 'v1.4.0';
  await updates.check();
  assert.equal(f.offers.at(-1).version, '1.4.0');
});

test('files that an installer replaced offer a restart, also without a network', async t => {
  const f = fixture(t), updates = f.watch();
  await settle();
  f.latest = undefined;
  f.install('1.3.0');
  await updates.check();
  assert.deepEqual(f.offers, [{ version: '1.3.0', installed: true }]);
  await updates.accept();
  assert.equal(f.restarts, 1);
  assert.deepEqual(f.opened, []);
});
