import assert from 'node:assert/strict';
import { chmod, cp, mkdir, mkdtemp, readFile, rm, stat, symlink, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'node:net';
import { EventEmitter, once } from 'node:events';
import { setTimeout as sleep } from 'node:timers/promises';
import test from 'node:test';
import { readSettings } from './settings.mjs';
import { PRODUCT, WEB_CONTRACT } from './contract.mjs';
import { limitLocalCookie } from './local-sessions.mjs';
import { personalLogs } from './service-logs.mjs';
import { privateFile, startNative } from './native.mjs';

// Real executable children, actual loopback listeners and the same resource tree as the package.
const server = `#!/usr/bin/env node
const { appendFileSync: log } = require('node:fs');
const http = require('node:http');
const env = process.env;
const record = text => log('events', text + '\\n');
if (env.LGTM_SERVER_PROFILE !== 'local' || env.LGTM_POSTGRES_URL || env.LGTM_OPENBAO_ADDR ||
    !env.LGTM_WEB_PASSWORD || !env.LGTM_DATA_FOLDER || !env.LGTM_RUNNER_DOWNLOADS) process.exit(2);
if (process.argv[2]) {
  if (process.argv.slice(2).join(' ') !== 'join-token --hosts-server') process.exit(3);
  record('token');
  console.log('lgtm1_private_fixture');
  process.exit(0);
}
require('node:fs').mkdirSync(env.LGTM_DATA_FOLDER, {recursive:true,mode:0o700});
record('server');
let issued = 0;
const sessions = new Set();
const fs = require('node:fs');
fs.writeFileSync('server.pid', String(process.pid));
const auth = text => log('auth', text + '\\n');
const service = http.createServer(async (req,res) => {
  if (req.url === '/healthz' || req.url === '/internal/website-access') return res.writeHead(204).end();
  if (req.headers.origin !== env.LGTM_PUBLIC_URL || req.headers.host !== new URL(env.LGTM_PUBLIC_URL).host) return res.writeHead(403).end();
  if (req.url.endsWith('/SignIn')) {
    let data = '';
    for await (const chunk of req) data += chunk;
    if (JSON.parse(data).password !== env.LGTM_WEB_PASSWORD) return res.writeHead(401).end();
    const editor = await fetch(env.LGTM_OPENPENCIL_URL);
    if (await editor.text() !== 'editor') return res.writeHead(500).end();
    if (!issued) record('signed in');
    issued++;
    if (issued === 2 && fs.existsSync('refuse-window')) return res.writeHead(403).end();
    const cookie = 'lgtm_session=fixture-' + issued;
    sessions.add(cookie);
    auth('issue ' + issued);
    res.setHeader('Set-Cookie', cookie + '; Path=/; HttpOnly; SameSite=Strict');
    return res.end(JSON.stringify({result:'SIGN_IN_RESULT_SIGNED_IN'}));
  }
  const cookie = req.headers.cookie?.split(';').map(v => v.trim()).find(v => v.startsWith('lgtm_session='));
  if (fs.existsSync('expire')) { sessions.clear(); fs.unlinkSync('expire'); }
  if (req.url.endsWith('/GetServer')) return res.end(JSON.stringify({product:fs.existsSync('product') ? fs.readFileSync('product','utf8') : '${PRODUCT}',contract:fs.existsSync('contract') ? Number(fs.readFileSync('contract')) : ${WEB_CONTRACT},signedIn:sessions.has(cookie)}));
  if (!sessions.has(cookie)) return res.writeHead(401).end();
  if (req.url.endsWith('/SignOut')) {
    if (fs.existsSync('refuse-logout')) return res.writeHead(503).end();
    if (fs.existsSync('hold-logout')) {
      auth('holding ' + cookie.split('-')[1]);
      while (fs.existsSync('hold-logout')) await new Promise(resolve => setTimeout(resolve, 5));
    }
    sessions.delete(cookie);
    auth('revoke ' + cookie.split('-')[1]);
    if (fs.existsSync('lose-reply') && cookie.endsWith('-2')) return res.destroy();
    res.setHeader('Set-Cookie', 'lgtm_session=; Max-Age=0; Path=/; HttpOnly; SameSite=Strict');
    return res.end('{}');
  }
  if (req.url.endsWith('/ApproveRunner') && req.headers['lgtm-request-key']) {
    if (require('node:fs').existsSync('delay-approval')) return res.writeHead(503).end();
    record('approved');
    return res.end('{}');
  }
  if (req.url.endsWith('/RecheckLocalAccounts') && req.headers['lgtm-request-key']) {
    let data = '';
    for await (const chunk of req) data += chunk;
    if (JSON.parse(data).id !== 'local') return res.writeHead(400).end();
    record('checked local accounts');
    return res.end('{}');
  }
  if (req.url.endsWith('/WatchRepositories')) {
    const body = Buffer.from(JSON.stringify({all:{repositories:[{folders:[{runnerId:'local',id:'one'}]}]}}));
    const header = Buffer.alloc(5);
    header.writeUInt32BE(body.length, 1);
    return res.end(Buffer.concat([header,body]));
  }
  if (req.url.endsWith('/GetGitStatus')) {
    record('checked Git');
    return res.end('{}');
  }
  if (req.url.endsWith('/WatchRunners')) {
    const body = Buffer.from(JSON.stringify({all:{runners:[{id:'local',state:'RUNNER_STATE_ONLINE'}]}}));
    const header = Buffer.alloc(5);
    header.writeUInt32BE(body.length, 1);
    return res.end(Buffer.concat([header,body]));
  }
  res.end(JSON.stringify({signedIn:true}));
});
service.listen(+env.LGTM_LISTEN_ADDR.split(':')[1], '127.0.0.1', () => {
  if (!fs.existsSync('hold-ready')) console.log(JSON.stringify({msg:'link_signing_key_loaded'}));
});
process.stdin.resume().on('end', () => { record('server stopped'); process.exit(0); });
`;

const client = `#!/usr/bin/env node
const fs = require('node:fs');
const env = process.env;
if (env.LGTM_WEB_PASSWORD || env.LGTM_DATA_FOLDER || env.LGTM_OPENBAO_ADDR || env.LGTM_POSTGRES_URL ||
    process.argv.some(v => v.includes('private_fixture'))) process.exit(9);
const record = text => fs.appendFileSync('events', text + '\\n');
const op = process.argv[2];
record(op);
if (op === 'join') {
  if (process.argv[4] !== '-' || fs.readFileSync(0,'utf8').trim() !== 'lgtm1_private_fixture') process.exit(4);
  fs.writeFileSync(env.LGTM_RUNNER_STATE_DIR + '/identity.json', JSON.stringify({machineId:'local',address:process.argv[3]}),{mode:0o600});
} else if (op === 'run') {
  console.error(JSON.stringify({msg:'runner_starting',path:'private_fixture'}));
  console.log(JSON.stringify({msg:'link_refused',level:'WARN',code:'unknown_machine',attempt:2,error:'private_fixture'}));
  console.error('private_fixture');
  process.stdin.resume().on('end', () => setTimeout(() => {record('runner stopped'); process.exit(0);}, 50));
} else if (op !== 'end-agents') process.exit(8);
`;

async function freePort() {
  const socket = createServer().listen(0, '127.0.0.1');
  await once(socket, 'listening');
  const port = socket.address().port;
  await new Promise(resolve => socket.close(resolve));
  return port;
}

async function fixture(t, role = 'single') {
  const root = await mkdtemp(join(tmpdir(), 'studio native '));
  t.after(() => rm(root, { recursive: true, force: true }));
  // The executable fixtures use require even when the test folder is inside an ES module workspace.
  await writeFile(join(root, 'package.json'), JSON.stringify({ type: 'commonjs' }));
  const resources = join(root, 'resources');
  const settings = readSettings({ here: root, userData: root, resources, env: role === 'client'
    ? { LGTM_DESKTOP_PROFILE: 'client', LGTM_DESKTOP_URL: 'https://remote.test' }
    : { LGTM_DESKTOP_ROLE: role } });
  if (role !== 'client') {
    settings.url.port = await freePort();
    // The system can offer the port that it just got back.
    do settings.serverURL.port = await freePort(); while (settings.serverURL.port === settings.url.port);
    await mkdir(join(resources, 'editor'), { recursive: true });
    await writeFile(join(resources, 'editor/index.html'), 'editor');
    if (process.env.STUDIO_TEST_WEB) await cp(process.env.STUDIO_TEST_WEB, join(resources, 'web'), { recursive: true });
    else {
      await mkdir(join(resources, 'web'));
      await writeFile(join(resources, 'web/index.html'), '<title>LGTM Studio</title>');
    }
  } else {
    settings.tokenFile = join(root, 'invitation');
    await writeFile(settings.tokenFile, 'lgtm1_private_fixture\n', { mode: 0o600 });
  }
  await mkdir(join(resources, 'bin'), { recursive: true });
  for (const [name, text] of [['server', server], ['runner', client]]) {
    if (name === 'server' && role === 'client') continue;
    await writeFile(join(resources, 'bin/lgtm-' + name), text, { mode: 0o700 });
  }
  const secrets = new Map();
  const safeStorage = {
    isAsyncEncryptionAvailable: async () => true, getSelectedStorageBackend: () => 'gnome_libsecret',
    encryptStringAsync: async value => { secrets.set('cipher', value); return Buffer.from('cipher'); },
    decryptStringAsync: async data => ({ result: secrets.get(data.toString()) }),
  };
  const cookies = [], removed = [];
  const auth = async () => (await readFile(join(settings.data, 'auth'), 'utf8')).trim().split('\n');
  const start = async ({ expectStopFailure, ...extra } = {}) => {
    const service = await startNative({ website: async () => Response.json({ product: PRODUCT, contract: WEB_CONTRACT }), settings, safeStorage, cookies: {
      set: async cookie => cookies.push(cookie), get: async () => cookies.slice(-1),
      remove: async (...args) => removed.push(args),
    },
      env: { PATH: process.env.PATH, LGTM_WEB_PASSWORD: 'wrong', LGTM_OPENBAO_ADDR: 'wrong', LGTM_POSTGRES_URL: 'wrong' },
      ...extra });
    t.after(() => expectStopFailure ? assert.rejects(service.stop(), /clean shutdown/) : service.stop());
    return service;
  };
  const log = async () => (await readFile(join(settings.data || settings.runnerDir, 'events'), 'utf8')).trim().split('\n');
  return { settings, safeStorage, cookies, removed, auth, start, log, secrets };
}

// Exercise the same per-window reader as the sandboxed preload.
class LogWindow extends EventEmitter {
  constructor(options) {
    super();
    this.preferences = options.webPreferences;
    const host = this.webContents = new EventEmitter();
    host.mainFrame = {};
    host.setWindowOpenHandler = handler => { this.open = handler; };
    host.ipc = { handle: (name, handler) => {
      assert.equal(name, 'studio:log-view');
      this.read = (revision, clear, senderFrame = host.mainFrame) => handler({ senderFrame }, revision, clear);
    } };
  }
  loadFile(file) { return stat(file); }
  isDestroyed() { return false; }
  isMinimized() { return false; }
  show() {}
  focus() {}
}

test('Personal logs keep only the latest thousand screened events and only the viewer can clear them', async t => {
  t.mock.method(console, 'error', () => {});
  const logs = personalLogs(LogWindow);
  for (let count = 0; count < 1001; count++) logs.record('desktop', JSON.stringify({ msg: 'local_git_checked', count }));
  logs.record('server', 'private_fixture');
  logs.record('runner', '{"msg":"private fixture","level":"warn","code":"/private_fixture","path":"private_fixture"}');
  logs.record('private_fixture', '{"msg":"other"}');
  const win = await logs.show();
  assert.equal(await logs.show(), win);
  const prefs = win.preferences;
  assert.ok(prefs.sandbox && prefs.contextIsolation && !prefs.nodeIntegration && !prefs.devTools);
  assert.ok(!prefs.partition.startsWith('persist:'));
  assert.equal(win.open().action, 'deny');
  assert.equal(win.read(-1, true, {}), undefined);
  const snapshot = win.read();
  assert.equal(snapshot.rows.length, 1000);
  assert.equal(snapshot.removed, 2);
  assert.equal(snapshot.rows[0].message, 'local_git_checked count=2');
  assert.equal(snapshot.rows.at(-1).message, 'service_warn');
  assert.doesNotMatch(JSON.stringify(snapshot), /private/);
  assert.equal(win.read(snapshot.revision).rows, undefined);
  win.emit('closed');
  assert.equal(win.read(-1, true), undefined);
  const reopened = await logs.show();
  assert.deepEqual(reopened.read(), snapshot);
  assert.deepEqual(reopened.read(snapshot.revision, true).rows, []);
  assert.equal(reopened.read().removed, 0);
});

test('Personal shows the screened console records of both children in the log window', async t => {
  const lines = [];
  t.mock.method(console, 'error', line => lines.push(line));
  const f = await fixture(t);
  const logs = personalLogs(LogWindow);
  await (await f.start({ logs })).stop();
  const view = (await logs.show()).read().rows;
  assert.doesNotMatch(JSON.stringify(view), /private_fixture/);
  assert.ok(view.some(r => r.source === 'server' && r.message === 'link_signing_key_loaded'));
  assert.ok(view.some(r => r.source === 'runner' && r.message === 'link_refused code=unknown_machine attempt=2'));
  assert.doesNotMatch(lines.join(' '), /private_fixture/);
  const rows = lines.map(line => JSON.parse(line));
  assert.ok(rows.some(r => r.component === 'server' && r.msg === 'link_signing_key_loaded'));
  assert.ok(rows.some(r => r.component === 'runner' && r.msg === 'runner_starting'));
  assert.ok(rows.some(r => r.component === 'runner' && r.level === 'warn' && r.code === 'unknown_machine' && r.attempt === 2));
});

test('native launch signs in, approves once and waits for runner shutdown before stopping the server', async t => {
  const f = await fixture(t);
  const launched = await f.start();
  const html = await (await fetch(f.settings.url)).text();
  assert.match(html, /<title>LGTM Studio/);
  for (const [, asset] of html.matchAll(/(?:src|href)="(\/assets\/[^"]+)"/g)) {
    const response = await fetch(new URL(asset, f.settings.url));
    assert.ok(response.ok && (await response.arrayBuffer()).byteLength);
  }
  assert.throws(() => launched.fetch('//elsewhere.test/'), /local website/);
  assert.equal(f.cookies[0].httpOnly, true);
  assert.match(f.cookies[0].value, /^[0-9a-f]{64}$/);
  await Promise.all([launched.stop(), launched.stop()]);
  assert.deepEqual(await f.log(), ['server', 'signed in', 'token', 'join', 'approved', 'run', 'end-agents', 'runner stopped', 'server stopped']);
  await assert.rejects(fetch(f.settings.url));
  const saved = f.secrets.get('cipher');
  await (await f.start()).stop();
  assert.equal(f.secrets.get('cipher'), saved);
  assert.equal((await f.log()).filter(line => line === 'join').length, 1);
});

