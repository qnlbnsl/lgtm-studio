// Run with the pinned Electron binary after a build of the interface with VITE_LGTM_SERVER=/ :
//   xvfb-run node acceptance/installations.mjs <built interface>
// The tray needs a display, so the headless platform is not enough.
// The real desktop starts with no configuration. Two stand-in servers answer discovery, and a stand-in
// runner records what the desktop asks of it. Each step runs through the page, as a person's click does.
import assert from 'node:assert/strict';
import { execFileSync, spawnSync } from 'node:child_process';
import { once } from 'node:events';
import { chmodSync, cpSync, existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync, writeSync } from 'node:fs';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';
import { PRODUCT, WEB_CONTRACT } from '../contract.mjs';

// Plain Node runs the two launches, one after the other, in one folder.
if (!process.versions.electron) {
  const root = mkdtempSync(join(tmpdir(), 'studio-installations-'));
  try {
    for (const launch of ['first', 'second']) {
      execFileSync(createRequire(import.meta.url)('electron'), ['--no-sandbox', '--disable-gpu', import.meta.filename, resolve(process.argv[2])],
        { env: { ...process.env, STUDIO_CHECK_ROOT: root, STUDIO_CHECK_LAUNCH: launch }, stdio: 'inherit', timeout: 90_000 });
    }
  } finally { rmSync(root, { recursive: true, force: true, maxRetries: 2 }); }
  console.log('installations check passed');
  process.exit(0);
}
const { app, BrowserWindow, dialog } = await import('electron');
const root = process.env.STUDIO_CHECK_ROOT, again = process.env.STUDIO_CHECK_LAUNCH === 'second';
const log = join(root, 'runner.log'), resources = join(root, 'resources');
const lines = () => existsSync(log) ? readFileSync(log, 'utf8').trim().split('\n').map(line => JSON.parse(line)) : [];

async function until(check, what) {
  for (let i = 0; i < 300; i++) {
    const value = await check();
    if (value) return value;
    await sleep(50);
  }
  throw new Error('Timed out: ' + what);
}
const windows = () => BrowserWindow.getAllWindows();
/** The page of the one window, once it shows the text. */
async function shows(text) {
  return until(async () => {
    const [win] = windows();
    if (windows().length !== 1 || win.webContents.isLoading()) return;
    const found = await win.webContents.executeJavaScript(`document.body.innerText.includes(${JSON.stringify(text)})`).catch(() => false);
    return found && win;
  }, 'one window with “' + text + '”');
}
const command = (win, action, value) => win.webContents.executeJavaScript(`studioDesktop.command(${JSON.stringify(action)}, ${JSON.stringify(value ?? null)})`);

function prepare() {
  mkdirSync(join(resources, 'bin'), { recursive: true });
  cpSync(resolve(process.argv.at(-1)), join(resources, 'web'), { recursive: true });
  const runner = join(resources, 'bin/lgtm-runner');
  writeFileSync(runner, `#!${spawnSync('which', ['node'], { encoding: 'utf8' }).stdout.trim() || '/usr/bin/env node'}
const { appendFileSync, readFileSync, writeFileSync } = require('node:fs');
const [action, address] = process.argv.slice(2), dir = process.env.LGTM_RUNNER_STATE_DIR;
const note = more => appendFileSync(${JSON.stringify(log)}, JSON.stringify({ action, ...more }) + '\\n');
if (action === 'host') console.log(JSON.stringify({ hostName: 'workshop', hostKey: Buffer.alloc(32, 7).toString('base64') }));
else if (action === 'join') {
  note({ address, token: readFileSync(0, 'utf8').trim() });
  writeFileSync(dir + '/identity.json', JSON.stringify({ version: 1, address, machineId: '00000000-0000-7000-8000-000000000001' }), { mode: 0o600 });
} else if (action === 'run') {
  note({ address: JSON.parse(readFileSync(dir + '/identity.json', 'utf8')).address });
  console.error(JSON.stringify({ msg: 'runner_starting' }));
  process.stdin.resume().on('end', () => { note({ stopped: true }); process.exit(0); });
} else note({});
`);
  chmodSync(runner, 0o755);
}

async function server(name, contract = WEB_CONTRACT) {
  const seen = { cookies: [], files: 0 };
  const http = createServer((req, res) => {
    if (req.headers.cookie) seen.cookies.push(req.headers.cookie);
    if (!req.url.startsWith('/lgtm.v1.')) { seen.files++; return res.writeHead(200, { 'content-type': 'text/html' }).end('<h1>Served by the server</h1>'); }
    res.setHeader('content-type', 'application/json');
    if (!req.url.endsWith('/GetServer')) return res.writeHead(501).end('{"code":"unimplemented"}');
    // A page that reads discovery receives a cookie, so a leak to the other server would show.
    if (req.headers.origin) res.setHeader('set-cookie', `lgtm_${name}=1; Path=/; HttpOnly; SameSite=Strict`);
    res.end(JSON.stringify({ product: PRODUCT, contract, services: ['lgtm.v1.ProjectService'] }));
  });
  http.listen(0, '127.0.0.1');
  await once(http, 'listening');
  return { seen, address: `http://127.0.0.1:${http.address().port}/`, close: () => { http.closeAllConnections(); http.close(); } };
}

