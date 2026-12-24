import assert from 'node:assert/strict';
import { mkdtemp, readFile, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { installedCopy, openAddons } from './addons.mjs';

const first = { version: '1.0.0', copy: 'a' };
async function folder(t) {
  const dir = await mkdtemp(join(tmpdir(), 'studio-addons-'));
  t.after(() => import('node:fs/promises').then(({ rm }) => rm(dir, { recursive: true })));
  return join(dir, 'addons.json');
}
const open = (file, options) => openAddons({ file, installed: first, resources: '/studio', env: { PATH: '/bin' }, platform: 'linux', ...options });

test('community add-ons are off on a new device, and the choice survives a restart', async t => {
  const file = await folder(t);
  let addons = await open(file);
  assert.deepEqual(await addons.command('status'), { on: false, reason: undefined });
  assert.equal((await addons.command('set', true)).on, true);
  addons = await open(file);
  assert.equal((await addons.command('status')).on, true);
  await addons.command('set', false);
  assert.equal((await (await open(file)).command('status')).on, false);
});

test('any other or unknown copy of Studio starts with community add-ons off', async t => {
  for (const installed of [{ version: '1.0.0', copy: 'b' }, { version: '1.1.0', copy: 'b' }, { version: '0.9.0', copy: 'b' },
    { version: '1.1.0', copy: 'a' }, { version: '1.0.0', copy: '' }]) {
    const file = await folder(t);
    await (await open(file)).command('set', true);
    // The reason stays until the person chooses, also after another restart.
    for (let i = 0; i < 2; i++) {
      assert.deepEqual(await (await open(file, { installed })).command('status'), { on: false, reason: 'reinstalled' }, JSON.stringify(installed));
    }
    const chosen = await open(file, { installed });
    assert.deepEqual(await chosen.command('set', true), { on: true, reason: undefined });
    assert.equal((await (await open(file, { installed })).command('status')).on, installed.copy !== '', 'an ordinary restart keeps the choice');
  }
});

test('two page loads that never became ready turn community add-ons off before the third', async t => {
  const file = await folder(t);
  await (await open(file)).command('set', true);
  assert.equal((await (await open(file)).command('status')).on, true);
  const second = await open(file);
  assert.equal((await second.command('status')).on, true);
  assert.deepEqual(await second.command('status'), { on: false, reason: 'failed' }, 'a page that crashed inside one start also counts');
  assert.deepEqual(await (await open(file)).command('status'), { on: false, reason: 'failed' });
});

test('a ready page and an ordinary close both clear the count', async t => {
  const file = await folder(t);
  await (await open(file)).command('set', true);
  for (const end of [addons => addons.command('ready'), addons => addons.closing()]) {
    for (let i = 0; i < 4; i++) {
      const addons = await open(file);
      assert.equal((await addons.command('status')).on, true);
      await end(addons);
    }
  }
});

test('a damaged switch is off', async t => {
  const file = await folder(t);
  await writeFile(file, '{"on":tru');
  assert.equal((await (await open(file)).command('status')).on, false);
  assert.equal(JSON.parse(await readFile(file, 'utf8')).on, false);
});

test('the desktop downloads through its own program, without its private settings', async t => {
  const file = await folder(t);
  const calls = [];
  let answer = '{"state":"current","list":"{}"}';
  const addons = await open(file, { env: { PATH: '/bin', LGTM_DESKTOP_PASSWORD_FILE: '/secret', LGTM_ADDONS_URL: 'off' },
    run: (program, args, options, done) => { calls.push([program, args, options.env]); done(null, answer); } });
  assert.deepEqual(await addons.command('list'), { state: 'current', list: '{}' });
  assert.deepEqual(calls.pop(), ['/studio/bin/lgtm-runner', ['addon', 'list'], { PATH: '/bin', LGTM_ADDONS_URL: 'off' }]);
  const gitLink = 'https://github.com/example/widget', commit = '1'.repeat(40), sha256 = 'a'.repeat(64);
  await addons.command('package', { gitLink });
  assert.deepEqual(calls.pop()[1], ['addon', 'package', gitLink]);
  await addons.command('package', { gitLink, commit, sha256 });
  assert.deepEqual(calls.pop()[1], ['addon', 'package', gitLink, commit, sha256]);
  for (const pin of [undefined, {}, { gitLink: 'file:///etc' }, { gitLink: '--help' }, { gitLink, commit: 'main', sha256 }, { gitLink, commit }]) {
    assert.ok((await addons.command('package', pin)).error);
  }
  assert.equal(calls.length, 0);
  assert.ok((await addons.command('constructor')).error);
  answer = '';
  assert.ok((await addons.command('list')).error);
});

test('the copy of an installation is named by its own file', async () => {
  const here = await installedCopy({ version: '1.0.0', appPath: import.meta.filename, env: {} });
  assert.match(here.copy, /^\d+-\d+$/);
  assert.deepEqual(await installedCopy({ version: '1.0.0', appPath: '/missing', env: {} }), { version: '1.0.0', copy: '' });
  assert.equal((await installedCopy({ version: '1.0.0', appPath: '/missing', env: { APPIMAGE: import.meta.filename } })).copy, here.copy);
});