test('the local desktop refuses another contract revision before it signs in or enrolls', async t => {
  const f = await fixture(t);
  await mkdir(f.settings.data, { recursive: true, mode: 0o700 });
  for (const revision of [WEB_CONTRACT - 1, WEB_CONTRACT + 1]) {
    await writeFile(join(f.settings.data, 'contract'), String(revision));
    await assert.rejects(f.start(), new RegExp(`the server speaks revision ${revision}`));
  }
  await rm(join(f.settings.data, 'contract'));
  await writeFile(join(f.settings.data, 'product'), 'unrelated');
  await assert.rejects(f.start(), /does not answer as an LGTM Studio server/);
  assert.deepEqual(await f.log(), Array(3).fill(['server', 'server stopped']).flat());
  await rm(join(f.settings.data, 'product'));
  await (await f.start()).stop();
  assert.ok((await f.log()).includes('approved'));
});

test('a connected computer refuses another contract revision before its invitation is used', async t => {
  const f = await fixture(t, 'client');
  const asked = [];
  const answer = reply => async (address, options) => {
    asked.push([address.href, options.credentials, options.redirect]);
    return reply();
  };
  for (const contract of [WEB_CONTRACT - 1, WEB_CONTRACT + 1]) {
    await assert.rejects(f.start({ website: answer(() => Response.json({ product: PRODUCT, contract })) }), /the server speaks revision/);
  }
  for (const product of ['unrelated', undefined]) {
    await assert.rejects(f.start({ website: answer(() => Response.json({ product, contract: WEB_CONTRACT })) }), /does not answer as/);
  }
  await assert.rejects(f.start({ website: answer(() => new Response('', { status: 503 })) }), /could not enroll/);
  await assert.rejects(f.start({ website: answer(() => { throw new Error('private detail'); }) }), /could not enroll/);
  assert.deepEqual(asked[0], ['https://remote.test/lgtm.v1.SessionService/GetServer', 'omit', 'error']);
  await assert.rejects(f.log(), { code: 'ENOENT' });
  await (await f.start()).stop();
  assert.equal((await f.log())[0], 'join');
});

