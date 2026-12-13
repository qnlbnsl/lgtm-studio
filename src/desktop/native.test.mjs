import assert from 'node:assert/strict';
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createServer } from 'node:net';
import { once } from 'node:events';
import { setTimeout as sleep } from 'node:timers/promises';
import test from 'node:test';
import { readSettings } from './settings.mjs';
import { startNative } from './native.mjs';

// Real executable children, actual loopback listeners and the same resource tree as the package.
const server = `#!/usr/bin/env node
const { appendFileSync: log } = require('node:fs');
const http = require('node:http');
const env = process.env;
const record = text => log('events', text + '\\n');
if (env.LGTM_SERVER_PROFILE !== 'local' || env.LGTM_POSTGRES_URL || env.LGTM_OPENBAO_ADDR ||
    !env.LGTM_WEB_PASSWORD || !env.LGTM_DATA_FOLDER || !env.LGTM_CLIENT_DOWNLOADS) process.exit(2);
if (process.argv[2]) {
  if (process.argv.slice(2).join(' ') !== 'join-token --hosts-server') process.exit(3);
  record('token');
  console.log('lgtm1_private_fixture');
  process.exit(0);
}
require('node:fs').mkdirSync(env.LGTM_DATA_FOLDER, {recursive:true,mode:0o700});
record('server');
const service = http.createServer(async (req,res) => {
  if (req.url === '/healthz' || req.url === '/internal/website-access') return res.writeHead(204).end();
  if (req.headers.origin !== env.LGTM_PUBLIC_URL || req.headers.host !== new URL(env.LGTM_PUBLIC_URL).host) return res.writeHead(403).end();
  if (req.url.endsWith('/SignIn')) {
    let data = '';
    for await (const chunk of req) data += chunk;
    if (JSON.parse(data).password !== env.LGTM_WEB_PASSWORD) return res.writeHead(401).end();
    const editor = await fetch(env.LGTM_OPENPENCIL_URL);
    if (await editor.text() !== 'editor') return res.writeHead(500).end();
    record('signed in');
    res.setHeader('Set-Cookie', 'lgtm_session=fixture; Path=/; HttpOnly; SameSite=Strict');
    return res.end(JSON.stringify({result:'SIGN_IN_RESULT_SIGNED_IN'}));
  }
  if (req.headers.cookie !== 'lgtm_session=fixture') return res.writeHead(401).end();
  if (req.url.endsWith('/ApproveClient') && req.headers['lgtm-request-key']) {
    if (require('node:fs').existsSync('delay-approval')) return res.writeHead(503).end();
    record('approved');
    return res.end('{}');
  }
  if (req.url.endsWith('/WatchClients')) {
    const body = Buffer.from(JSON.stringify({all:{clients:[{id:'local',state:'CLIENT_STATE_ONLINE'}]}}));
    const header = Buffer.alloc(5);
    header.writeUInt32BE(body.length, 1);
    return res.end(Buffer.concat([header,body]));
  }
  res.end(JSON.stringify({signedIn:true}));
});
service.listen(+env.LGTM_LISTEN_ADDR.split(':')[1], '127.0.0.1', () => console.log(JSON.stringify({msg:'link_signing_key_loaded'})));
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
  fs.writeFileSync(env.LGTM_CLIENT_STATE_DIR + '/identity.json', JSON.stringify({machineId:'local',address:process.argv[3]}),{mode:0o600});
} else if (op === 'run') {
  console.error(JSON.stringify({msg:'client_starting'}));
  process.stdin.resume().on('end', () => setTimeout(() => {record('client stopped'); process.exit(0);}, 50));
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
  const resources = join(root, 'resources');
  const settings = readSettings({ here: root, userData: root, resources, env: role === 'client'
    ? { LGTM_DESKTOP_PROFILE: 'client', LGTM_DESKTOP_URL: 'https://remote.test' }
    : { LGTM_DESKTOP_ROLE: role } });
  if (role !== 'client') {
    settings.url.port = await freePort();
    settings.serverURL.port = await freePort();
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
  for (const [name, text] of [['server', server], ['client', client]]) {
    if (name === 'server' && role === 'client') continue;
    await writeFile(join(resources, 'bin/lgtm-' + name), text, { mode: 0o700 });
  }
  const secrets = new Map();
  const safeStorage = {
    isAsyncEncryptionAvailable: async () => true, getSelectedStorageBackend: () => 'gnome_libsecret',
    encryptStringAsync: async value => { secrets.set('cipher', value); return Buffer.from('cipher'); },
    decryptStringAsync: async data => ({ result: secrets.get(data.toString()) }),
  };
  const cookies = [];
  const start = async (extra = {}) => {
    const service = await startNative({ settings, safeStorage, cookies: { set: async cookie => cookies.push(cookie) },
      env: { PATH: process.env.PATH, LGTM_WEB_PASSWORD: 'wrong', LGTM_OPENBAO_ADDR: 'wrong', LGTM_POSTGRES_URL: 'wrong' },
      ...extra });
    t.after(() => service.stop());
    return service;
  };
  const log = async () => (await readFile(join(settings.data || settings.clientDir, 'events'), 'utf8')).trim().split('\n');
  return { settings, safeStorage, cookies, start, log, secrets };
}

test('native launch signs in, approves once and waits for client shutdown before stopping the server', async t => {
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
  assert.equal(f.cookies[0].value, 'fixture');
  await Promise.all([launched.stop(), launched.stop()]);
  assert.deepEqual(await f.log(), ['server', 'signed in', 'token', 'join', 'approved', 'run', 'end-agents', 'client stopped', 'server stopped']);
  await assert.rejects(fetch(f.settings.url));
  const saved = f.secrets.get('cipher');
  await (await f.start()).stop();
  assert.equal(f.secrets.get('cipher'), saved);
  assert.equal((await f.log()).filter(line => line === 'join').length, 1);
});

test('a host without a client never enrolls or stops a client', async t => {
  const f = await fixture(t, 'server');
  await (await f.start()).stop();
  assert.deepEqual(await f.log(), ['server', 'signed in', 'server stopped']);
});

test('a remote client starts without server resources and keeps its own enrollment', async t => {
  const f = await fixture(t, 'client');
  await (await f.start()).stop();
  await rm(f.settings.tokenFile);
  await (await f.start()).stop();
  assert.deepEqual(await f.log(), ['join', 'run', 'end-agents', 'client stopped', 'run', 'end-agents', 'client stopped']);
  f.settings.clientURL = 'https://different.test';
  await assert.rejects(f.start(), /enrollment/);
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
  await writeFile(join(f.settings.resources, 'bin/lgtm-client'), '#!/bin/sh\necho private_fixture >&2\nexit 9\n');
  await assert.rejects(f.start(), error => /enroll/i.test(error.message) && !error.message.includes('private_fixture'));
  assert.deepEqual(await f.log(), ['server', 'signed in', 'token', 'server stopped']);
  await assert.rejects(fetch(f.settings.url));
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

test('changing client access updates the existing tray without restarting either service', async t => {
  const f = await fixture(t);
  const access = join(f.settings.data, 'server/client-access');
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
  else if (!fs.existsSync('worker') || fs.existsSync('partial')) console.log(JSON.stringify({state:'setup_required',enrolled:false}));
  else if (!fs.existsSync('guest')) console.log(JSON.stringify({state:'ready',enrolled:false}));
  else console.log(fs.readFileSync('guest','utf8'));
} else if (action === 'setup') {
  if (args[0] !== require('node:path').resolve(__dirname,'../worker/rootfs.tar') ||
      args[1] !== require('node:path').resolve('worker')) process.exit(2);
  fs.mkdirSync(args[1]);
} else if (action === 'check') {
  if (!args[0]?.startsWith('http://127.0.0.1:')) process.exit(7);
  if (fs.existsSync('unsafe')) process.exit(1);
} else if (action === 'join') {
  if (args[1] !== '-' || fs.readFileSync(0,'utf8').trim() !== 'lgtm1_private_fixture') process.exit(3);
  fs.writeFileSync('guest',JSON.stringify({state:'ready', enrolled:true, address:args[0],machineId:'00000000-0000-7000-8000-000000000007'}));
} else if (action === 'run') {
  if (process.env.LGTM_STOP_ON_STDIN_EOF !== 'true') process.exit(4);
  console.error(JSON.stringify({msg:'client_starting'}));
  process.stdin.resume().on('end',()=>{record('worker stopped');process.exit(0);});
} else if (action !== 'end-agents') process.exit(5);
`;

async function windowsFixture(t) {
  const f = await fixture(t);
  const { data, resources } = f.settings;
  await mkdir(data, {mode:0o700});
  await mkdir(join(resources,'worker'));
  await writeFile(join(resources, 'worker/rootfs.tar'), 'fixture');
  await writeFile(join(resources, 'worker/rootfs.tar.sha256'), 'fixture');
  await writeFile(join(resources,'bin/lgtm-server.exe'),server.replace("id:'local'", "id:'00000000-0000-7000-8000-000000000007'"), {mode:0o700});
  await writeFile(join(resources,'bin/lgtm-client.exe'),worker,{mode:0o700});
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

test('unavailable Windows prerequisites allow an explicit server-only launch without a host client', async t => {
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
