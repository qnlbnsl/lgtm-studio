import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { attachConnect } from './connect.mjs';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';

function fixture(available = true, media = {}, server = 'https://studio.example.org', { root, discovery = {} } = {}) {
  const local = 'http://127.0.0.1:45678/';
  const frame = { url: local };
  let open, window, owned, fetches = 0;
  const isolated = {
    setPermissionCheckHandler(handler) { this.check = handler; }, setPermissionRequestHandler() {},
    async clearData() {},
    webRequest: { onBeforeSendHeaders(handler) { isolated.headers = handler; }, onBeforeRequest(filter, handler) { isolated.redirect = url => new Promise(answer => handler({ url }, answer)); } },
    async fetch(url, options) {
      fetches++;
      assert.equal(url, server + '/lgtm.v1.SessionService/GetServer');
      assert.equal(options.credentials, 'omit');
      assert.equal(options.redirect, 'error');
      return { ok: true, json: async () => ({ product: PRODUCT, contract: WEB_CONTRACT, services: available ? ['lgtm.v1.ProjectService'] : [], ...discovery }) };
    },
  };
  const primary = {
    isDestroyed: () => false, show() { this.visible = true; }, hide() { this.visible = false; }, focus() {},
    webContents: { mainFrame: frame, isDestroyed: () => false, ipc: { handle(_, handler) { open = handler; } } },
  };
  class BrowserWindow extends EventEmitter {
    constructor({ title, webPreferences }) {
      super();
      this.title = title;
      this.preferences = webPreferences;
      const handlers = new Map();
      this.webContents = Object.assign(new EventEmitter(), {
        setWindowOpenHandler() {}, getURL: () => this.url,
        ipc: { handle: (name, handler) => handlers.set(name, handler) },
        invoke: name => handlers.get(name)({ senderFrame: this.webContents.mainFrame }),
      });
      window = this;
    }
    isDestroyed() { return false; }
    isFocused() { return true; }
    loadURL(url) { this.url = url; this.webContents.mainFrame = { url }; }
    show() {}
    destroy() { this.emit('closed'); }
  }
  attachConnect(primary, { ...media, root, BrowserWindow, attachBrowser(child, matches, target, loopback) {
    assert.equal(child, window);
    assert.equal(matches(local), false);
    assert.equal(target.origin, server);
    assert.equal(matches(server + '/design'), !loopback);
    owned = loopback;
    child.browser = true;
  }, session: { fromPartition: () => isolated } }, url => url === local, new AbortController().signal);
  return { connect: (url, senderFrame = frame) => open({ senderFrame }, url), primary, isolated,
    child: () => window, owned: () => owned, calls: () => fetches };
}

test('only Personal can open an isolated Studio origin without forwarding its credentials', async () => {
  const f = fixture();
  const url = 'https://studio.example.org/';
  for (const bad of ['file:///tmp', 'https://user@studio.example.org/', url + '?x', url + '#x', 'http://127.0.0.1:45678/']) {
    assert.equal(await f.connect(bad), false);
  }
  assert.equal(await f.connect(url, { url }), false);
  assert.equal(f.calls(), 0);
  assert.equal(await f.connect(url), true);
  const child = f.child();
  assert.equal(child.preferences.session, f.isolated);
  assert.match(child.preferences.preload, /connected-browser\.cjs$/);
  assert.equal(child.browser, true);
  assert.equal(child.preferences.nodeIntegration, false);
  assert.equal(child.preferences.sandbox, true);
  assert.equal(f.primary.visible, false);
  child.destroy();
  assert.equal(f.primary.visible, true);
});

test('a server without Studio discovery does not replace Personal', async () => {
  const f = fixture(false);
  assert.equal(await f.connect('https://studio.example.org/'), false);
  assert.equal(f.calls(), 1);
  assert.equal(f.child(), undefined);
});

test('the connected Mac preload reaches the isolated server window for voice consent', async () => {
  const prompts = [];
  const f = fixture(true, {
    dialog: { async showMessageBox(win, options) {
      assert.equal(win, f.child());
      prompts.push(options.detail);
      return { response: 1 };
    } },
    macMedia: {
      getMediaAccessStatus: () => 'not-determined',
      async askForMediaAccess(kind) { prompts.push(kind); return true; },
    },
  });
  const url = 'https://studio.example.org/';
  assert.equal(await f.connect(url), true);
  const win = f.child();
  const page = {};
  runInNewContext(readFileSync(win.preferences.preload, 'utf8'), {
    process: { isMainFrame: true, platform: 'darwin' }, isSecureContext: true, location: new URL(url),
    require: () => ({
      contextBridge: { exposeInMainWorld: (key, value) => { page[key] = value; } },
      ipcRenderer: { invoke: win.webContents.invoke },
    }),
  });
  assert.equal(page.studioConnect, undefined);
  const check = () => f.isolated.check(win.webContents, 'media', url,
    { isMainFrame: true, requestingUrl: url, mediaType: 'audio' });
  assert.equal(check(), false);
  assert.equal(await page.studioVoice.requestMicrophone(), 'granted');
  assert.deepEqual(prompts, ['https://studio.example.org', 'microphone']);
  assert.equal(check(), true);
  await page.studioVoice.finish();
  assert.equal(check(), false);
});