test('a host without a runner never enrolls or stops a runner', async t => {
  const f = await fixture(t, 'server');
  await (await f.start()).stop();
  assert.deepEqual(await f.log(), ['server', 'signed in', 'server stopped']);
});

test('the Windows permission check receives the open file and fails closed', { skip: process.platform === 'win32' }, async t => {
  const { settings: { resources, tokenFile } } = await fixture(t, 'client');
  const helper = join(resources, 'bin/lgtm-runner.exe');
  const read = () => privateFile(tokenFile, 4098, resources, 'win32');
  await assert.rejects(read(), /private file/);
  await writeFile(helper, '#!/bin/sh\necho private_fixture >&2\nexit 1\n', { mode: 0o700 });
  await assert.rejects(read(), { message: 'Studio needs a private file owned by this user.' });
  const expected = await stat(tokenFile, { bigint: true });
  await writeFile(helper, `#!${process.execPath}
const info = require('node:fs').fstatSync(0, { bigint: true });
if (process.argv.slice(2).join(' ') !== 'check-private-file' ||
    info.ino !== ${expected.ino}n || info.dev !== ${expected.dev}n) process.exit(1);
`);
  assert.equal((await read()).toString(), 'lgtm1_private_fixture\n');
  await assert.rejects(privateFile(tokenFile, 2, resources, 'win32'), /private file/);
  await symlink(tokenFile, tokenFile + '.link');
  await assert.rejects(privateFile(tokenFile + '.link', 4098, resources, 'win32'), /private file/);
  await chmod(tokenFile, 0o644);
  await assert.rejects(privateFile(tokenFile, 4098, resources), /private file/);
});

