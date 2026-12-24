import assert from 'node:assert/strict';
import { EventEmitter } from 'node:events';
import { test } from 'node:test';
import { setTimeout as sleep } from 'node:timers/promises';
import { startLocalChecks } from './local-checks.mjs';

function setup(t, { online = true, enabled = true, account } = {}) {
  const stop = new AbortController();
  t.after(() => stop.abort());
  const power = new EventEmitter();
  const state = { power, stop, enabled, online, requests: [], git: [], diagnostics: [] };
  const request = async (path, options) => {
    if (path.endsWith('/WatchRepositories')) {
      const frame = Buffer.from(JSON.stringify({ all: { repositories: [{ folders: [
        { runnerId: 'remote', id: 'remote-folder' }, { runnerId: 'local', id: 'bad' },
        { runnerId: 'local', id: 'ok' }, { runnerId: 'local', id: 'ok' },
      ] }] } }));
      const prefix = Buffer.alloc(5);
      prefix.writeUInt32BE(frame.length, 1);
      return new Response(Buffer.concat([prefix, frame]));
    }
    const body = JSON.parse(options.body);
    if (path === '/lgtm.v1.GitService/GetGitStatus') {
      state.git.push(body.checkout.folderId);
      if (body.checkout.folderId === 'bad') throw Error('private path');
      return new Response('{}');
    }
    assert.equal(path, '/lgtm.v1.RunnerService/RecheckLocalAccounts');
    assert.deepEqual(body, { id: 'local' });
    state.requests.push(options.headers['Lgtm-Request-Key']);
    return account?.(state.requests.length) ?? new Response('{}');
  };
  startLocalChecks({ request, id: 'local', signal: stop.signal, power, online: () => state.online,
    enabled: () => state.enabled, tickMs: 5, settleMs: 5, retryMs: 5,
    diagnostic: (_kind, line) => state.diagnostics.push(line) });
  return state;
}

async function until(done) {
  for (let i = 0; i < 150 && !done(); i++) await sleep(10);
  assert.ok(done());
}

test('offline launch checks Git locally, then validates once when connectivity comes back', async t => {
  const s = setup(t, { online: false });
  await until(() => s.git.length === 2);
  assert.deepEqual(s.git, ['bad', 'ok']);
  assert.equal(s.requests.length, 0);
  s.online = true;
  await until(() => s.requests.length === 1);
  await sleep(30);
  assert.equal(s.requests.length, 1);
  assert.match(s.diagnostics.join(' '), /local_git_check_failed/);
  assert.doesNotMatch(s.diagnostics.join(' '), /private path|remote-folder/);
});

test('wake coalesces and retrying a lost reply reuses the same key', async t => {
  const s = setup(t, { account(n) { if (n === 1) throw Error('lost'); } });
  await until(() => s.requests.length === 2);
  assert.ok(s.requests[0]);
  assert.equal(s.requests[0], s.requests[1]);
  s.power.emit('resume');
  s.power.emit('resume');
  await until(() => s.requests.length === 3);
  assert.notEqual(s.requests[1], s.requests[2]);
  s.online = false;
  await sleep(30);
  s.online = true;
  await until(() => s.requests.length === 4);
  s.stop.abort();
  assert.equal(s.power.listenerCount('resume'), 0);
  s.power.emit('resume');
  await sleep(25);
  assert.equal(s.requests.length, 4);
});

test('a desktop hosting other runners does not run laptop checks', async t => {
  const s = setup(t, { enabled: false });
  s.power.emit('resume');
  await sleep(25);
  assert.equal(s.requests.length, 0);
  assert.deepEqual(s.git, []);
});
