import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { attachConnect } from './connect.mjs';

function fixture(available = true, media = {}) {
  const local = 'http://127.0.0.1:45678/';
  const frame = { url: local };
  let open, window, fetches = 0;
  const isolated = {
    setPermissionCheckHandler(handler) { this.check = handler; }, setPermissionRequestHandler() {},
    async clearData() {},
    async fetch(url, options) {
      fetches++;
      assert.equal(url, 'https://studio.example.org/lgtm.v1.SessionService/GetServer');
      assert.equal(options.credentials, 'omit');
      assert.equal(options.redirect, 'error');
      return { ok: true, json: async () => ({ services: available ? ['lgtm.v1.ProjectService'] : [] }) };
    },
  };
  const primary = {
    isDestroyed: () => false, show() { this.visible = true; }, hide() { this.visible = false; }, focus() {},
    webContents: { mainFrame: frame, isDestroyed: () => false, ipc: { handle(_, handler) { open = handler; } } },
  };
  class BrowserWindow extends EventEmitter {
    constructor({ webPreferences }) {
      super();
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
  attachConnect(primary, { ...media, BrowserWindow, attachBrowser(child, matches) {
    assert.equal(child, window);
    assert.equal(matches(local), false);
    assert.equal(matches('https://studio.example.org/design'), true);
    child.browser = true;
  }, session: { fromPartition: () => isolated } }, url => url === local, new AbortController().signal);
  return { connect: (url, senderFrame = frame) => open({ senderFrame }, url), primary, isolated,
    child: () => window, calls: () => fetches };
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