test('a remote runner starts without server resources and keeps its own enrollment', async t => {
  const f = await fixture(t, 'client');
  const logs = personalLogs(LogWindow);
  await (await f.start({ logs })).stop();
  assert.deepEqual((await logs.show()).read().rows, []);
  await rm(f.settings.tokenFile);
  await (await f.start()).stop();
  assert.deepEqual(await f.log(), ['join', 'run', 'end-agents', 'runner stopped', 'run', 'end-agents', 'runner stopped']);
  f.settings.runnerURL = 'https://different.test';
  await assert.rejects(f.start(), /enrollment/);
});

async function runnerWithInheritedPipes(t, linger) {
  const f = await fixture(t, 'client');
  const { runnerDir, runnerURL, resources } = f.settings;
  await mkdir(runnerDir, { recursive: true });
  await writeFile(join(runnerDir, 'identity.json'), JSON.stringify({ machineId: 'local', address: runnerURL }), { mode: 0o600 });
  await writeFile(join(resources, 'bin/lgtm-runner'), `#!/usr/bin/env node
const fs = require('node:fs');
if (process.argv[2] === 'end-agents') process.exit(0);
fs.writeSync(2, '{"msg":"runner_starting"}\\n');
fs.readFileSync(0);
require('node:child_process').spawn(process.execPath, ['-e', 'setTimeout(() => {}, 3000)'],
  { stdio: ['ignore', 'inherit', 'inherit'] }).unref();
fs.writeFileSync('events', 'received EOF');
if (${linger}) {
  setTimeout(() => {}, 3000);
  fs.writeSync(2, '{"msg":"still_running"}\\n');
}
`);
  return f;
}

test('shutdown finishes when the runner exits even if a descendant holds its output pipes', { timeout: 2000 }, async t => {
  const f = await runnerWithInheritedPipes(t, false);
  const launched = await f.start();
  await launched.stop();
  assert.deepEqual(await f.log(), ['received EOF']);
});

test('shutdown reports a forced stop even if a descendant holds the runner pipes', { timeout: 2000 }, async t => {
  const f = await runnerWithInheritedPipes(t, true);
  const waiting = Promise.withResolvers();
  t.mock.method(console, 'error', line => {
    if (line.includes('still_running')) waiting.resolve();
  });
  const launched = await f.start({ expectStopFailure: true });
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const stopped = assert.rejects(launched.stop(), /clean shutdown/);
  await waiting.promise;
  t.mock.timers.tick(20000);
  await stopped;
});

test('an unavailable key store or unreadable password never resets a saved installation', async t => {
  const f = await fixture(t);
  f.safeStorage.isAsyncEncryptionAvailable = async () => false;
  await assert.rejects(f.start(), /unlock/i);
  f.safeStorage.isAsyncEncryptionAvailable = async () => true;
  await (await f.start()).stop();
  f.secrets.clear();
  await assert.rejects(f.start(), /unlock/i);
  assert.equal(f.secrets.size, 0);
  await rm(join(f.settings.data, 'website.encrypted'));
  await assert.rejects(f.start(), /restore/i);
  assert.equal(f.secrets.size, 0);
});

test('failed enrollment rolls back the server and hosting without leaking diagnostics', async t => {
  const f = await fixture(t);
  await writeFile(join(f.settings.resources, 'bin/lgtm-runner'), '#!/bin/sh\necho private_fixture >&2\nexit 9\n');
  const logs = personalLogs(LogWindow);
  await assert.rejects(f.start({ logs }), error => /enroll/i.test(error.message) && !error.message.includes('private_fixture'));
  const history = (await logs.show()).read().rows;
  assert.ok(history.some(r => r.message === 'link_signing_key_loaded'));
  assert.ok(history.some(r => r.message === 'personal_start_failed'));
  assert.doesNotMatch(JSON.stringify(history), /private_fixture/);
  assert.deepEqual(await f.log(), ['server', 'signed in', 'token', 'server stopped']);
  assert.deepEqual((await f.auth()).sort(), ['issue 1', 'issue 2', 'revoke 1', 'revoke 2']);
  await assert.rejects(fetch(f.settings.url));
});

test('a folder that the runner refuses is named with its permissions, and the server is not blamed', async t => {
  const f = await fixture(t);
  const program = join(f.settings.resources, 'bin/lgtm-runner');
  const original = await readFile(program);
  const fail = record => writeFile(program, `#!/bin/sh\ncat >&2 <<'END'\nprivate_fixture\n${JSON.stringify(record)}\nEND\nexit 1\n`);
  const refusal = { level: 'ERROR', msg: 'join_failed', code: 'folder_refused', folder: '/home/some one', permissions: '775', foreign: false };
  const named = 'The local runner refused the folder “/home/some one”. Its permissions are 775, so other users can change it. Remove their access, then retry.';
  await fail(refusal);
  await assert.rejects(f.start(), { message: named });
  await fail({ ...refusal, permissions: '750' });
  await assert.rejects(f.start(), /permissions are 750, so other users can open it/);
  await fail({ ...refusal, permissions: undefined });
  await assert.rejects(f.start(), /“\/home\/some one”\. Other users can use it/);
  await fail({ ...refusal, foreign: true });
  await assert.rejects(f.start(), /“\/home\/some one”\. It belongs to another user\.$/);
  await fail({ ...refusal, code: 'state_open_failed' });
  await assert.rejects(f.start(), { message: `The local runner could not open its folder “${f.settings.runnerDir}”.` });
  // Any other failure, and a folder that is not one, keep the general sentence.
  for (const record of [{ ...refusal, code: 'token_refused' }, { ...refusal, folder: 'private_fixture' }, { ...refusal, folder: '/a\u202eb' }]) {
    await fail(record);
    await assert.rejects(f.start(), /Check the server and invitation/);
  }
  // An enrolled runner says the same when a folder changed since.
  await writeFile(program, original);
  await (await f.start()).stop();
  await fail({ ...refusal, msg: 'runner_start_failed' });
  await assert.rejects(f.start(), { message: named });
});