test('a plain HTTP network server opens at a loopback address and still names itself', async t => {
  const prompts = [];
  const server = 'http://192.0.2.9:8790';
  const f = fixture(true, {
    dialog: { async showMessageBox(_win, options) { prompts.push(options.detail); return { response: 0 }; } },
    macMedia: { getMediaAccessStatus: () => 'not-determined' },
  }, server);
  assert.equal(await f.connect(server + '/'), true);
  const win = f.child();
  t.after(() => win.destroy());
  assert.match(win.url, /^http:\/\/127\.0\.0\.1:\d+\/$/);
  assert.equal(win.title, 'LGTM Studio · ' + server);
  assert.deepEqual(win.preferences.additionalArguments, ['--studio-server=192.0.2.9:8790']);
  assert.equal(f.owned()(win.url), true);
  assert.equal(f.owned()(server + '/'), false);

  // A preview frame names another port of the server. It loads at that port's own loopback address.
  const frame = (await f.isolated.redirect(server.replace('8790', '8830') + '/frame?key=k')).redirectURL;
  assert.match(frame, /^http:\/\/127\.0\.0\.1:\d+\/frame\?key=k$/);
  assert.notEqual(new URL(frame).origin, new URL(win.url).origin);
  assert.equal(f.owned()(frame), true);
  assert.deepEqual(await f.isolated.redirect('http://elsewhere.example/'), {});
  assert.deepEqual(await f.isolated.redirect(win.url), {});

  // A redirect would make the frame cross-site and cost it its cookie, so the frame navigates itself.
  const navigate = (url, isMainFrame = false) => new Promise(resolve => {
    const event = { url, isMainFrame, prevented: false, preventDefault() { this.prevented = true; },
      frame: { async executeJavaScript(code) { resolve([event.prevented, code]); } } };
    win.webContents.emit('will-frame-navigate', event);
    if (!event.prevented) resolve([false]);
  });
  assert.deepEqual(await navigate(server.replace('8790', '8830') + '/frame?key=k'), [true, `location.replace(${JSON.stringify(frame)})`]);
  assert.deepEqual(await navigate('http://elsewhere.example/'), [false]);
  assert.deepEqual(await navigate(frame), [false]);
  assert.deepEqual(await navigate(server + '/', true), [false]);

  // The loopback page is a secure context, so the preload offers consent, and the prompt names the server.
  const page = {};
  runInNewContext(readFileSync(win.preferences.preload, 'utf8'), {
    process: { isMainFrame: true, platform: 'darwin', argv: ['electron', ...win.preferences.additionalArguments] },
    isSecureContext: true, location: new URL(win.url),
    require: () => ({
      contextBridge: { exposeInMainWorld: (key, value) => { page[key] = value; } },
      ipcRenderer: { invoke: win.webContents.invoke },
    }),
  });
  assert.equal(page.studioServer.host, '192.0.2.9:8790');
  assert.equal(await page.studioVoice.requestMicrophone(), 'canceled');
  assert.deepEqual(prompts, [server]);

  win.destroy();
  assert.deepEqual(await f.isolated.redirect(server + '/'), {});
});

test('Connect refuses another product or revision before it leaves Personal', async () => {
  for (const discovery of [{ product: 'other' }, { product: undefined }, { contract: WEB_CONTRACT - 1 }, { contract: undefined }]) {
    const f = fixture(true, {}, 'https://studio.example.org', { discovery });
    assert.equal(await f.connect('https://studio.example.org/'), false);
    assert.equal(f.child(), undefined);
  }
});

test('the packaged interface opens a secure server from loopback', async t => {
  const f = fixture(true, {}, 'https://studio.example.org', { root: import.meta.dirname });
  assert.equal(await f.connect('https://studio.example.org/'), true);
  t.after(() => f.child().destroy());
  assert.match(f.child().url, /^http:\/\/127\.0\.0\.1:\d+\/$/);
  assert.equal(f.child().title, 'LGTM Studio · https://studio.example.org');
  const cookie = url => { let sent; f.isolated.headers({ url, requestHeaders: { Cookie: '__Host-lgtm_session=s; theme=dark' } }, ({ requestHeaders }) => { sent = requestHeaders.Cookie; }); return sent; };
  assert.equal(cookie(f.child().url + 'lgtm.v1.SessionService/GetServer'), '__Host-lgtm_session=s; theme=dark');
  assert.equal(cookie(f.child().url.replace('http', 'ws') + 'lgtm.v1.Voice/Call'), '__Host-lgtm_session=s; theme=dark');
  assert.equal(cookie('http://127.0.0.1:1/'), 'theme=dark');
  assert.deepEqual(f.child().preferences.additionalArguments, ['--studio-server=studio.example.org']);
});

test('without a packaged interface, a secure server opens at its own address', async () => {
  const f = fixture();
  assert.equal(await f.connect('https://studio.example.org/'), true);
  assert.equal(f.child().url, 'https://studio.example.org/');
  assert.deepEqual(f.child().preferences.additionalArguments, []);
  assert.equal(f.owned(), undefined);
  assert.equal(f.isolated.redirect, undefined);
});
