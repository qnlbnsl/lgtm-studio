// Run through deploy/test/desktop-real.sh. The real desktop, server and runner work in one container
// without a network: Personal with its own key store, and a second server with PostgreSQL.
// Each launch is a new desktop on the same profile. The steps go through the page, as a person's do.
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { existsSync, readFileSync, writeSync } from 'node:fs';
import { createServer } from 'node:http';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';

const root = process.env.STUDIO_CHECK_ROOT, launch = process.env.STUDIO_CHECK_LAUNCH;
const address = process.env.STUDIO_CHECK_SERVER;
const ticks = join(root, 'job');

if (!process.versions.electron) {
  for (const launch of ['cancel', 'approve', 'away', 'stopped', 'return']) {
    execFileSync(createRequire(import.meta.url)('electron'), ['--no-sandbox', '--disable-gpu', '--password-store=gnome-libsecret', import.meta.filename],
      { env: { ...process.env, STUDIO_CHECK_LAUNCH: launch }, stdio: 'inherit', timeout: 240_000 });
    console.log('launch passed: ' + launch);
  }
  process.exit(0);
}
const { app, BrowserWindow, dialog } = await import('electron');

async function until(check, what, seconds = 60) {
  for (const end = Date.now() + seconds * 1000; Date.now() < end; await sleep(100)) {
    const value = await check();
    if (value) return value;
  }
  throw new Error('Timed out: ' + what);
}
const run = async code => BrowserWindow.getAllWindows()[0].webContents.executeJavaScript(`(() => { ${code} })()`);
const windows = () => BrowserWindow.getAllWindows();
/** Waits until the one window shows every text. */
const shows = (...texts) => until(async () => windows().length === 1 && !windows()[0].webContents.isLoading() &&
  await run(`return ${JSON.stringify(texts)}.every(text => document.body.innerText.includes(text))`).catch(() => false), 'the page shows ' + texts.join(', '));
const click = (name, within = 'body') => until(() => run(`
  const button = [...document.querySelectorAll(${JSON.stringify(within)} + ' button')].find(one => one.innerText.trim() === ${JSON.stringify(name)} && !one.disabled);
  button?.click(); return !!button;`).catch(() => false), 'the button ' + name);
const type = (selector, value) => until(() => run(`
  const field = document.querySelector(${JSON.stringify(selector)});
  if (!field || field.disabled) return false;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(field, ${JSON.stringify(value)});
  field.dispatchEvent(new Event('input', { bubbles: true }));
  return true;`).catch(() => false), 'the field ' + selector);
