// A minimal Studio parent and the actual desktop forwarder. The editor service
// in the Go fixture is unreachable, so no asset can come from a display port.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFile, writeFile } from 'node:fs/promises';
import { chromium } from '@playwright/test';
import { fingerprint, openLoopback } from '../../../../client/electron/loopback.mjs';
import { relayFrame } from '../../../../client/ui/src/server/display.ts';

const [, , target, pin, repositoryId, file, original, root] = process.argv;
const bridge = openLoopback(new URL(target), {
  editorRoot: process.env.LGTM_TEST_EDITOR_ROOT, trust: cert => fingerprint(cert) === pin,
  root,
});
const browser = await chromium.launch({ args: ['--enable-unsafe-swiftshader'] });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  page.setDefaultTimeout(90_000);
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()); });
  const downloads = [];
  page.on('download', d => downloads.push(d.suggestedFilename()));
  await writeFile(root + '/index.html', '<button>Design</button>');
  await page.goto(await bridge.local(target));
  await page.exposeFunction('openFrame', async (path, kind) => (await bridge.openFrame(path, kind)).url);
  await page.addScriptTag({ content: relayFrame.toString() });
  await page.evaluate(repositoryId => {
    window.studioFrames = { open: window.openFrame };
    document.querySelector('button').onclick = async () => {
      window.clicked = performance.timeOrigin + performance.now();
      const response = await fetch('/lgtm.v1.MockupService/OpenDesignEditor', {
        method: 'POST', headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' },
        body: JSON.stringify({ repositoryId }),
      });
      if (!response.ok) throw Error(await response.text());
      const { frame } = await response.json();
      const editor = document.createElement('iframe');
      editor.width = 1400;
      editor.height = 850;
      editor.sandbox = 'allow-scripts allow-popups allow-forms allow-same-origin allow-downloads';
      editor.allow = 'clipboard-read; clipboard-write';
      editor.referrerPolicy = 'no-referrer';
      if (!frame.relayPath) throw Error('Missing relay path');
      editor.src = await window.relayFrame(frame.relayPath, new AbortController().signal, new URL(frame.url));
      if (!new URL(editor.src).hostname.endsWith('.localhost')) throw Error('No desktop origin');
      window.onmessage = event => {
        if (event.source === editor.contentWindow && event.origin === new URL(editor.src).origin &&
            event.data.type === 'lgtm-design-dirty') window.dirty = event.data.dirty;
      };
      document.body.replaceChildren(editor);
    };
  }, repositoryId);
  const drawing = page.waitForResponse(r => r.url().includes('/files/app.fig') && r.request().method() === 'GET');
  await page.locator('button').click();
  const read = await drawing;
  assert.equal(read.status(), 200);
  assert.equal(read.headers().etag, '"' + original + '"');
  const editor = read.frame();
  const layer = editor.locator('[data-test-id="layers-item"]').first();
  // The layer list becomes interactive before the whole canvas has finished
  // rendering. A Save at this point must still use the checkout binding.
  await layer.click();
  await page.waitForFunction(() => window.dirty === false);
  const timing = await editor.evaluate(clicked => {
    const [file] = performance.getEntriesByType('resource').filter(r => r.name.includes('/files/app.fig'));
    const offset = performance.timeOrigin - clicked;
    return { frame: offset, fileStart: offset + file.startTime, fileEnd: offset + file.responseEnd,
      selected: offset + performance.now(), bytes: file.decodedBodySize };
  }, await page.evaluate(() => window.clicked));
  console.log('Milliseconds from Design click', timing);
  await page.keyboard.press('ArrowRight');
  await page.waitForFunction(() => window.dirty === true);
  console.log('First edit in milliseconds', await page.evaluate(() => performance.timeOrigin + performance.now() - window.clicked));
  const save = page.waitForResponse(r => r.request().method() === 'PUT');
  await page.keyboard.press('Control+s');
  const saved = await save;
  assert.equal(saved.status(), 204);
  await page.waitForFunction(() => window.dirty === false);
  const digest = createHash('sha256').update(await readFile(file)).digest('hex');
  assert.notEqual(digest, original);
  assert.equal(saved.headers().etag, '"' + digest + '"');
  const download = page.waitForEvent('download');
  await page.keyboard.press('Control+Shift+s');
  const copy = await download;
  assert.deepEqual(downloads, ['app.fig']);
  assert.equal(await copy.failure(), null);
  assert.deepEqual(errors, []);
  const statuses = await editor.evaluate(async ([url, stale, current]) => {
    async function put(tag, length) {
      const reply = await fetch(url, { method: 'PUT', credentials: 'omit', body: new Uint8Array(length),
        headers: { 'If-Match': tag, 'Lgtm-Request-Key': crypto.randomUUID() } });
      return reply.status;
    }
    return [await put(stale, 1), await put(current, 64 << 20)];
  }, [read.url(), read.headers().etag, saved.headers().etag]);
  assert.deepEqual(statuses, [412, 204]);
} finally {
  await browser.close();
  await bridge.close();
}
