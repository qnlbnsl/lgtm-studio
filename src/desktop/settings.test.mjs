import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { readSettings } from './settings.mjs';

function fixture(t) {
  const root = mkdtempSync(join(tmpdir(), 'studio profile '));
  t.after(() => rmSync(root, { force: true, recursive: true }));
  const options = { here: join(root, 'src/desktop'), userData: root, resources: join(root, 'bundle'), env: {} };
  mkdirSync(options.here, { recursive: true });
  return options;
}

test('fresh installs use native resources, including server-only and multi-node hosts', t => {
  const options = fixture(t);
  const fresh = readSettings(options);
  assert.equal(fresh.profile, 'local');
  assert.equal(fresh.role, 'single');
  assert.equal(fresh.url.hostname, '127.0.0.1');
  assert.equal(fresh.resources, options.resources);
  assert.ok(!fresh.passwordFile);
  for (const role of ['server', 'both']) {
    options.env.LGTM_DESKTOP_ROLE = role;
    const host = readSettings(options);
    assert.equal(host.role, role);
    assert.equal(host.data, fresh.data);
  }
});

test('existing development profiles and prebuilt image staging stay on Compose', t => {
  const options = fixture(t);
  const { userData, env } = options;
  const data = join(userData, 'single-node');
  mkdirSync(join(data, 'stack'), { recursive: true });
  const prior = readSettings(options);
  assert.equal(prior.profile, 'compose');
  assert.equal(prior.data, data);
  assert.equal(prior.passwordFile, join(data, 'website.password'));
  env.LGTM_DESKTOP_PROFILE = 'local';
  assert.notEqual(readSettings(options).data, data);
  const staged = fixture(t);
  mkdirSync(join(staged.userData, 'deploy'));
  writeFileSync(join(staged.userData, 'deploy/desktop.images'), 'fixture');
  assert.equal(readSettings(staged).profile, 'compose');
});

test('configured addresses keep their deep link and never start a server', t => {
  const options = fixture(t);
  writeFileSync(join(options.here, 'local.json'), JSON.stringify({ url: 'https://example.test/#/settings', certificate: 'pin' }));
  const configured = readSettings(options);
  assert.equal(configured.url.hash, '#/settings');
  assert.equal(configured.certificate, 'pin');
  assert.equal(configured.role, 'viewer');
  options.env.LGTM_DESKTOP_PROFILE = 'client';
  const client = readSettings(options);
  assert.equal(client.role, 'client');
  assert.equal(client.clientURL, 'https://example.test');
  options.env.LGTM_DESKTOP_URL = 'https://other.test';
  assert.notEqual(readSettings(options).clientDir, client.clientDir);
});

test('invalid, contradictory or incomplete choices never start a different workspace', t => {
  const options = fixture(t);
  for (const [profile, url] of [['client'], ['dedicated'], ['unknown'], ['local', 'https://example.test'], ['dedicated','file:///file'], ['client','https://s:p@example.test']]) {
    assert.throws(() => readSettings({ ...options, env: { LGTM_DESKTOP_PROFILE: profile, LGTM_DESKTOP_URL: url } }));
  }
});

test('installed apps use bundled programs and do not convert a saved Compose workspace', t => {
  const options = fixture(t);
  options.packaged = true;
  options.env.LGTM_DESKTOP_RESOURCES = join(options.userData, 'other');
  assert.equal(readSettings(options).resources, options.resources);
  mkdirSync(join(options.userData, 'single-node/stack'), { recursive: true });
  assert.throws(() => readSettings(options), /Docker Compose/);
  writeFileSync(join(options.userData, 'desktop.json'), JSON.stringify({ profile: 'local', role: 'server' }));
  assert.equal(readSettings(options).role, 'server');
});