app.setPath('userData', join(root, 'profile'));
for (const name of Object.keys(process.env)) if (name.startsWith('LGTM_DESKTOP_')) delete process.env[name];
process.env.LGTM_DESKTOP_RESOURCES = resources;
if (!again) prepare();
const prompts = [], answers = [];
dialog.showMessageBox = async (...args) => { prompts.push(args.at(-1)); return { response: answers.shift() ?? 0 }; };
dialog.showErrorBox = (_title, text) => { prompts.push({ error: text }); };

async function first() {
  const [a, b, old] = [await server('a'), await server('b'), await server('old', WEB_CONTRACT - 1)];
  let win = await shows('How do you want to use Studio?');
  assert.deepEqual(lines(), []);
  assert.equal(existsSync(join(root, 'profile/native')), false, 'nothing of Personal exists before the choice');

  assert.match((await command(win, 'server', old.address)).error, /contract revision/);
  assert.equal(windows()[0], win);
  void command(win, 'server', a.address).catch(() => {});
  win = await until(() => shows('Password').catch(() => {}), 'the sign-in of the first server');
  assert.equal(win.getTitle(), 'LGTM Studio · ' + new URL(a.address).origin);
  // The page cannot rename the window that names its server.
  await win.webContents.executeJavaScript(`document.title = 'Spoofed'; new Promise(resolve => setTimeout(resolve, 100))`);
  assert.equal(win.getTitle(), 'LGTM Studio · ' + new URL(a.address).origin);
  assert.match(win.webContents.getURL(), /^http:\/\/127\.0\.0\.1:/);
  assert.notEqual(new URL(win.webContents.getURL()).origin, new URL(a.address).origin);
  assert.equal(await win.webContents.executeJavaScript('studioDesktop.site + typeof window.studioBrowserAgent?.chrome'), 'serverundefined');

  assert.deepEqual(await command(win, 'computer'), { hostName: 'workshop', hostKey: Buffer.alloc(32, 7).toString('base64'), runnerId: undefined, running: false });
  assert.deepEqual(await command(win, 'enroll', { token: 'lgtm1_fixture', address: 'http://192.0.2.1:8791' }), {});
  await until(() => lines().length === 2, 'the runner starts');
  assert.deepEqual(lines(), [{ action: 'join', address: 'http://192.0.2.1:8791', token: 'lgtm1_fixture' }, { action: 'run', address: 'http://192.0.2.1:8791' }]);

  win.setBounds({ x: 10, y: 10, width: 1000, height: 700 });
  const bounds = win.getBounds(), before = win;
  void command(win, 'server', b.address).catch(() => {});
  win = await until(async () => windows().length === 1 && windows()[0] !== before && windows()[0], 'the second server replaces the window');
  await shows('Password');
  assert.deepEqual(win.getBounds(), bounds);
  assert.equal(lines().length, 2, 'the runner of the first server keeps running');
  assert.ok(b.seen.cookies.every(cookie => !cookie.includes('lgtm_a')), 'no cookie of the first server reaches the second');
  assert.deepEqual([a.seen.files, b.seen.files], [0, 0], 'no server is asked for a file of the interface');
  const { items, active } = await command(win, 'list');
  assert.equal(active, b.address);
  assert.deepEqual(items.map(item => [item.key, item.running]), [['personal', false], [a.address, true], [b.address, false]]);

  // Cancel keeps everything. The next answer stops the runner of the server that the window left.
  answers.push(0, 2);
  assert.deepEqual(await command(win, 'stop', a.address), { stopped: false });
  assert.equal(lines().length, 2);
  assert.deepEqual(await command(win, 'stop', a.address), { stopped: true });
  assert.deepEqual(lines().slice(2).map(line => line.action), ['end-agents', 'run']);
  assert.deepEqual(prompts[0].buttons, ['Cancel', 'Clean exit', 'Stop now']);

  // Turn it on again, so the restart has a runner to bring back while its server is not the open one.
  void command(win, 'server', a.address).catch(() => {});
  await until(() => lines().length === 5, 'the runner of an open server starts again');
  await shows('Password');
  void command(windows()[0], 'server', b.address).catch(() => {});
  await until(() => windows().length === 1 && windows()[0].getTitle().endsWith(new URL(b.address).host), 'back at the second server');
  await until(() => JSON.parse(readFileSync(join(root, 'profile/studio.json'), 'utf8')).active === b.address, 'the choice is saved');
  for (const http of [a, old]) http.close();
  // The next launch needs the second server at the same address, and finds none.
  b.close();
}

async function second() {
  const win = await shows('could not reach this server');
  assert.equal(await win.webContents.executeJavaScript(`document.querySelector('#server-address').value`), JSON.parse(readFileSync(join(root, 'profile/studio.json'), 'utf8')).active);
  await until(() => lines().at(-1).action === 'run' && !lines().at(-1).stopped, 'the enrolled runner starts');
  assert.equal(lines().filter(line => line.action === 'join').length, 1, 'no second enrollment');
}

/** Quits as the owner does, and waits for the services to stop. */
async function quit() {
  answers.length = 0;
  answers.push(2);
  app.quit();
  await until(() => lines().at(-1).stopped, 'the runner stops at quit');
}

await import('../main.mjs');
app.whenReady().then(again ? second : first).then(quit).catch(error => {
  writeSync(2, (error?.stack ?? error) + '\n' + JSON.stringify({ prompts, lines: lines() }) + '\n');
  app.exit(1);
});