const go = hash => run(`location.hash = ${JSON.stringify(hash)}`);
const desktop = async (action, value) => windows()[0].webContents.executeJavaScript(`studioDesktop.command(${JSON.stringify(action)}, ${JSON.stringify(value ?? null)})`);
/** The first message of a watch on the server that the window shows. `then` runs before the watch ends. */
const watch = async (method, request = {}, then = 'message') => windows()[0].webContents.executeJavaScript(`(async () => {
  const body = new TextEncoder().encode(${JSON.stringify(JSON.stringify(request))}), frame = new Uint8Array(5 + body.length);
  new DataView(frame.buffer).setUint32(1, body.length); frame.set(body, 5);
  const stop = new AbortController();
  const reply = await fetch('/lgtm.v1.${method}', { method: 'POST', credentials: 'include', signal: stop.signal,
    headers: { 'content-type': 'application/connect+json', 'connect-protocol-version': '1' }, body: frame });
  const { value } = await reply.body.getReader().read();
  const size = new DataView(value.buffer, value.byteOffset).getUint32(1);
  const message = JSON.parse(new TextDecoder().decode(value.slice(5, 5 + size)));
  const call = async (method, body) => {
    const reply = await fetch('/lgtm.v1.' + method, { method: 'POST', credentials: 'include', body: JSON.stringify(body),
      headers: { 'content-type': 'application/json', 'connect-protocol-version': '1', 'lgtm-request-key': crypto.randomUUID() } });
    if (!reply.ok) throw new Error(method + ': ' + await reply.text());
    return reply.json();
  };
  try { return await (${then}); } finally { stop.abort(); }
})()`);
const machines = async () => (await watch('RunnerService/WatchRunners')).all?.runners ?? [];
/** Starts a job in a terminal of the machine. It writes its process and a count twice a second. */
async function startJob(runnerId) {
  // A new server has terminals turned off.
  await watch('SettingsService/WatchServiceSettings', {}, `(async () => {
    const { settings } = message.all.views[0];
    await call('SettingsService/SetServiceSettings', { baseRevision: settings.revision, settings: { ...settings, terminalsEnabled: true } });
  })()`);
  const { terminal } = await watch('RunnerService/WatchRunners', {}, `call('TerminalService/OpenTerminal', ${JSON.stringify({ place: { runnerId }, name: 'Job', cols: 80, rows: 24 })})`);
  const line = `n=0; while sleep 0.5; do n=$((n+1)); echo $$ $n > ${ticks}.new; mv ${ticks}.new ${ticks}; done\n`;
  await watch('TerminalService/AttachTerminal', { terminalId: terminal.id }, `(async () => {
    const { attachId } = message.attached;
    await call('TerminalService/WriteTerminal', { terminalId: '${terminal.id}', attachId, sequence: '1', data: btoa(${JSON.stringify(line)}) });
  })()`);
  await until(() => existsSync(ticks), 'the job runs');
  return terminal.id;
}
const job = () => { const [process, count] = readFileSync(ticks, 'utf8').trim().split(' ').map(Number); return { process, count }; };
/** The job is the same process, and it has counted on since `before`. */
const continues = async (before, what) => {
  await until(() => job().count >= before.count + 4, what);
  assert.equal(job().process, before.process);
  return job();
};
const online = (...names) => until(async () => {
  const all = await machines().catch(() => []);
  return all.length === names.length && names.every(name => all.some(one => one.name === name && one.state === 'RUNNER_STATE_ONLINE'));
}, 'online machines: ' + names.join(', '), 90);

app.setPath('userData', join(root, 'profile'));
process.env.LGTM_DESKTOP_RESOURCES = join(root, 'resources');
const prompts = [];
dialog.showMessageBox = async (...args) => { prompts.push(args.at(-1)); return { response: 2 }; };
dialog.showErrorBox = (_title, text) => { prompts.push({ error: text }); };
const saved = () => JSON.parse(readFileSync(join(root, 'profile/studio.json'), 'utf8'));

/** Opens the server from another installation, which left no session behind. */
async function signIn() {
  void desktop('server', address).catch(() => {});
  await type('input[type=password]', process.env.STUDIO_CHECK_PASSWORD);
  await run(`document.querySelector('input[type=password]').form.requestSubmit()`);
}
async function toPersonal() {
  void desktop('personal').catch(() => {});
  await until(async () => windows().length === 1 && !windows()[0].webContents.isLoading() &&
    await run('return studioDesktop.site').catch(() => {}) === 'personal', 'Personal replaces the window of the server');
}
/** One request to a service of the server that the window shows. */
const call = async (method, body) => windows()[0].webContents.executeJavaScript(`(async () => {
  const reply = await fetch('/lgtm.v1.${method}', { method: 'POST', credentials: 'include', body: ${JSON.stringify(JSON.stringify(body))},
    headers: { 'content-type': 'application/json', 'connect-protocol-version': '1', 'lgtm-request-key': crypto.randomUUID() } });
  if (!reply.ok) throw new Error(await reply.text());
  return reply.json();
})()`);
const community = () => JSON.parse(readFileSync(join(root, 'profile/addons.json'), 'utf8'));
const dashboard = 'Local dashboard';
const onHome = async shown => {
  await go('#/home');
  await until(() => run(`const tabs = document.querySelector('.hc-tabs'); return !!tabs && tabs.innerText.includes(${JSON.stringify(dashboard)}) === ${shown}`)
    .catch(() => false), shown ? 'the dashboard is on Home' : 'the dashboard is not on Home');
};
const flip = () => until(() => run(`const one = document.querySelector('.addons-community [role=switch]'); one?.click(); return !!one`), 'the community switch');

