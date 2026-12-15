import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { sitePermissions } from './browser-trust.mjs';

test('read permission stays on the granted host, protocol and port unless subdomains are explicit', () => {
  const rules = sitePermissions();
  const site = new URL('https://example.org:8443/news');
  rules.allow(site, false, false);
  assert.equal(rules.allows(new URL('/another', site)), true);
  assert.equal(rules.allows(new URL('https://more.example.org:8443/')), false);
  rules.allow(site, true, false);
  assert.equal(rules.allows(new URL('https://more.example.org:8443/')), true);
  for (const raw of ['https://notexample.org:8443/', 'https://more.example.org/', 'https://example.org.evil:8443/', 'http://example.org:8443/']) {
    assert.equal(rules.allows(new URL(raw)), false, raw);
  }
  rules.reset();
  assert.equal(rules.allows(site), false);
});

test('the desktop remembers approved sites per Studio server and can forget them', t => {
  const dir = mkdtempSync(join(tmpdir(), 'studio-browser-trust-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const rules = sitePermissions(dir, 'personal');
  const site = new URL('https://example.org/');
  const local = new URL('http://127.0.0.1:4179/');
  assert.equal(rules.allows(local), false);
  rules.allow(site, false, true);
  rules.setLocal(true);
  const reopened = sitePermissions(dir, 'personal');
  assert.equal(reopened.allows(site), true);
  assert.equal(reopened.allows(local), true);
  assert.equal(reopened.allows(new URL('http://localhost.evil:4179/')), false);
  assert.equal(sitePermissions(dir, 'connected').allows(site), false);
  assert.equal(sitePermissions(dir, 'connected').allows(local), false);
  reopened.forget();
  assert.equal(rules.allows(site), false);
  assert.equal(rules.allows(local), false);
});
