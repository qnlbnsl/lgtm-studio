import { createHook } from 'node:async_hooks';
import { spawnSync } from 'node:child_process';
import { mock } from 'node:test';
import { createClient, createRouterTransport } from '@connectrpc/connect';
import { RunnerService } from '@lgtm/api/runners';
import { createEngine } from '@lgtm/mock-server/engine';
import { expect, test } from '@playwright/test';

const lifetime = 10 * 60_000;
const buildbox = 'buildbox';

function sampleRunner() {
  const engine = createEngine({ inPage: true, signedIn: true, pace: 0 });
  return createClient(RunnerService, createRouterTransport(engine.routes));
}

test('constructing the sample engine lets Node exit naturally', () => {
  const engine = new URL('../../../mock-server/src/engine.ts', import.meta.url);
  const child = spawnSync(process.execPath, ['--input-type=module', '--eval', `
    import { createEngine } from ${JSON.stringify(engine.href)};
    createEngine();
  `], { timeout: 5000, killSignal: 'SIGKILL', stdio: 'ignore' });

  expect(child.signal, 'A process that only constructed the sample exited before the deadline.').toBeNull();
  expect(child.status, 'The constructor-only process exited successfully.').toBe(0);
});

for (const procedure of ['scanRunnerHarnesses', 'removeRunner'] as const) {
  test(`the sample cancels the seeded expiry timer on ${procedure}`, async () => {
    const timers = new Map<number, NodeJS.Timeout>();
    let constructing = true;
    const hook = createHook({
      init(id, type, _trigger, resource) {
        if (constructing && type === 'Timeout') timers.set(id, resource as NodeJS.Timeout);
      },
      destroy(id) { timers.delete(id); },
    });
    hook.enable();
    try {
      const client = sampleRunner();
      constructing = false;
      expect(timers.size, 'Construction scheduled the seeded expiry.').toBe(1);

      await client[procedure]({ id: buildbox });
      await expect.poll(() => timers.size, { message: 'The seeded expiry timer was destroyed after clearing the entry.' }).toBe(0);
    } finally {
      hook.disable();
      for (const timer of timers.values()) clearTimeout(timer);
    }
  });
}

test('the sample publishes the seeded expiry to an open watch', async () => {
  mock.timers.enable({ apis: ['Date', 'setTimeout'], now: new Date('2026-11-28T12:00:00Z') });
  const controller = new AbortController();
  const deadline = AbortSignal.timeout(5000);
  const signal = AbortSignal.any([controller.signal, deadline]);
  try {
    const watch = sampleRunner().watchRunners({}, { signal })[Symbol.asyncIterator]();
    const initial = (await watch.next()).value?.change;
    expect(initial?.case).toBe('all');
    expect(initial?.case === 'all' && initial.value.runners.find(({ id }) => id === buildbox)?.failedRequests.length).toBe(1);

    mock.timers.tick(lifetime);
    const update = await watch.next().then(({ value }) => value?.change, (error: unknown) => {
      if (!deadline.aborted) throw error;
      return undefined;
    });
    expect(update?.case, 'The open watch received the expiry update.').toBe('saved');
    expect(update?.case === 'saved' && update.value.id === buildbox && update.value.failedRequests.length === 0).toBe(true);
  } finally {
    controller.abort();
    mock.timers.reset();
  }
});
