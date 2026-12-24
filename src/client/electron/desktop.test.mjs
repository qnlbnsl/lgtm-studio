import assert from 'node:assert/strict';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { createDesktop } from './desktop.mjs';
import { PERSONAL, savedChoice } from './sites.mjs';

const one = 'https://one.example.org/', two = 'https://two.example.org/';
const settle = () => new Promise(resolve => setTimeout(resolve, 20));

function fixture(t, { dir, answers = [], refuse = new Set() } = {}) {
  if (!dir) {
    dir = mkdtempSync(join(tmpdir(), 'studio-desktop-'));
    t.after(() => rmSync(dir, { recursive: true, force: true }));
  }
  const calls = [], prompts = [], errors = [], exits = new Map(), started = [];
  const site = (key, extra) => ({ key, url: new URL(key ?? 'http://127.0.0.1:1/'), owns: address => URL.parse(address)?.origin === new URL(key ?? 'http://127.0.0.1:1/').origin,
    session: { async fetch() { throw new Error('offline'); } }, async close({ forget = true } = {}) { calls.push(`close ${key} ${forget}`); }, ...extra });
  const personal = { ...site('http://127.0.0.1:18878/'), key: PERSONAL, close: undefined };
  const stopping = new AbortController();
  const desktop = createDesktop({
    settings: { profile: 'local', role: 'single', url: new URL('http://127.0.0.1:18878'), serverURL: new URL('http://127.0.0.1:18877'), runnerDir: join(dir, 'native'), resources: dir, runnerFolder: folder => join(dir, folder) },
    choice: savedChoice(join(dir, 'studio.json')), signal: stopping.signal,
    dialog: { async showMessageBox(options) { prompts.push(options); return { response: answers.shift() ?? 0 }; }, showErrorBox: (_title, text) => errors.push(text) },
    choiceSite: async () => site(null), personalSite: () => personal,
    computer: async () => ({ hostName: 'fixture', hostKey: 'key' }), enrolled: async () => 'machine-1',
    open: async key => { calls.push('check ' + key); if (refuse.has(key)) throw new Error('This server is refused.'); return site(key); },
    show: async next => { calls.push('show ' + next.key); },
    startNative: async (chosen, onExit) => {
      const name = chosen.profile === 'local' ? PERSONAL : chosen.runnerURL;
      if (refuse.has(name)) throw new Error('This service is refused.');
      calls.push('start ' + name);
      started.push(chosen);
      exits.set(name, onExit);
      return { role: chosen.role, stop: async () => { calls.push('stop ' + name); } };
    },
  });
  return { desktop, dir, calls, prompts, errors, exits, started, refuse, stopping,
    command: (action, value) => desktop.command(desktop.active, action, value), take: () => calls.splice(0) };
}
const invitation = address => ({ address, token: 'lgtm1_fixture' });

test('nothing starts before the first choice, and the choice comes back after a restart', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  assert.deepEqual(f.take(), ['show null']);
  assert.deepEqual(await f.command('personal'), {});
  assert.deepEqual(f.take(), ['start personal', 'show personal', 'close null true']);
  const next = fixture(t, { dir: f.dir });
  await next.desktop.begin();
  assert.deepEqual(next.take(), ['start personal', 'show personal']);
});

test('a refused server leaves the open installation as it is', async t => {
  const f = fixture(t, { refuse: new Set([one]) });
  await f.desktop.begin();
  await f.command('personal');
  f.take();
  assert.deepEqual(await f.command('server', one), { error: 'This server is refused.' });
  assert.deepEqual(f.take(), ['check ' + one]);
  assert.equal(f.desktop.active.key, PERSONAL);
  assert.match((await f.command('server', 'http://127.0.0.1:18878/')).error, /is Personal/);
  assert.match((await f.command('server', 'one.example.org')).error, /full server address/);
  assert.deepEqual(f.take(), []);
});

test('a switch ends the session and keeps the services of both installations', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  await f.command('personal');
  await f.command('server', one);
  assert.deepEqual(await f.command('enroll', invitation('http://192.0.2.1:1')), {});
  f.take();
  await f.command('server', two);
  assert.deepEqual(f.take(), ['check ' + two, 'show ' + two, `close ${one} true`]);
  assert.deepEqual(f.desktop.running().map(item => item.key), [PERSONAL, one]);
  assert.equal((await f.command('list')).active, two);
});

test('a page of an installation that is no longer open cannot give commands', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  await f.command('server', one);
  const old = f.desktop.active;
  await f.command('server', two);
  f.take();
  for (const action of ['personal', 'stop', 'enroll']) assert.ok((await f.desktop.command(old, action, one)).error);
  assert.ok((await f.command('constructor')).error);
  assert.deepEqual(f.take(), []);
});

test('an enrollment is remembered only after it worked, and a retry uses the same folder', async t => {
  const f = fixture(t), address = 'http://192.0.2.1:1';
  await f.desktop.begin();
  assert.deepEqual(await f.command('computer'), {});
  await f.command('server', one);
  assert.equal((await f.command('computer')).runnerId, undefined);
  for (const bad of [undefined, {}, { address }, { token: 'x', address: 'file:///' }]) assert.ok((await f.command('enroll', bad)).error);
  f.refuse.add(address);
  assert.ok((await f.command('enroll', invitation(address))).error);
  const file = join(f.dir, 'studio.json');
  assert.deepEqual((await savedChoice(file).read()).runners, {});
  f.refuse.clear();
  assert.deepEqual(await f.command('enroll', invitation(address)), {});
  assert.equal(f.started[0].token, 'lgtm1_fixture');
  assert.deepEqual({ ...await f.command('computer') }, { hostName: 'fixture', hostKey: 'key', runnerId: 'machine-1', running: true });

  // After a restart the enrolled runner starts again, without a token.
  await savedChoice(file).change(saved => { saved.active = two; });
  const next = fixture(t, { dir: f.dir });
  await next.desktop.begin();
  await settle();
  assert.deepEqual(next.take(), ['check ' + two, 'show ' + two, 'start ' + address]);
  assert.equal(next.started[0].token, undefined);
  assert.equal(next.started[0].runnerDir, f.started[0].runnerDir);
});