test('an interrupted approval retries with the existing enrollment', async t => {
  const f = await fixture(t);
  const marker = join(f.settings.data, 'delay-approval');
  await mkdir(f.settings.data);
  await writeFile(marker, '');
  await assert.rejects(f.start(), /approve/);
  await rm(marker);
  await (await f.start()).stop();
  assert.equal((await f.log()).filter(line => line === 'join').length, 1);
  assert.equal((await f.log()).filter(line => line === 'approved').length, 1);
});

test('changing runner access updates the existing tray without restarting either service', async t => {
  const f = await fixture(t);
  const access = join(f.settings.data, 'server/runner-access');
  const roles = [];
  const launched = await f.start({ setRole: role => roles.push(role) });
  assert.equal(roles.at(-1), 'single');
  await writeFile(access, 'configured\n');
  for (let i = 0; i < 50 && roles.at(-1) !== 'both'; i++) await sleep(100);
  assert.equal(roles.at(-1), 'both');
  await rm(access);
  for (let i = 0; i < 50 && roles.at(-1) !== 'single'; i++) await sleep(100);
  assert.equal(roles.at(-1), 'single');
  assert.equal((await f.log()).filter(line => line === 'run').length, 1);
  await launched.stop();
});

test('cancelling a launch while opening the local site releases the owned listener', async t => {
  const f = await fixture(t);
  const controller = new AbortController();
  const progress = message => { if (message.includes('Signing in')) controller.abort(); };
  await assert.rejects(f.start({ progress, signal: controller.signal }), { name: 'AbortError' });
  assert.deepEqual(await f.log(), ['server', 'server stopped']);
  await assert.rejects(fetch(f.settings.url));
});

test('a busy website port never receives a sign-in or starts another server', async t => {
  const f = await fixture(t);
  let connected = false;
  const socket = createServer(conn => { connected = true; conn.destroy(); }).listen(0, '127.0.0.1');
  await once(socket, 'listening');
  t.after(() => socket.close());
  f.settings.url.port = socket.address().port;
  await assert.rejects(f.start(), /port is busy/);
  assert.equal(connected, false);
  await assert.rejects(f.log(), { code: 'ENOENT' });
});

// Simulate only the Windows executables. The desktop still uses process pipes,
// real files, a loopback server, and the same consent and enrollment callbacks.
const worker = `#!/usr/bin/env node
const fs = require('node:fs');
const args = process.argv.slice(2);
if (args.shift() !== 'linux-worker') throw Error('Host execution is forbidden');
const action = args.shift();
const record = text => fs.appendFileSync('events', text + '\\n');
record(action);
if (process.env.LGTM_WEB_PASSWORD || args.some(v => v.includes('private_fixture'))) process.exit(1);
if (action === 'status') {
  if (fs.existsSync('malformed')) console.log('{"state":"ready"}');
  else if (fs.existsSync('unavailable')) console.log(JSON.stringify({state:'unavailable',enrolled:false,message:'private_fixture'}));
  else if (fs.existsSync('upgrade-needed')) console.log(JSON.stringify({state:'upgrade_required',enrolled:false}));
  else if ((!fs.existsSync('worker') && !fs.existsSync('../local/LGTM Studio/worker')) || fs.existsSync('partial')) console.log(JSON.stringify({state:'setup_required',enrolled:false}));
  else if (!fs.existsSync('guest')) console.log(JSON.stringify({state:'ready',enrolled:false}));
  else console.log(fs.readFileSync('guest','utf8'));
} else if (action === 'setup') {
  if (args[0] !== require('node:path').resolve(__dirname,'../worker/rootfs.tar') ||
      args[1] !== require('node:path').resolve('../local/LGTM Studio/worker')) process.exit(2);
  fs.mkdirSync(args[1]);
} else if (action === 'upgrade') {
  if (args.length || fs.existsSync('failed-update')) process.exit(6);
  if (!fs.existsSync('still-old')) fs.unlinkSync('upgrade-needed');
} else if (action === 'check') {
  if (!args[0]?.startsWith('http://127.0.0.1:')) process.exit(7);
  if (fs.existsSync('unsafe')) process.exit(1);
} else if (action === 'join') {
  if (args[1] !== '-' || fs.readFileSync(0,'utf8').trim() !== 'lgtm1_private_fixture') process.exit(3);
  fs.writeFileSync('guest',JSON.stringify({state:'ready', enrolled:true, address:args[0],machineId:'00000000-0000-7000-8000-000000000007'}));
} else if (action === 'run') {
  if (process.env.LGTM_STOP_ON_STDIN_EOF !== 'true') process.exit(4);
  console.error(JSON.stringify({msg:'runner_starting',path:'private_fixture'}));
  console.log(JSON.stringify({msg:'link_refused',level:'WARN',code:'unknown_machine',attempt:2,error:'private_fixture'}));
  console.error('private_fixture');
  process.stdin.resume().on('end',()=>{record('worker stopped');process.exit(0);});
} else if (action !== 'end-agents') process.exit(5);
`;

async function windowsFixture(t) {
  const f = await fixture(t);
  const { data, resources } = f.settings;
  await mkdir(data, {mode:0o700});
  const root = join(data, '..');
  // Existing native data stays in place. A new worker must still use Local AppData.
  const profile = readSettings({ here: root, userData: root, resources, platform: 'win32',
    env: { LOCALAPPDATA: join(root, 'local') } });
  assert.equal(profile.data, data);
  f.settings.workerDir = profile.workerDir;
  await mkdir(join(resources,'worker'));
  await writeFile(join(resources, 'worker/rootfs.tar'), 'fixture');
  await writeFile(join(resources, 'worker/rootfs.tar.sha256'), 'fixture');
  await writeFile(join(resources,'bin/lgtm-server.exe'),server.replace("id:'local'", "id:'00000000-0000-7000-8000-000000000007'"), {mode:0o700});
  await writeFile(join(resources,'bin/lgtm-runner.exe'),worker,{mode:0o700});
  const prompts = [];
  const start = (choice, extra) => f.start({ platform: 'win32', promptWorker: async options => {
    prompts.push(options);
    return { response: options.buttons.indexOf(choice) };
  }, ...extra });
  return { ...f, prompts, start };
}

