// Run with Electron. A headless Linux session has no native tray.
import { app, BrowserWindow, Menu, MenuItem, nativeImage } from 'electron';
import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { personalLogs } from '../service-logs.mjs';
import { installTray } from '../tray.mjs';

const profile = mkdtempSync(join(tmpdir(), 'studio-service-logs-'));
app.setPath('userData', profile);
app.on('quit', () => rmSync(profile, { recursive: true, force: true, maxRetries: 2 }));

class Tray extends EventEmitter {
  setToolTip() {}
  setTitle() {}
  setContextMenu() {}
  destroy() {}
}

async function run() {
  const logs = personalLogs(BrowserWindow);
  let opened;
  installTray({ app, Tray, Menu, MenuItem, nativeImage, profile: 'local', role: 'studio',
    open() {}, showLogs() { opened = logs.show(); } });
  logs.record('desktop', '{"msg":"local_git_check_failed","level":"warn","count":2,"other":"private_fixture"}');
  logs.record('runner', '{"msg":"runner_starting"}');
  logs.record('server', 'private_fixture');
  const studio = Menu.getApplicationMenu().items.find(item => item.label === 'Studio');
  studio.submenu.items.find(item => item.label === 'Show Personal logs').click();
  const win = await opened;
  const evaluate = script => win.webContents.executeJavaScript(script);
  const read = () => evaluate("Array.from(document.querySelectorAll('pre'), node => node.textContent)");
  async function expectRows(expected) {
    for (let i = 0; i < 50 && (await read()).length !== expected.length; i++) await delay(100);
    assert.deepEqual(await read(), expected);
  }

  const initial = ['local_git_check_failed count=2', 'runner_starting'];
  await expectRows(initial);
  await evaluate("document.querySelector('#pause').click()");
  logs.record('server', '{"msg":"service_ready"}');
  await delay(750);
  assert.deepEqual(await read(), initial);
  await evaluate("document.querySelector('#pause').click()");
  await expectRows([...initial, 'service_ready']);
  await evaluate("document.querySelector('#source').value='server'; document.querySelector('#source').dispatchEvent(new Event('input'))");
  await expectRows(['service_ready']);
  await evaluate("document.querySelector('#clear').click()");
  await expectRows([]);
  assert.equal(await evaluate("document.querySelector('#count').textContent"), '0 of 0 entries · UTC');
  console.log('The Personal menu opens a screened log window with filtering, pause, resume and clear.');
}

app.whenReady().then(run).then(() => app.exit(0), error => { console.error(error); app.exit(1); });
