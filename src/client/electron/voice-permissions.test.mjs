import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import assert from 'node:assert/strict';
import { limitPermissions } from './voice-permissions.mjs';

const url = 'https://studio.example.org/';
const details = { mediaTypes: ['audio'], isMainFrame: true, requestingUrl: url };

function fixture(local = false, macMedia, onPrompt, isEditor) {
  let request, check, prompted = 0, address = url, allow = true;
  const handlers = new Map();
  const webContents = Object.assign(new EventEmitter(), {
    mainFrame: { url }, getURL: () => address,
    ipc: { handle: (name, handler) => handlers.set(name, handler) },
  });
  let focused = true;
  const primary = Object.assign(new EventEmitter(), { webContents, isDestroyed: () => false, isFocused: () => focused });
  const session = {
    setPermissionRequestHandler(handler) { request = handler; },
    setPermissionCheckHandler(handler) { check = handler; },
  };
  const attach = limitPermissions(session, () => primary, u => u === url,
    { showMessageBox: async () => { prompted++; onPrompt?.(); return { response: allow ? 1 : 0 }; } }, local, macMedia, undefined, isEditor);
  if (macMedia) attach(webContents);
  return {
    prepare: (senderFrame = webContents.mainFrame) => handlers.get('studio:microphone')({ senderFrame }),
    finish: () => handlers.get('studio:microphone-finished')({ senderFrame: webContents.mainFrame }),
    navigate: () => webContents.emit('did-start-navigation', { isMainFrame: true, isSameDocument: false }),
    ask: (d = details, p = 'media', w = webContents) => new Promise(resolve => request(w, p, resolve, d)),
    check: (change = {}) => check(webContents, 'media', url, { ...details, mediaType: 'audio', ...change }),
    decline: () => { allow = false; },
    leave: () => { address = 'https://elsewhere.example.org'; },
    focus: value => { focused = value; if (value) primary.emit('focus'); else webContents.emit('blur'); },
    prompts: () => prompted,
  };
}

test('microphone permission requires consent for the focused Studio page on each request', async () => {
  const f = fixture();
  assert.equal(f.check(), false);
  assert.equal(await f.ask(), true);
  f.decline();
  assert.equal(await f.ask(), false);
  assert.equal(f.prompts(), 2);
  const g = fixture();
  const answer = g.ask();
  g.leave();
  assert.equal(await answer, false);
});

test('macOS consent follows Studio consent and still requires the original page', async () => {
  const requests = [];
  const mac = {
    getMediaAccessStatus: () => 'not-determined',
    async askForMediaAccess(kind) { requests.push(kind); return true; },
  };
  const declined = fixture(false, mac);
  declined.decline();
  assert.equal(await declined.ask(), false);
  assert.deepEqual(requests, []);
  const connected = fixture(false, mac);
  assert.equal(await connected.ask(), true);
  assert.deepEqual(requests, ['microphone']);
  const local = fixture(true, { ...mac, async askForMediaAccess() { local.leave(); return true; } });
  assert.equal(await local.ask(), false);
});

test('a system denial or restriction cannot be overridden by the Studio prompt', async () => {
  for (const status of ['denied', 'restricted', 'not-determined']) {
    const f = fixture(false, {
      getMediaAccessStatus: () => status,
      askForMediaAccess: async () => false,
    });
    assert.equal(await f.ask(), false);
    assert.equal(f.prompts(), status === 'not-determined' ? 1 : 2);
  }
});

test('a native sheet may briefly hold focus as it closes', async () => {
  const f = fixture(false, { getMediaAccessStatus: () => 'granted' }, () => {
    f.focus(false);
    setTimeout(() => f.focus(true), 10);
  });
  assert.equal(await f.ask(), true);
  f.focus(false);
  assert.equal(await f.ask(), false);
});

test('no other origin, frame, window, camera or display can prompt for voice access', async () => {
  const f = fixture();
  for (const change of [{ isMainFrame: false }, { requestingUrl: 'https://elsewhere.example.org' },
    { mediaTypes: [] }, { mediaTypes: ['audio', 'video'] }, { mediaTypes: ['video'] }, { mediaTypes: undefined }]) {
    assert.equal(await f.ask({ ...details, ...change }), false);
  }
  assert.equal(await f.ask(details, 'media', { getURL: () => url }), false);
  assert.equal(await f.ask(details, 'display-capture'), false);
  assert.equal(await f.ask(details, 'clipboard-sanitized-write'), false);
  assert.equal(await fixture(true).ask(details, 'clipboard-sanitized-write'), true);
  assert.equal(f.prompts(), 0);
});

test('a connected Mac can prompt before Chromium checks audio and approves only one capture', async () => {
  const requests = [];
  const f = fixture(false, {
    getMediaAccessStatus: () => 'not-determined',
    async askForMediaAccess(kind) { requests.push(kind); return true; },
  });
  assert.equal(f.check(), false);
  assert.equal(await f.prepare({ url }), 'unavailable');
  assert.equal(f.prompts(), 0);
  assert.equal(await f.prepare(), 'granted');
  assert.deepEqual(requests, ['microphone']);
  assert.equal(f.check(), true);
  assert.equal(f.check({ mediaType: 'video' }), false);
  assert.equal(f.check({ isMainFrame: false }), false);
  assert.equal(f.check({ requestingUrl: 'https://elsewhere.example.org' }), false);
  assert.equal(await f.ask({ ...details, mediaTypes: ['video'] }), false);
  assert.equal(await f.ask(), true);
  assert.equal(f.prompts(), 1);
  assert.equal(f.check(), false);
  f.decline();
  assert.equal(await f.ask(), false);
});

test('unused microphone approval ends on completion, navigation or loss of focus', async () => {
  const f = fixture(false, { getMediaAccessStatus: () => 'granted' });
  assert.equal(await f.prepare(), 'granted');
  f.finish();
  assert.equal(f.check(), false);
  assert.equal(await f.prepare(), 'granted');
  f.navigate();
  assert.equal(f.check(), false);
  assert.equal(await f.prepare(), 'granted');
  f.focus(false);
  assert.equal(await f.prepare(), 'focus');
  f.focus(true);
  assert.equal(f.check(), false);
  assert.equal(f.prompts(), 3);
});

test('a canceled Studio prompt, a Mac restriction and a denial are distinct', async () => {
  const f = fixture(false, { getMediaAccessStatus: () => 'denied' });
  f.decline();
  assert.equal(await f.prepare(), 'canceled');
  for (const status of ['denied', 'restricted']) {
    const g = fixture(false, { getMediaAccessStatus: () => status });
    assert.equal(await g.prepare(), status);
    assert.equal(g.check(), false);
  }
});

test('only the focused Studio window can paste into its packaged editor', async () => {
  const editor = 'http://drawing.localhost:43001/';
  const f = fixture(true, undefined, undefined, address => address === editor);
  const paste = (requestingUrl, isMainFrame = false) => f.ask({ requestingUrl, isMainFrame }, 'clipboard-read');
  assert.equal(await paste(editor), true);
  assert.equal(await paste(editor, true), false);
  assert.equal(await paste(url), false);
  assert.equal(await paste('http://preview.localhost:43002/'), false);
  f.focus(false);
  assert.equal(await paste(editor), false);
});