/** The desktop reads the public list, and a dashboard from this computer appears only with the device's consent. */
async function useCommunity() {
  await until(() => existsSync(join(root, 'profile/addons.json')), 'the switch has a file');
  assert.equal(community().on, false, 'a new device starts with community add-ons off');
  // The server has no address of a list. The one it shows was read by this desktop.
  const { index } = (await until(async () => {
    const catalog = (await watch('AddonService/WatchAddons')).all;
    return catalog.index?.state === 'current' && catalog;
  }, 'the desktop reports the list'));
  assert.equal(index.generated, '2026-12-14T00:00:00Z');
  const [machine] = await machines();
  const { id } = await call('AddonService/CreateFromTemplate', { kind: 'dashboard', name: dashboard, machineId: machine.id, folder: join(root, 'dashboard') });
  await call('AddonService/SetAddonOn', { id, on: true });
  await onHome(false);
  await go('#/settings?section=addons');
  await shows(dashboard, 'Off on this device');
  await flip();
  await until(() => community().on, 'the switch is on');
  await onHome(true);
}

/** The switch survived the restart. Pages that crash before they are ready turn it off again. */
async function crashCommunity() {
  assert.equal(community().on, true);
  await onHome(true);
  // The load after the restart must count as good first, or the crashes below start from one.
  await until(() => community().starts === 0, 'the page counts as started', 30);
  const host = windows()[0].webContents;
  for (const starts of [1, 2, 0]) {
    const gone = new Promise(resolve => host.once('render-process-gone', resolve));
    host.forcefullyCrashRenderer();
    await gone;
    host.reload();
    await until(() => community().starts === starts && community().on === (starts > 0), 'page load ' + starts, 30);
  }
  assert.equal(community().reason, 'failed');
  await onHome(false);
  await go('#/settings?section=addons');
  await shows('Off after repeated failed starts', 'Off on this device');
}
const listed = async () => (await desktop('list')).items.map(one => [one.key, one.running]);