test('Windows requires explicit consent for import, checks isolation before enrollment, and reuses the guest', async t => {
  const f = await windowsFixture(t);
  const first = await f.start('Set up Linux worker');
  assert.equal(f.prompts.length, 1);
  assert.equal(f.prompts[0].buttons[f.prompts[0].defaultId], 'Cancel');
  assert.match(f.prompts[0].detail, /LGTM-Studio/);
  assert.equal(first.workerId,'00000000-0000-7000-8000-000000000007');
  await first.stop();
  assert.deepEqual(await f.log(), ['server','signed in','status','setup','status','check','token','join','status','approved','run','end-agents','worker stopped','server stopped']);
  await (await f.start('Cancel')).stop();
  assert.equal(f.prompts.length,1);
  assert.deepEqual((await f.log()).slice(-8), ['server','signed in','status','check','run','end-agents','worker stopped','server stopped']);
});

test('Windows cancellation leaves no worker, token or running server', async t => {
  const f = await windowsFixture(t);
  await assert.rejects(f.start('Cancel'), {name:'WorkerCancelled'});
  assert.deepEqual(await f.log(), ['server','signed in','status','server stopped']);
});

test('unavailable Windows prerequisites allow an explicit server-only launch without a host runner', async t => {
  const f = await windowsFixture(t);
  await writeFile(join(f.settings.data,'unavailable'), '');
  const roles = [];
  const only = await f.start('Open server only', {setRole: role => roles.push(role)});
  assert.equal(only.role,'server');
  assert.equal(roles.at(-1),'server');
  assert.match(f.prompts[0].detail,/mirrored networking/);
  assert.doesNotMatch(JSON.stringify(f.prompts),/private_fixture/);
  await only.stop();
  assert.deepEqual(await f.log(), ['server','signed in','status','server stopped']);
});

test('Windows refuses to issue invitations if isolation or status checks fail', async t => {
  for (const problem of ['unsafe', 'malformed']) {
    const f = await windowsFixture(t);
    await mkdir(join(f.settings.data,'worker'));
    await writeFile(join(f.settings.data,problem), '');
    await assert.rejects(f.start('Cancel'));
    assert.ok(!(await f.log()).some(line => ['setup','token','run'].includes(line)));
  }
});

test('Windows preserves a partial import and a guest enrolled elsewhere', async t => {
  for (const existing of ['partial', 'missing', 'other']) {
    const f = await windowsFixture(t);
    if (existing === 'partial') {
      await mkdir(join(f.settings.data, 'worker'));
      await writeFile(join(f.settings.data, 'partial'), '');
    } else if (existing === 'missing') {
      await rm(join(f.settings.resources, 'worker/rootfs.tar'));
    } else {
      await mkdir(join(f.settings.data, 'worker'));
      await writeFile(join(f.settings.data, 'guest'), JSON.stringify({
        state: 'ready', enrolled: true, address: 'https://other.test', machineId: '00000000-0000-7000-8000-000000000007',
      }));
    }
    await assert.rejects(f.start('Cancel'), { name: 'WorkerCancelled' });
    assert.ok(!f.prompts[0].buttons.includes('Set up Linux worker'));
    assert.deepEqual(await f.log(), ['server', 'signed in', 'status', 'server stopped']);
  }
});

test('a Windows guest update needs consent and rechecks the existing guest without importing or enrolling', async t => {
  const f = await windowsFixture(t);
  const { data } = f.settings;
  await mkdir(join(data, 'worker'));
  await writeFile(join(data, 'guest'), JSON.stringify({ state: 'ready', enrolled: true,
    address: f.settings.serverURL.origin, machineId: '00000000-0000-7000-8000-000000000007' }));
  await writeFile(join(data, 'upgrade-needed'), '');
  await assert.rejects(f.start('Cancel'), { name: 'WorkerCancelled' });
  const prompt = f.prompts[0];
  assert.equal(prompt.buttons[prompt.defaultId], 'Cancel');
  assert.match(prompt.detail, /enrollment, repositories and Linux home/);
  const only = await f.start('Open server only');
  assert.equal(only.role, 'server');
  await only.stop();
  assert.ok(!(await f.log()).includes('upgrade'));
  const updated = await f.start('Update Linux worker');
  await updated.stop();
  assert.deepEqual((await f.log()).slice(-8),
    ['status', 'upgrade', 'status', 'check', 'run', 'end-agents', 'worker stopped', 'server stopped']);
  assert.ok(!(await f.log()).some(line => ['setup', 'token', 'join'].includes(line)));
});

test('a failed Windows guest update, stale version or failed isolation never reaches enrollment', async t => {
  for (const fault of ['failed-update', 'still-old', 'unsafe']) {
    const f = await windowsFixture(t);
    await mkdir(join(f.settings.data, 'worker'));
    await writeFile(join(f.settings.data, 'upgrade-needed'), '');
    await writeFile(join(f.settings.data, fault), '');
    await assert.rejects(f.start('Update Linux worker'), { name: 'WorkerCancelled' });
    const log = await f.log();
    assert.equal(log.filter(line => line === 'upgrade').length, 1);
    assert.ok(!log.some(line => ['setup', 'token', 'join', 'run'].includes(line)));
    assert.ok(f.prompts.at(-1).buttons.includes('Try again'));
  }
});

const sessionPath = '/lgtm.v1.SessionService/';
const post = { method: 'POST', body: '{}', headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' } };
function browser(f, method, cookie = f.cookies.at(-1)) {
  const { url } = f.settings;
  return fetch(new URL(sessionPath + method, url), {
    ...post, headers: { ...post.headers, origin: url.origin, cookie: 'other=x; lgtm_session=' + cookie.value },
  });
}

test('explicit logout preserves management and stays signed out across reopen until native sign-in', async t => {
  const f = await fixture(t, 'server');
  const first = await f.start();
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  const logout = await browser(f, 'SignOut');
  assert.equal(logout.status, 200);
  assert.match(logout.headers.get('set-cookie'), /Max-Age=0/);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, false);
  assert.equal((await (await first.fetch(sessionPath + 'GetServer', post)).json()).signedIn, true);
  assert.equal(f.cookies.length, 1);
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'revoke 2']);
  await first.stop();
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'revoke 2', 'revoke 1']);
  assert.deepEqual(f.removed, [[f.settings.url.origin, 'lgtm_session']]);
  const second = await f.start();
  assert.equal(f.cookies.length, 1);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, false);
  await Promise.all([second.signIn(), second.signIn()]);
  assert.equal(f.cookies.length, 2);
  assert.equal(await second.signIn(), false);
  assert.notEqual(f.cookies[0].value, f.cookies[1].value);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  assert.equal((await (await browser(f, 'GetServer', f.cookies[0])).json()).signedIn, false);
  await second.stop();
  assert.deepEqual((await f.auth()).slice(-2).sort(), ['revoke 1', 'revoke 2']);
  await (await f.start()).stop();
  assert.equal(f.cookies.length, 3);
});

