import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { ActionService, RunState, type RunActionRequest, type WatchActionRunsResponseSchema } from '@lgtm/api/actions';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { sampleActionFiles, sampleActionRuns, sampleCheckPath, sampleDispatchPath } from '../../../mock-server/src/workflow-sample';
import { serveAgentServer } from './support/agent-server';
import { controlledWatch, serveWebsite, test as base } from './support/repository-server';

const repositoryId = 'action-controls';
const machine = { id: 'machine', name: 'Machine', state: RunnerState.ONLINE, hostsServer: true };
const runs = sampleActionRuns.map((run) => ({ ...run, repositoryId, branch: 'main' }));
const pending = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

const test = base.extend<{ calls: { started: RunActionRequest[]; stopped: string[] } }>({
  calls: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    const calls = { started: [] as RunActionRequest[], stopped: [] as string[] };
    let approved = false;
    const reviewPath = '.github/workflows/review.yml';
    const reviewDigest = 'b'.repeat(64);
    const watch = controlledWatch<MessageInitShape<typeof WatchActionRunsResponseSchema>>();
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [ActionService.typeName, ProjectService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await pending(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [{ id: repositoryId, name: 'Example repository', mainBranch: 'main', folders: [{ id: 'main-folder', runnerId: machine.id, resolvedPath: '/fixture/main' }] }] } } };
        await pending(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await pending(signal);
      });
      router.service(ActionService, {
        listActions: (request) => ({
          actions: [
            ...sampleActionFiles.map((file) => ({ ...file, approved: true, workflowSha256: 'a'.repeat(64) })),
            { path: reviewPath, name: 'Review candidate', workflowSha256: reviewDigest, approved },
          ],
          reviewContent: request.reviewPath === reviewPath ? new TextEncoder().encode('name: Review candidate\n# Last line of the full workflow') : new Uint8Array(),
        }),
        setActionApproval: (request, context) => {
          expect(context.requestHeader.get('Lgtm-Request-Key')).toBeTruthy();
          expect(request.repositoryId).toBe(repositoryId);
          expect(request.path).toBe(reviewPath);
          expect(request.workflowSha256).toBe(reviewDigest);
          approved = request.approved;
          return {};
        },
        watchActionRuns: async function* (_, { signal }) {
          const changes = watch.read(signal);
          yield { change: { case: 'all', value: { runs } } };
          yield* changes;
        },
        cancelActionRun: (request, context) => {
          expect(context.requestHeader.get('Lgtm-Request-Key')).toBeTruthy();
          calls.stopped.push(request.runId);
          const run = runs.find(({ id }) => id === request.runId)!;
          watch.attempts[0]!.send({ change: { case: 'saved', value: { ...run, state: RunState.CANCELLED } } });
          return {};
        },
        runAction: (request, context) => {
          expect(context.requestHeader.get('Lgtm-Request-Key')).toBeTruthy();
          calls.started.push(request);
          return { run: { id: 'new-run', repositoryId, path: request.path, state: RunState.QUEUED } };
        },
      });
    } });
    try {
      const allowed = new Set([web.origin, peer.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(`${web.origin}/#/r/${repositoryId}/actions`);
      await use(calls);
    } finally {
      await peer.stop();
      await web.stop();
    }
  },
});

test.use({ ignoreHTTPSErrors: true });

test('The owner stops running and queued runs', async ({ page, calls }) => {
  const list = page.getByRole('list', { name: 'Runs' });
  const detail = page.getByRole('region', { name: 'Run', exact: true });
  const stop = detail.getByRole('button', { name: 'Stop run' });
  await list.getByRole('button', { name: /Passed check/ }).click();
  await expect(stop).toHaveCount(0);
  for (const run of runs.slice(0, 2)) {
    await list.getByRole('button', { name: new RegExp(run.name) }).click();
    await stop.click();
    await expect(detail.getByText('Cancelled', { exact: true })).toBeVisible();
    await expect(stop).toHaveCount(0);
  }
  expect(calls.stopped).toEqual(['running-check', 'queued-check']);
});

test('The run menu shows only workflows that can run here', async ({ page, calls }) => {
  await page.getByRole('button', { name: 'Run an action' }).click();
  await expect(page.getByRole('menuitem', { name: /Cloud deployment/ })).toHaveCount(0);
  await page.getByRole('menuitem', { name: /^Check/ }).click();
  await expect(page).toHaveURL(/\/actions\?run=new-run$/);
  expect(calls.started.map(({ path }) => path)).toEqual([sampleCheckPath]);
  // A workflow with parts the machine cannot run says which, and cannot start.
  await page.getByRole('complementary', { name: 'Workflows' }).getByRole('button', { name: /^Cloud deployment/ }).click();
  const pane = page.getByRole('region', { name: 'Cloud deployment', exact: true });
  await expect(pane.getByText('Not run here: jobs.deploy.environment')).toBeVisible();
  await expect(pane.getByRole('button', { name: 'Run', exact: true })).toBeDisabled();
});