const steps = {
  async cancel() {
    await shows('How do you want to use Studio?');
    assert.equal(existsSync(join(root, 'profile/native')), false, 'nothing of Personal exists before the choice');
    await click('Start');
    await until(async () => (await desktop('list').catch(() => {}))?.active === 'personal', 'Personal opens', 150);
    await online('This computer');
    await click('Skip setup');
    await until(() => run(`return location.hash === '#/home'`), 'Home opens');
    await useCommunity();

    await signIn();
    await shows('Add this computer');
    await click('Cancel request');
    // A new server opens its setup first.
    await click('Skip setup');
    await until(() => run(`return !document.body.innerText.includes('Skip setup')`), 'the setup ends');
    // The setup leaves for Home by itself. Another page opened before that would be replaced.
    await until(() => run(`return location.hash === '#/home'`), 'Home opens');
    await go('#/machines');
    await shows('Computers', 'Canceled');
    assert.deepEqual(await machines(), []);
    assert.deepEqual((await desktop('list')).items.map(one => [one.key, one.running]), [['personal', true], [address, false]]);
  },
  async approve() {
    // The session of the server survives the restart, and the canceled request is not made again.
    await until(async () => (await desktop('list').catch(() => {}))?.active === address, 'the server opens again');
    await until(() => run(`return !!document.querySelector('nav')`).catch(() => false), 'the signed-in page');
    await go('#/machines');
    await shows('Computers', 'Canceled', 'Request again');
    assert.equal(await run(`return !!document.querySelector('[role=dialog]')`), false);
    await click('Request again');
    await click('Approve', 'section');
    await until(async () => (await machines().catch(() => [])).length === 1, 'the computer joins');
    const [machine] = await machines();
    await online(machine.name);
    assert.deepEqual([machine.runsAgents, machine.runsTests, machine.runsPreviews], [true, true, true]);
    assert.equal((await desktop('computer')).runnerId, machine.id);
    assert.equal(Object.keys(saved().runners).length, 1);
    await until(() => run(`return !document.body.innerText.includes('Canceled') && !document.body.innerText.includes('Request again')`), 'the request leaves the page');
    await toPersonal();
  },
  async away() {
    // The runner started behind Personal, and it is the server's one entry before and after the switch.
    await until(async () => (await desktop('list').catch(() => {}))?.active === 'personal', 'Personal opens again', 150);
    const both = [['personal', true], [address, true]];
    await until(async () => (await listed()).every(([, running]) => running), 'both services run');
    assert.deepEqual(await listed(), both);
    await crashCommunity();
    await signIn();
    const [machine] = await until(async () => { const all = await machines().catch(() => []); return all.length && all; }, 'the machine is still there');
    await online(machine.name);
    assert.deepEqual(await listed(), both);
    assert.equal((await desktop('computer')).running, true);
    // Work on this computer goes on while the window shows Personal, and it is still there afterwards.
    const terminal = await startJob(machine.id), before = job();
    await toPersonal();
    const during = await continues(before, 'the job counts on behind Personal');
    await signIn();
    await online(machine.name);
    await continues(during, 'the job counts on after the return');
    const open = (await watch('TerminalService/WatchTerminals')).all.terminals.filter(one => one.state === 'TERMINAL_STATE_OPEN');
    assert.deepEqual(open.map(one => one.id), [terminal]);
    assert.deepEqual(await desktop('stop', address), { stopped: true });
    await until(async () => (await machines())[0].state !== 'RUNNER_STATE_ONLINE', 'the machine goes offline');
    assert.equal(saved().runners[address].on, false);
  },
  async stopped() {
    // The launch opens on the server and leaves its stopped runner alone.
    await until(async () => (await desktop('list').catch(() => {}))?.active === address, 'the server opens again');
    const [machine] = await until(async () => { const all = await machines().catch(() => []); return all.length && all; }, 'the machine is still there');
    await sleep(5000);
    assert.notEqual((await machines())[0].state, 'RUNNER_STATE_ONLINE');
    assert.deepEqual((await listed())[1], [address, false]);
    assert.equal(saved().runners[address].on, false);
    assert.deepEqual(await desktop('server', address), { open: true });
    await online(machine.name);
    assert.equal(saved().runners[address].on, true);
  },
  async return() {
    await until(async () => (await desktop('list').catch(() => {}))?.active === address, 'the server opens again');
    const [machine] = await until(async () => { const all = await machines().catch(() => []); return all.length && all; }, 'the machine is still there');
    await online(machine.name);
    // The computer already runs a runner of this server, so nothing asks for it again.
    await sleep(2000);
    assert.equal(await run(`return !!document.querySelector('[role=dialog]')`), false);
    await until(async () => (await desktop('list')).items.every(one => one.running), 'Personal and the server both run');
    // Stopping this computer's runner leaves the server and Personal running.
    assert.deepEqual(await desktop('stop', address), { stopped: true });
    await until(async () => (await machines())[0].state !== 'RUNNER_STATE_ONLINE', 'the machine goes offline');
    await toPersonal();
    await online('This computer');
    assert.equal((await desktop('server', address.replace(/:\d+/, ':18877'))).error, 'This address is Personal on this computer.');
  },
};

if (launch === 'cancel') {
  const list = createServer((_request, reply) => reply.end('{"schema":1,"generated":"2026-12-14T00:00:00Z","recommended":[],"addons":[]}'));
  await new Promise(resolve => list.listen(0, '127.0.0.1', resolve));
  process.env.LGTM_ADDONS_URL = `http://127.0.0.1:${list.address().port}/addons.json`;
} else process.env.LGTM_ADDONS_URL = 'off';

await import('../main.mjs');
app.whenReady().then(steps[launch]).then(() => {
  assert.deepEqual(prompts.filter(one => one.error), []);
  app.quit();
}).catch(async error => {
  const page = await run('return document.body.innerText.slice(0, 1500)').catch(() => '');
  writeSync(2, (error?.stack ?? error) + '\n' + JSON.stringify({ prompts, page }) + '\n');
  app.exit(1);
});