test('expired management renews once for concurrent watches while window sign-in waits for consent', async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start();
  await writeFile(join(f.settings.data, 'expire'), '');
  const watch = () => launched.fetch('/lgtm.v1.RunnerService/WatchRunners', post);
  for (const reply of await Promise.all([watch(), watch()])) assert.equal(reply.status, 200);
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'issue 3']);
  assert.equal(f.cookies.length, 1);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, false);
  await launched.signIn();
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  await launched.stop();
  assert.deepEqual((await f.auth()).slice(-2).sort(), ['revoke 3', 'revoke 4']);
});

test('failure to sign in or set a window cookie revokes issued sessions and releases the site', async t => {
  for (const refused of [true, false]) {
    const f = await fixture(t, 'server');
    await mkdir(f.settings.data);
    if (refused) await writeFile(join(f.settings.data, 'refuse-window'), '');
    const cookies = { set: async () => { throw Error('private_fixture'); }, remove: async () => {} };
    await assert.rejects(f.start({ cookies }), /could not (sign in|save)/);
    assert.deepEqual((await f.auth()).sort(), refused ? ['issue 1', 'revoke 1'] : ['issue 1', 'issue 2', 'revoke 1', 'revoke 2']);
    await assert.rejects(fetch(f.settings.url));
  }
});

test('failed server sign-out is reported and never records a confirmed logout', async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start({ expectStopFailure: true });
  await writeFile(join(f.settings.data, 'refuse-logout'), '');
  assert.equal((await browser(f, 'SignOut')).status, 503);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  await assert.rejects(launched.stop(), /clean shutdown/);
  assert.equal(f.removed.length, 1);
  await assert.rejects(fetch(f.settings.url));
  await assert.rejects(readFile(join(f.settings.data, 'website.signed-out')), { code: 'ENOENT' });
});

test('a crashed server leaves the website bound offline, even when cookie cleanup fails', { timeout: 10000 }, async t => {
  for (const fail of [false, true]) {
    const f = await fixture(t, 'server');
    const stopped = Promise.withResolvers();
    const cookies = { set: async cookie => f.cookies.push(cookie), remove: async (...args) => {
      f.removed.push(args);
      if (fail) throw Error('private_fixture');
    } };
    const launched = await f.start({ onExit: stopped.resolve, cookies, expectStopFailure: true });
    const { data, url, serverURL } = f.settings;
    process.kill(Number(await readFile(join(data, 'server.pid'), 'utf8')), 'SIGKILL');
    assert.match(await stopped.promise, /server stopped unexpectedly/);
    assert.deepEqual(f.removed, [[url.origin, 'lgtm_session']]);
    let connections = 0;
    const replacement = createServer(conn => { connections++; conn.destroy(); }).listen(+serverURL.port, '127.0.0.1');
    t.after(() => replacement.close());
    await once(replacement, 'listening');
    assert.equal((await browser(f, 'GetServer')).status, 503);
    assert.equal((await fetch(url)).status, 503);
    await assert.rejects(launched.fetch(sessionPath + 'GetServer', post), /unavailable/);
    await assert.rejects(launched.signIn(), /unavailable/);
    await assert.rejects(launched.stop(), /clean shutdown/);
    assert.equal(connections, 0);
    assert.deepEqual(await f.auth(), ['issue 1', 'issue 2']);
    await assert.rejects(fetch(url));
  }
});

test('local browser cookies are restricted to the Studio port without removing frame cookies', () => {
  const site = new URL('http://127.0.0.1:18878');
  let intercept;
  limitLocalCookie({ onBeforeSendHeaders: fn => { intercept = fn; } }, site);
  function headers(url, cookie) {
    let result;
    intercept({ url, requestHeaders: { Cookie: cookie } }, value => { result = value.requestHeaders; });
    return result;
  }
  const value = 'lgtm_session=private; lgtm_frame_1=other';
  assert.equal(headers(site.href, value).Cookie, value);
  assert.equal(headers('ws://' + site.host + '/lgtm.v1.Voice/Call', value).Cookie, value);
  assert.equal(headers('ws://' + site.host + '/other', value).Cookie, 'lgtm_frame_1=other');
  assert.equal(headers('ws://127.0.0.1:18890/lgtm.v1.Voice/Call', value).Cookie, 'lgtm_frame_1=other');
  assert.equal(headers('http://127.0.0.1:18890', value).Cookie, 'lgtm_frame_1=other');
  assert.equal(headers('ws://127.0.0.1:18877', 'lgtm_session=private').Cookie, undefined);
  assert.equal(headers('https://remote.test', value).Cookie, value);
});

test('fixed vault diagnostics survive split lines and never include arbitrary stderr', async t => {
  for (const line of [
    'The server could not access or verify its local secrets. Check permissions and restore the original protected data if needed.',
    'The protected signing key does not match this workspace. Restore its original local secrets before restarting.',
    "To open local server secrets, install secret-tool and unlock the original user's Secret Service keyring, then retry.",
    "To open local server secrets, unlock the original user's login Keychain and retry.",
    'To open local server secrets, sign in with the original Windows account on this computer and retry.',
  ]) {
    const f = await fixture(t, 'server');
    await writeFile(join(f.settings.resources, 'bin/lgtm-server'), '#!/usr/bin/env node\n' +
      'process.stderr.write(' + JSON.stringify(line.slice(0, 24)) + ');\n' +
      'setTimeout(() => console.error(' + JSON.stringify(line.slice(24) + '\r\nprivate_fixture listen secret-tool') + '), 5);');
    await assert.rejects(f.start(), { message: line });
  }
});

