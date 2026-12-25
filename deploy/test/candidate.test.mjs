// Linux. Run with node --test deploy/test/candidate.test.mjs after installing
// the website dependencies, Chromium and the Go modules.
import assert from 'node:assert/strict';
import { spawn, execFileSync } from 'node:child_process';
import { createHash, randomBytes } from 'node:crypto';
import { once } from 'node:events';
import { existsSync, mkdirSync, readdirSync, readFileSync, renameSync, rmSync, statSync, symlinkSync, unlinkSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:net';
import { basename, dirname, join } from 'node:path';
import { createInterface } from 'node:readline';
import test from 'node:test';
import { setTimeout as pause } from 'node:timers/promises';
import { chromium } from '@playwright/test';

const command = 'scripts/candidate';
const run = (...args) => execFileSync(command, args, { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
const ask = (op, candidate) => JSON.parse(run(op, candidate.folder));
const list = () => run('list').trim().split('\n').filter(Boolean).map(line => JSON.parse(line));

async function start(t, ...args) {
  const child = spawn(command, ['start', ...args], {
    stdio: ['ignore', 'pipe', 'inherit'],
    env: { ...process.env, LGTM_TEST_POSTGRES: 'invalid', LGTM_SERVER_PROFILE: 'invalid',
      LGTM_WEB_PASSWORD: 'wrong', LGTM_LISTEN_ADDR: 'invalid', LGTM_DATA_FOLDER: '/nonexistent',
      LGTM_SERVER_BEHIND: 'invalid', LGTM_OPENBAO_ADDR: 'invalid', LGTM_STOP_ON_STDIN_EOF: 'true' },
  });
  const exited = once(child, 'exit');
  t.after(async () => {
    if (child.exitCode === null && !child.signalCode) child.kill();
    await exited;
  });
  const lines = createInterface({ input: child.stdout });
  const first = await Promise.race([once(lines, 'line'), exited.then(() => { throw Error('Startup failed'); })]);
  lines.on('line', () => assert.fail('Unexpected extra line on standard output'));
  const info = JSON.parse(first[0]);
  const { build, address, folder, agent, repository } = info;
  if (existsSync('.git')) {
    assert.equal(info.commit, execFileSync('git', ['rev-parse', 'HEAD'], { encoding: 'utf8' }).trim());
    assert.ok(build.startsWith(info.commit + (info.dirty ? '-dirty-' : '-clean-')));
  } else {
    assert.equal(info.commit, null);
    assert.equal(info.dirty, null);
    assert.ok(build.startsWith('archive-'));
  }
  assert.equal(agent, 'scripted');
  assert.equal(new URL(address).hostname, '127.0.0.1');
  assert.ok(repository.startsWith(folder + '/'));
  assert.ok(existsSync(join(repository, '.git')));
  const proof = await (await fetch(address + '/.candidate/build')).json();
  assert.deepEqual(proof, { build, digests: info.digests });
  const digest = path => createHash('sha256').update(readFileSync(path)).digest();
  const site = join(folder, 'site');
  const website = createHash('sha256');
  for (const name of readdirSync(site, { recursive: true }).sort()) {
    const path = join(site, name);
    if (statSync(path).isFile()) website.update(name + '\0').update(digest(path));
  }
  assert.deepEqual(info.digests, {
    server: digest(join(folder, 'fixture')).toString('hex'),
    runner: digest(join(folder, 'lgtm-runner')).toString('hex'),
    website: website.digest('hex'),
  });
  assert.ok(!existsSync(join(folder, 'go-build')));
  t.diagnostic('Verified build ' + proof.build);
  assert.equal(ask('status', info).runner, info.runner);
  return { ...info, child, exited };
}

async function gone(info) {
  await info.exited;
  for (let n = 0; n < 300 && existsSync(info.folder); n++) await pause(100);
  assert.equal(existsSync(info.folder), false);
  for (const pid of [info.serverPid, info.runnerPid]) assert.equal(existsSync('/proc/' + pid), false);
  for (const address of [info.address, info.serverAddress]) {
    const listener = createServer();
    listener.listen(Number(new URL(address).port), '127.0.0.1');
    await once(listener, 'listening');
    listener.close();
  }
}

function checkLeftovers(t, info) {
  const stale = join(dirname(info.folder), 'lgtm-c-' + randomBytes(6).toString('hex'));
  mkdirSync(stale, { mode: 0o700 });
  t.after(() => rmSync(stale, { recursive: true, force: true }));
  const mark = join(stale, '.studio-candidate');
  writeFileSync(mark, readFileSync(join(info.folder, '.studio-candidate')));
  assert.throws(() => run('start', '--postgres', mark), /Expected a disposable loopback/);
  assert.throws(() => run('remove', stale));
  assert.ok(!list().some(x => x.folder === stale));
  const { dev, ino } = statSync(stale, { bigint: true });
  writeFileSync(mark, `studio-candidate-v1 ${basename(stale)} ${dev} ${ino}`);
  assert.deepEqual(list().find(x => x.folder === stale), { folder: stale, active: false });
  run('remove', stale);
  assert.ok(!existsSync(stale));
}

async function visit(browser, info) {
  const page = await browser.newPage({ viewport: { width: 375, height: 780 } });
  await page.route('**/*', route => new URL(route.request().url()).origin === info.address ? route.continue() : route.abort());
  await page.goto(info.address + '/#/home');
  await page.getByLabel('Password', { exact: true }).fill(readFileSync(join(info.folder, 'password'), 'utf8'));
  await page.getByRole('button', { name: 'Sign in', exact: true }).click();
  await page.getByText('browser-repository', { exact: true }).filter({ visible: true }).first().waitFor();
  return page;
}

// follow plays an agent of a candidate that was started with --follow.
async function follow(page, info) {
  await page.evaluate(async body => {
    const hex = Date.now().toString(16).padStart(12, '0');
    const reply = await fetch('/lgtm.v1.ProjectService/CreateProject', { method: 'POST', body: JSON.stringify(body), headers: {
      'Content-Type': 'application/json', 'Connect-Protocol-Version': '1',
      'Lgtm-Request-Key': `${hex.slice(0, 8)}-${hex.slice(8)}-7000-a000-000000000001` } });
    if (!reply.ok) throw Error(await reply.text());
  }, { runnerId: info.runner, repositoryId: info.repositoryId, harness: 'claude', goal: 'Follow the caller.' });
  const appears = async find => {
    for (let n = 0; n < 600; n++) {
      const found = find();
      if (found) return found;
      await pause(100);
    }
    throw Error('Waited too long for a marker file');
  };
  const start = (await appears(() => readdirSync(info.markers).find(name => name.endsWith('-agent.json')))).slice(0, -'agent.json'.length);
  const act = (number, action) => {
    const path = join(info.markers, `${start}do-${number}`);
    writeFileSync(path + '.next', JSON.stringify(action));
    renameSync(path + '.next', path);
  };
  act(1, { where: 'place' });
  await appears(() => existsSync(join(info.markers, start + 'place')));
  act(2, { end: true });
  return readFileSync(join(info.markers, start + 'place'), 'utf8');
}

test('two builds have independent data, a surviving turn and bounded lifetimes', {timeout: 900_000}, async t => {
  const [a, b] = await Promise.all([start(t), start(t, '--follow')]);
  for (const key of ['build', 'address', 'serverAddress', 'folder', 'runner', 'repositoryId']) assert.notEqual(a[key], b[key]);
  assert.ok(!readFileSync(join(a.folder, 'password')).equals(readFileSync(join(b.folder, 'password'))));
  checkLeftovers(t, a);
  assert.equal(list().filter(x => [a.folder, b.folder].includes(x.folder) && x.active).length, 2);
  const browser = await chromium.launch();
  t.after(() => browser.close());
  const page = await visit(browser, a);
  assert.match(await follow(await visit(browser, b), b), /worktrees/);
  const step = ask('step', a);
  assert.equal(step.output, 'Candidate started.');
  process.kill(step.serverPid, 'SIGKILL');
  assert.equal(ask('status', b).build, b.build);
  const next = ask('restart', a);
  assert.notEqual(next.serverPid, step.serverPid);
  assert.deepEqual(next.digests, a.digests);
  const finished = ask('finish', a);
  for (const key of ['step', 'turn', 'runner', 'project', 'build']) assert.equal(finished[key], step[key]);
  assert.equal(finished.output, 'Candidate started. Candidate finished.');
  await page.reload();
  await page.getByText('browser-repository', { exact: true }).filter({ visible: true }).first().waitFor();
  const alias = join(b.folder, 'unowned');
  symlinkSync(a.folder, alias);
  assert.throws(() => run('remove', alias));
  unlinkSync(alias);
  assert.throws(() => run('remove', a.repository));
  assert.equal(ask('status', a).build, a.build);
  run('remove', a.folder);
  await gone({ ...a, serverPid: next.serverPid });
  assert.equal(ask('status', b).build, b.build);
  b.child.kill('SIGKILL');
  await gone(b);
});

function children(pid) {
  const tasks = `/proc/${pid}/task`;
  return readdirSync(tasks).flatMap(tid => {
    try {
      return readFileSync(join(tasks, tid, 'children'), 'utf8').trim().split(/\s+/).filter(Boolean).map(Number);
    } catch (error) {
      if (error.code === 'ENOENT') return [];
      throw error;
    }
  });
}

test('remove waits for orphaned guards when the supervisor and runner die together', { timeout: 900_000 }, async t => {
  const info = await start(t);
  ask('step', info);
  const [supervisor] = children(info.child.pid);
  assert.ok(supervisor && children(supervisor).includes(info.runnerPid));
  const tracked = new Set([supervisor]);
  for (const pid of tracked) {
    for (const child of children(pid)) tracked.add(child);
  }
  assert.ok(tracked.size > 3, 'expected a live agent under the runner');
  process.kill(supervisor, 'SIGSTOP');
  try {
    process.kill(info.runnerPid, 'SIGKILL');
  } finally {
    process.kill(supervisor, 'SIGKILL');
  }
  run('remove', info.folder);
  for (const pid of tracked) assert.ok(!existsSync('/proc/' + pid), 'surviving process ' + pid);
  await gone(info);
});