test('a remembered server that does not answer asks again and still starts its runner', async t => {
  const f = fixture(t), address = 'http://192.0.2.1:1';
  await f.desktop.begin();
  await f.command('server', one);
  await f.command('enroll', invitation(address));
  const next = fixture(t, { dir: f.dir, refuse: new Set([one]) });
  await next.desktop.begin();
  await settle();
  assert.deepEqual(next.take(), ['check ' + one, 'show null', 'start ' + address]);
  assert.deepEqual((await next.command('list')).failure, { key: one, message: 'This server is refused.' });
});

test('stopping needs an answer, and a stopped installation stays stopped after a restart', async t => {
  const f = fixture(t, { answers: [0, 2] });
  await f.desktop.begin();
  await f.command('personal');
  f.take();
  assert.deepEqual(await f.command('stop', PERSONAL), { stopped: false });
  assert.deepEqual(f.take(), []);
  assert.deepEqual(f.prompts[0].buttons, ['Cancel', 'Clean exit', 'Stop now']);
  assert.deepEqual(await f.command('stop', PERSONAL), { stopped: true });
  assert.deepEqual(f.take(), ['show null', 'stop personal']);
  const next = fixture(t, { dir: f.dir });
  await next.desktop.begin();
  await settle();
  assert.deepEqual(next.take(), ['show null']);
});

test('quitting stops every installation and keeps them for the next launch', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  await f.command('personal');
  await f.command('server', one);
  await f.command('enroll', invitation('http://192.0.2.1:1'));
  f.take();
  await f.desktop.stopAll(() => f.stopping.abort());
  assert.deepEqual(f.take().sort(), [`close ${one} false`, 'stop http://192.0.2.1:1', 'stop personal']);
  const saved = await savedChoice(join(f.dir, 'studio.json')).read();
  assert.deepEqual([saved.active, saved.personal, saved.runners[one].on], [one, true, true]);
});

test('a service that ends by itself leaves the list', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  await f.command('personal');
  f.exits.get(PERSONAL)('The local server stopped.');
  assert.deepEqual(f.desktop.running(), []);
  assert.match(f.errors[0], /The local server stopped/);
});

test('an address of Personal does not open it a second time as a server', async t => {
  const f = fixture(t);
  await f.desktop.begin();
  f.take();
  for (const address of ['http://127.0.0.1:18878', 'http://localhost:18877', 'http://[::1]:18878/']) {
    assert.deepEqual(await f.command('server', address), { error: 'This address is Personal on this computer.' });
  }
  assert.deepEqual(f.take(), []);
});

test('a runner that starts in the background is the runner of its server, at any transport address', async t => {
  const f = fixture(t), address = 'http://192.0.2.1:1';
  await f.desktop.begin();
  await f.command('server', one);
  await f.command('enroll', invitation(address));
  await f.command('personal');
  const next = fixture(t, { dir: f.dir });
  await next.desktop.begin();
  await settle();
  const servers = async () => (await next.command('list')).items.filter(item => item.key !== PERSONAL).map(item => [item.key, item.running]);
  assert.deepEqual(await servers(), [[one, true]]);
  await next.command('server', one);
  await settle();
  assert.deepEqual(await servers(), [[one, true]]);
  assert.equal((await next.command('computer')).running, true);
  assert.equal(next.take().filter(call => call === 'start ' + address).length, 1);
});

test('a stopped runner stays stopped at a launch on its server, and starts when asked', async t => {
  const f = fixture(t, { answers: [2] }), address = 'http://192.0.2.1:1', file = join(f.dir, 'studio.json');
  await f.desktop.begin();
  await f.command('server', one);
  await f.command('enroll', invitation(address));
  assert.deepEqual(await f.command('stop', one), { stopped: true });
  assert.deepEqual(f.desktop.installations(), [{ key: one, name: 'one.example.org', running: false }]);
  for (const restart of [next => next.command('server', one), next => next.desktop.start(one)]) {
    const next = fixture(t, { dir: f.dir, answers: [2] });
    await next.desktop.begin();
    await settle();
    assert.deepEqual(next.take(), ['check ' + one, 'show ' + one]);
    assert.equal((await savedChoice(file).read()).runners[one].on, false);
    await restart(next);
    assert.deepEqual(next.take(), ['start ' + address]);
    assert.equal((await savedChoice(file).read()).runners[one].on, true);
    await next.command('stop', one);
  }
});

test('stopping Personal does not keep the other runners from starting', async t => {
  const f = fixture(t, { answers: [2] }), address = 'http://192.0.2.1:1';
  await f.desktop.begin();
  await f.command('server', one);
  await f.command('enroll', invitation(address));
  await f.command('personal');
  await f.command('stop', PERSONAL);
  const next = fixture(t, { dir: f.dir });
  await next.desktop.begin();
  await settle();
  assert.deepEqual(next.take(), ['show null', 'start ' + address]);
});