test('a late Chromium cookie write after server exit is cleared and cannot sign the window back in', { timeout: 10000 }, async t => {
  const f = await fixture(t, 'server');
  const stopped = Promise.withResolvers();
  const writing = Promise.withResolvers();
  const resume = Promise.withResolvers();
  let saved, delay = false;
  const cookies = {
    async set(cookie) {
      if (delay) { writing.resolve(); await resume.promise; }
      saved = cookie;
    },
    get: async () => saved ? [saved] : [],
    remove: async () => { saved = undefined; },
  };
  const launched = await f.start({ cookies, onExit: stopped.resolve, expectStopFailure: true });
  const initial = saved;
  saved = undefined;
  assert.equal(await launched.signIn(), true);
  assert.notEqual(saved.value, initial.value);
  assert.equal((await (await browser(f, 'GetServer', initial)).json()).signedIn, false);
  assert.equal((await browser(f, 'SignOut', saved)).status, 200);
  delay = true;
  const reentry = assert.rejects(launched.signIn(), /could not save/);
  await writing.promise;
  process.kill(Number(await readFile(join(f.settings.data, 'server.pid'), 'utf8')), 'SIGKILL');
  await stopped.promise;
  resume.resolve();
  await reentry;
  assert.equal(saved, undefined);
  await assert.rejects(launched.stop(), /clean shutdown/);
});

test('Windows never imports a guest into a legacy workspace when Local AppData is unavailable', async t => {
  const f = await windowsFixture(t);
  f.settings.workerDir = undefined;
  const launched = await f.start('Open server only');
  assert.equal(launched.role, 'server');
  assert.match(f.prompts[0].detail, /Local AppData/);
  await launched.stop();
  assert.ok(!(await f.log()).includes('setup'));
});

test('an unwritable logout marker prevents revocation and allows a safe retry', async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start();
  const marker = join(f.settings.data, 'website.signed-out');
  // A directory blocks exclusive creation even in privileged test environments.
  await mkdir(marker);
  const blocked = await browser(f, 'SignOut');
  assert.equal(blocked.status, 503);
  assert.equal(blocked.headers.get('set-cookie'), null);
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2']);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  await rm(marker, { recursive: true });
  const reply = await browser(f, 'SignOut');
  assert.equal(reply.status, 200);
  assert.match(reply.headers.get('set-cookie'), /Max-Age=0/);
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'revoke 2']);
  await launched.stop();
  await (await f.start()).stop();
  assert.equal(f.cookies.length, 1);
});

test('Quit lets a pending explicit logout commit before revoking management', { timeout: 10000 }, async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start();
  const hold = join(f.settings.data, 'hold-logout');
  const marker = join(f.settings.data, 'website.signed-out');
  await writeFile(hold, '');
  const logout = browser(f, 'SignOut');
  try {
    for (let i = 0; i < 100 && !(await f.auth()).includes('holding 2'); i++) await sleep(10);
    assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'holding 2']);
    assert.equal(await readFile(marker, 'utf8'), '');
    assert.equal((await browser(f, 'SignOut')).status, 503);
    await assert.rejects(launched.signIn(), /unavailable/);
    assert.equal((await (await launched.fetch(sessionPath + 'GetServer', post)).json()).signedIn, true);
    const quit = launched.stop();
    await sleep(50);
    assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'holding 2']);
    await rm(hold);
    const reply = await logout;
    assert.equal(reply.status, 200);
    assert.match(reply.headers.get('set-cookie'), /Max-Age=0/);
    await quit;
  } finally {
    await rm(hold, { force: true });
  }
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'holding 2', 'revoke 2', 'revoke 1']);
  await (await f.start()).stop();
  assert.equal(f.cookies.length, 1);
});

test('a lost reply after revocation cannot silently restore a window on restart', async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start();
  await writeFile(join(f.settings.data, 'lose-reply'), '');
  assert.equal((await browser(f, 'SignOut')).status, 502);
  assert.deepEqual(f.removed, [[f.settings.url.origin, 'lgtm_session']]);
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, false);
  await launched.stop();
  assert.deepEqual(await f.auth(), ['issue 1', 'issue 2', 'revoke 2', 'revoke 1']);
  await (await f.start()).stop();
  assert.equal(f.cookies.length, 1);
});

test('Quit during native startup keeps the website unavailable and releases the port without signing in', { timeout: 5000 }, async t => {
  const f = await fixture(t, 'server');
  await mkdir(f.settings.data);
  await writeFile(join(f.settings.data, 'hold-ready'), '');
  const startup = Promise.withResolvers();
  const quit = new AbortController();
  const stopped = assert.rejects(f.start({ signal: quit.signal, progress: message => {
    if (message.includes('Starting the local server')) startup.resolve();
  } }), { name: 'AbortError' });
  await startup.promise;
  try {
    const reply = await fetch(new URL('/healthz', f.settings.url));
    assert.equal(reply.status, 503);
    assert.equal(f.cookies.length, 0);
  } finally {
    quit.abort();
    await stopped;
  }
  assert.deepEqual(await f.log(), ['server', 'server stopped']);
  await assert.rejects(fetch(f.settings.url));
});

test('a foreign origin cannot reserve the desktop sign-out marker', async t => {
  const f = await fixture(t, 'server');
  const launched = await f.start();
  const response = await fetch(new URL(sessionPath + 'SignOut', f.settings.url), {
    ...post, headers: { ...post.headers, origin: 'https://other.test', cookie: 'lgtm_session=' + f.cookies[0].value },
  });
  assert.equal(response.status, 403);
  await assert.rejects(readFile(join(f.settings.data, 'website.signed-out')), { code: 'ENOENT' });
  assert.equal((await (await browser(f, 'GetServer')).json()).signedIn, true);
  await launched.stop();
});

test('a native laptop checks Git and accounts via its management session and detaches on stop', async t => {
  const f = await fixture(t);
  const power = new EventEmitter();
  const logs = personalLogs(LogWindow);
  const service = await f.start({ logs, connectivity: { online: () => true, power, settleMs: 10 } });
  for (let i = 0; i < 100 && !(await f.log()).includes('checked local accounts'); i++) await sleep(25);
  assert.ok((await f.log()).includes('checked local accounts'));
  assert.ok((await f.log()).includes('checked Git'));
  assert.ok((await logs.show()).read().rows.some(r => r.source === 'desktop' && r.message.startsWith('local_git_checked')));
  await service.stop();
  assert.equal(power.listenerCount('resume'), 0);
});