test('The owner fills dispatch inputs before a workflow starts', async ({ page, calls }) => {
  const menu = page.getByRole('button', { name: 'Run an action' });
  const open = async () => {
    await menu.click();
    await page.getByRole('menuitem', { name: /^Publish/ }).click();
  };
  await open();
  const form = page.getByRole('dialog', { name: 'Run Publish' });
  await expect(form).toBeVisible();
  await form.getByRole('button', { name: 'Cancel', exact: true }).click();
  await expect(form).toHaveCount(0);
  expect(calls.started).toHaveLength(0);
  await open();
  await expect(form.getByLabel('channel')).toHaveValue('preview');
  await expect(form.getByLabel('channel').getByRole('option')).toHaveText(['', 'preview', 'stable']);
  await expect(form.getByLabel('dry_run')).toHaveValue('true');
  await expect(form.getByLabel('replicas')).toHaveValue('0');
  await expect(form.getByLabel('version')).toHaveAttribute('required', '');
  await expect(form.getByLabel('target')).toHaveAttribute('type', 'text');
  await form.getByRole('button', { name: 'Run action' }).click();
  await expect(form.getByLabel('version')).toBeFocused();
  expect(calls.started).toHaveLength(0);

  await form.getByLabel('version').fill('v2');
  await form.getByLabel('channel').selectOption('stable');
  await form.getByLabel('dry_run').selectOption('false');
  await form.getByLabel('replicas').fill('2.5');
  await form.getByRole('button', { name: 'Run action' }).click();
  await expect(page).toHaveURL(/\/actions\?run=new-run$/);
  expect(calls.started).toHaveLength(1);
  expect(calls.started[0]?.repositoryId).toBe(repositoryId);
  expect(calls.started[0]?.path).toBe(sampleDispatchPath);
  expect(Object.fromEntries(Object.entries(calls.started[0]!.inputs).map(([key, value]) => [key, value.kind]))).toEqual({
    version: { case: 'stringValue', value: 'v2' },
    channel: { case: 'stringValue', value: 'stable' },
    dry_run: { case: 'boolValue', value: false },
    replicas: { case: 'numberValue', value: 2.5 },
  });
});

test('The owner reads a waiting workflow, approves it, runs it and can withdraw approval', async ({ page, calls }) => {
  const menu = page.getByRole('button', { name: 'Run an action' });
  const candidate = page.getByRole('menuitem', { name: /^Review candidate/ });
  const workflows = page.getByRole('complementary', { name: 'Workflows' });
  const waiting = workflows.getByRole('list', { name: 'Waiting for approval' });
  await menu.click();
  await expect(candidate).toHaveCount(0);
  await page.keyboard.press('Escape');
  await expect(waiting.getByRole('button')).toHaveText([/^Review candidate/]);
  await waiting.getByRole('button', { name: /^Review candidate/ }).click();
  const pane = page.getByRole('region', { name: 'Review candidate', exact: true });
  await expect(pane.getByRole('tab', { name: 'File', exact: true })).toHaveAttribute('aria-selected', 'true');
  await expect(pane.getByRole('textbox')).toContainText('Last line of the full workflow');
  await expect(pane).toContainText('use the repository’s push token');
  const run = pane.getByRole('button', { name: 'Run', exact: true });
  await expect(run).toBeDisabled();
  await pane.getByRole('button', { name: 'Approve', exact: true }).click();
  await expect(workflows.getByRole('list', { name: 'Approved' }).getByRole('button', { name: /^Review candidate/ })).toBeVisible();
  await expect(waiting).toHaveCount(0);
  await run.click();
  await expect.poll(() => calls.started[0]?.workflowSha256).toBe('b'.repeat(64));
  await expect(page).toHaveURL(/\/actions\?action=review&run=new-run$/);
  await pane.getByRole('button', { name: 'Withdraw approval' }).click();
  await page.getByRole('dialog', { name: 'Withdraw approval' }).getByRole('button', { name: 'Withdraw approval' }).click();
  await expect(waiting.getByRole('button', { name: /^Review candidate/ })).toBeVisible();
  await expect(run).toBeDisabled();
});

test('Approve all approves every waiting workflow at once', async ({ page, calls }) => {
  expect(calls.started).toHaveLength(0);
  const workflows = page.getByRole('complementary', { name: 'Workflows' });
  await expect(workflows).toContainText('3 of 4 approved');
  await workflows.getByRole('button', { name: 'Approve all' }).click();
  await expect(workflows).toContainText('4 of 4 approved');
  await expect(workflows.getByRole('button', { name: 'Approve all' })).toHaveCount(0);
  await expect(workflows.getByRole('list', { name: 'Waiting for approval' })).toHaveCount(0);
});
