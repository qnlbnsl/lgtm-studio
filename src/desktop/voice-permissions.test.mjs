import { test } from 'node:test';
import assert from 'node:assert/strict';
import { limitPermissions } from './voice-permissions.mjs';

const url = 'https://studio.example.org/';
const details = { mediaTypes: ['audio'], isMainFrame: true, requestingUrl: url };

function fixture(local = false) {
  let request, check, prompted = 0, address = url, allow = true;
  const webContents = { getURL: () => address };
  const primary = { webContents, isDestroyed: () => false, isFocused: () => true };
  const session = {
    setPermissionRequestHandler(handler) { request = handler; },
    setPermissionCheckHandler(handler) { check = handler; },
  };
  limitPermissions(session, () => primary, u => u === url,
    { showMessageBox: async () => { prompted++; return { response: allow ? 1 : 0 }; } }, local);
  return {
    ask: (d = details, p = 'media', w = webContents) => new Promise(resolve => request(w, p, resolve, d)),
    check: () => check(webContents, 'media', url, details),
    decline: () => { allow = false; },
    leave: () => { address = 'https://elsewhere.example.org'; },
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
