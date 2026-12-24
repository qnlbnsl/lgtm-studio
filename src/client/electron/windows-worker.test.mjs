import assert from 'node:assert/strict';
import { mkdir, mkdtemp, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import test from 'node:test';
import { prepareWorker, WorkerCancelled } from './windows-worker.mjs';

const upgradeId = 'b'.repeat(64);
const request = ['upgrade', '--request', upgradeId];
const key = 'a'.repeat(64);
const busy = 'worker-busy ' + key;
const retry = ['upgrade', '--end-agents', key];
const origin = 'https://server.invalid';
const machineId = '00000000-0000-7000-8000-000000000007';

async function fixture(t, choices, results = [busy]) {
  const root = await mkdtemp(join(tmpdir(), 'studio-worker-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  await mkdir(join(root, 'worker'));
  for (const file of ['rootfs.tar', 'rootfs.tar.sha256']) await writeFile(join(root, 'worker', file), '');
  const prompts = [], calls = [];
  const abort = new AbortController();
  let ready = false;
  const start = () => prepareWorker({
    settings: { resources: root, runnerDir: root, serverURL: new URL(origin) },
    signal: abort.signal, progress() {},
    async prompt(options) {
      prompts.push(options);
      const choice = choices.shift();
      if (choice === 'abort') abort.abort();
      return { response: choice === 'abort' ? 2 : choice };
    },
    async run(args, failure) {
      calls.push(args);
      if (args[0] === 'status') return JSON.stringify(ready ?
        { state: 'ready', enrolled: true, address: origin, machineId } :
        { state: 'upgrade_required', enrolled: false, upgradeId });
      if (args[0] === 'upgrade') {
        const value = results.shift();
        if (value === undefined) throw new Error(failure);
        ready = value === '';
        return value;
      }
      if (args[0] !== 'check') throw new Error('unexpected call');
    },
  });
  return { start, prompts, calls };
}

test('a busy Windows worker requires a separate decision before ending agents', async t => {
  for (const choice of [0, 1, 'abort']) {
    const f = await fixture(t, [2, choice]);
    if (choice === 1) assert.equal(await f.start(), null);
    else await assert.rejects(f.start(), choice === 0 ? WorkerCancelled : { name: 'AbortError' });
    assert.deepEqual(f.calls, [['status'], request]);
    const dialog = f.prompts[1];
    assert.deepEqual(dialog.buttons, ['Cancel', 'Open server only', 'End agents and retry']);
    assert.equal(dialog.defaultId, 0);
    assert.equal(dialog.cancelId, 0);
    assert.match(dialog.detail, /interrupt.*unsaved/);
    assert.doesNotMatch(dialog.detail, /registration|packaged image/);
    assert.ok(!JSON.stringify(f.prompts).includes(key));
  }
});

test('a consented retry rechecks enrollment and isolation before returning the worker', async t => {
  const f = await fixture(t, [2, 2], [busy, '']);
  const worker = await f.start();
  assert.equal((await worker.identity()).machineId, machineId);
  assert.deepEqual(f.calls, [['status'], request, retry, ['status'], ['check', origin]]);
});

test('a failed retry never repeats permission or skips the next update decision', async t => {
  for (const result of [busy, undefined]) {
    const f = await fixture(t, [2, 2, 2, 2, 1], [busy, result, busy]);
    assert.equal(await f.start(), null);
    assert.deepEqual(f.calls, [['status'], request, retry, ['status'], request]);
    assert.match(f.prompts[2].detail, result ? /still in use/ : /may have stopped/);
    assert.equal(f.prompts[2].buttons[2], 'Try again');
    assert.equal(f.prompts[3].buttons[2], 'Update Linux worker');
    assert.equal(f.prompts[4].buttons[2], 'End agents and retry');
  }
});

test('a failed update or malformed busy result cannot offer to end agents', async t => {
  for (const result of [undefined, 'worker-busy', busy + ' private_fixture', 'private_fixture']) {
    const f = await fixture(t, [2, 1], [result]);
    assert.equal(await f.start(), null);
    assert.deepEqual(f.calls, [['status'], request]);
    assert.equal(f.prompts[1].buttons[2], 'Try again');
    assert.doesNotMatch(JSON.stringify(f.prompts), /private_fixture|End agents/);
  }
});
