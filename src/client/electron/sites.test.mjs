import assert from 'node:assert/strict';
import { mkdtempSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import { PERSONAL, openServer, runnerFolder, savedChoice, serverAddress } from './sites.mjs';

const secure = 'https://studio.example.org/';

function fixture({ server = secure, discovery = {}, ...options } = {}) {
  const calls = { fetches: 0, cleared: 0, emptied: 0 };
  const ses = {
    setPermissionCheckHandler(handler) { this.check = handler; }, setPermissionRequestHandler() {},
    async clearData() { calls.cleared++; },
    async clearCache() { calls.emptied++; },
    webRequest: { onBeforeSendHeaders(handler) { ses.headers = handler; },
      onBeforeRequest(_filter, handler) { ses.redirect = url => new Promise(answer => handler({ url }, answer)); } },
    async fetch(url, options) {
      calls.fetches++;
      assert.equal(url, server + 'lgtm.v1.SessionService/GetServer');
      assert.equal(options.credentials, 'omit');
      assert.equal(options.redirect, 'error');
      return { ok: true, json: async () => ({ product: PRODUCT, contract: WEB_CONTRACT, services: ['lgtm.v1.ProjectService'], ...discovery }) };
    },
  };
  let win;
  const open = () => openServer(server, { session: { fromPartition(name, { cache } = { cache: true }) { calls.partition = name; calls.cache = cache; return ses; } },
    currentWindow: () => win, signal: new AbortController().signal, ...options });
  return { open, ses, calls, show: value => { win = value; } };
}

test('only an address without credentials, a query or a fragment names a server', () => {
  for (const bad of [undefined, 7, '', 'file:///tmp', 'studio.example.org', 'https://user@studio.example.org/', secure + '?x', secure + '#x', secure + 'a'.repeat(2048)]) {
    assert.equal(serverAddress(bad), undefined);
  }
  assert.equal(serverAddress('https://Studio.example.org'), secure);
  assert.equal(serverAddress('http://192.0.2.9:8790/base'), 'http://192.0.2.9:8790/base/');
});

test('a server is checked without a credential before anything opens', async () => {
  for (const discovery of [{ product: 'other' }, { product: undefined }, { contract: WEB_CONTRACT - 1 }, { contract: undefined }, { services: [] }, { services: undefined }]) {
    const f = fixture({ discovery });
    await assert.rejects(f.open());
    assert.equal(f.calls.fetches, 1);
    assert.equal(f.ses.headers, undefined);
  }
  const down = fixture();
  down.ses.fetch = async () => { throw new Error('private-fixture-value'); };
  await assert.rejects(down.open(), /could not reach this server/);
});

test('each server keeps a session of its own, and leaving it clears that session', async () => {
  const f = fixture(), g = fixture({ server: 'https://other.example.org/' });
  const site = await f.open();
  await g.open();
  assert.match(f.calls.partition, /^persist:studio-server-[a-f0-9]{64}$/);
  assert.notEqual(f.calls.partition, g.calls.partition);
  assert.equal(site.owns(secure + 'design'), true);
  assert.equal(site.owns('https://other.example.org/'), false);
  await site.close({ forget: false });
  assert.equal(f.calls.cleared, 0);
  await site.close();
  assert.equal(f.calls.cleared, 1);
});

test('the files of recorded pages stay in the cache of a server\'s session, which starts empty', async () => {
  const f = fixture();
  await f.open();
  assert.equal(f.calls.cache, true);
  assert.equal(f.calls.emptied, 1);
});

test('the packaged interface opens a secure server from loopback and forwards only its own cookie', async t => {
  const f = fixture({ root: import.meta.dirname });
  const site = await f.open();
  t.after(() => site.close());
  assert.match(site.url.href, /^http:\/\/127\.0\.0\.1:\d+\/$/);
  assert.equal(site.server.href, secure);
  const cookie = url => { let sent; f.ses.headers({ url, requestHeaders: { Cookie: '__Host-lgtm_session=s; theme=dark' } }, ({ requestHeaders }) => { sent = requestHeaders.Cookie; }); return sent; };
  assert.equal(cookie(site.url.href + 'lgtm.v1.SessionService/GetServer'), '__Host-lgtm_session=s; theme=dark');
  assert.equal(cookie(site.url.href.replace('http', 'ws') + 'lgtm.v1.Voice/Call'), '__Host-lgtm_session=s; theme=dark');
  assert.equal(cookie('http://127.0.0.1:1/'), 'theme=dark');
});

test('a plain HTTP server opens at loopback, and microphone consent names the server', async t => {
  const prompts = [], server = 'http://192.0.2.9:8790/';
  const f = fixture({ server,
    dialog: { async showMessageBox(_win, options) { prompts.push(options.detail); return { response: 1 }; } },
    macMedia: { getMediaAccessStatus: () => 'not-determined', async askForMediaAccess(kind) { prompts.push(kind); return true; } } });
  const site = await f.open();
  t.after(() => site.close());

  // A preview frame names another port of the server. It loads at that port's own loopback address.
  const frame = (await f.ses.redirect('http://192.0.2.9:8830/frame?key=k')).redirectURL;
  assert.match(frame, /^http:\/\/127\.0\.0\.1:\d+\/frame\?key=k$/);
  assert.equal(site.owns(frame), false);
  assert.equal(site.loopback.owns(frame), true);
  assert.deepEqual(await f.ses.redirect('http://elsewhere.example/'), {});

  const handlers = new Map(), page = {};
  const host = { mainFrame: { url: site.url.href }, getURL: () => site.url.href, on() {}, ipc: { handle: (name, handler) => handlers.set(name, handler) } };
  f.show({ webContents: host, isDestroyed: () => false, isFocused: () => true });
  site.attachMicrophone(host);
  runInNewContext(readFileSync(join(import.meta.dirname, 'connected-browser.cjs'), 'utf8'), {
    process: { isMainFrame: true, platform: 'darwin', argv: ['--studio-server=192.0.2.9:8790', '--studio-site=server'] },
    isSecureContext: true, location: site.url,
    require: () => ({ contextBridge: { exposeInMainWorld: (key, value) => { page[key] = value; } },
      ipcRenderer: { invoke: name => handlers.get(name)({ senderFrame: host.mainFrame }) } }),
  });
  assert.equal(page.studioServer.host, '192.0.2.9:8790');
  assert.equal(page.studioDesktop.site, 'server');
  assert.equal(page.studioDesktop.command('quit'), undefined);
  assert.equal(await page.studioVoice.requestMicrophone(), 'granted');
  assert.deepEqual(prompts, ['http://192.0.2.9:8790', 'microphone']);
  assert.equal(f.ses.check(host, 'media', site.url.href, { isMainFrame: true, requestingUrl: site.url.href, mediaType: 'audio' }), true);
});

test('the choice survives a restart in a private file, and a damaged file asks again', async t => {
  const dir = mkdtempSync(join(tmpdir(), 'studio-choice-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, 'studio.json'), folder = runnerFolder(secure);
  assert.deepEqual(await savedChoice(file).read(), { active: null, personal: false, runners: {} });
  const choice = savedChoice(file);
  await Promise.all([
    choice.change(saved => { saved.active = secure; }),
    choice.change(saved => { saved.personal = true; saved.runners[secure] = { address: 'http://192.0.2.9:8791', folder, on: true }; }),
  ]);
  assert.deepEqual(await savedChoice(file).read(), { active: secure, personal: true, runners: { [secure]: { address: 'http://192.0.2.9:8791', folder, on: true } } });
  if (process.platform !== 'win32') assert.equal(statSync(file).mode & 0o777, 0o600);
  assert.deepEqual(readdirSync(dir), ['studio.json']);

  writeFileSync(file, '{');
  assert.equal((await savedChoice(file).read()).active, null);
  writeFileSync(file, JSON.stringify({ active: 'file:///x', personal: 'yes', runners: { [secure]: { address: secure, folder: '../escape' } } }));
  assert.deepEqual(await savedChoice(file).read(), { active: null, personal: false, runners: {} });
  writeFileSync(file, JSON.stringify({ active: PERSONAL }));
  assert.equal((await savedChoice(file).read()).active, PERSONAL);
});
