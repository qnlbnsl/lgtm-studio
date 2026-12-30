import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionService, RunState, type WatchActionRunsResponseSchema } from '@lgtm/api/actions';
import { RunnerService } from '@lgtm/api/runners';
import { MockupService } from '@lgtm/api/mockups';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { expect } from '@playwright/test';
import { sampleActionFiles, sampleCheckPath, sampleDispatchPath } from './support/studio/workflow-sample';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { project, registerHandoverWorkspace, repositoryRoot, untilAborted } from './support/final-gaps-pages';
import { controlledWatch, serveWebsite, test as base } from './support/repository-server';
import { startSetup } from './support/welcome';

const repositoryId = project.repositoryId;
const actionsPath = repositoryRoot + '/actions';
const actionFiles = sampleActionFiles.map((file) => ({
  ...file, workflowSha256: 'a'.repeat(64), approved: file.path === sampleDispatchPath,
}));
const first = { id: 'first', repositoryId, path: sampleCheckPath, name: 'Check', state: RunState.FAILED };
const retry = { ...first, id: 'retry', attempt: 2, retryOfRunId: first.id, state: RunState.QUEUED };
const running = { ...first, id: 'running', name: 'Running check', state: RunState.RUNNING, jobs: [
  { id: 'build', name: 'Build', state: RunState.PASSED, steps: [{ name: 'Build', state: RunState.PASSED }] },
  { id: 'tests', name: 'Tests', state: RunState.RUNNING, steps: [{ name: 'Run tests', state: RunState.RUNNING }] },
  { id: 'publish', name: 'Publish', state: RunState.QUEUED, steps: [{ name: 'Publish', state: RunState.QUEUED }] },
] };
const logParts = ['\x1b[3', '1mError: one test failed\x1b[0m\r\n\x1b]8;;https://example.invalid\x1b',
  '\\Details\x1b]8;;\x07\n'];
const chunks = logParts.map((text) => new TextEncoder().encode(text));
const logSize = chunks.reduce((size, chunk) => size + chunk.length, 0);
const watchDesign = () => controlledAgentWatch(MockupService.method.watchDesignFile);

const test = base.extend<{ firstRun: boolean; rig: {
  open: (path: string) => Promise<unknown>;
  logOffsets: bigint[];
  design: ReturnType<typeof watchDesign>;
} }>({
  firstRun: [false, { option: true }],
  rig: async ({ page, website, firstRun }, use) => {
    const web = await serveWebsite(website);
    const design = watchDesign();
    const runs = controlledWatch<MessageInitShape<typeof WatchActionRunsResponseSchema>>();
    const logOffsets: bigint[] = [];
    try {
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
        if (firstRun) {
          router.rpc(SessionService.method.getServer, () => ({
            product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
            services: [ProjectService.typeName, SettingsService.typeName],
          }));
          router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { runners: [] } } };
            await untilAborted(signal);
          });
          router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
            yield { change: { case: 'all', value: { repositories: [] } } };
            await untilAborted(signal);
          });
          router.rpc(SettingsService.method.watchModelDefaults, async function* ({ scope }, { signal }) {
            yield { change: { case: 'all', value: { views: [{ scope, signedInHarnesses: [] }] } } };
            await untilAborted(signal);
          });
        } else {
          registerHandoverWorkspace(router, [ActionService.typeName, MockupService.typeName, SettingsService.typeName]);
        }
        router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { projects: firstRun ? [] : [project] } } };
          await untilAborted(signal);
        });
        router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { views: [{ settings: { revision: 1n, firstRunDone: !firstRun } }] } } };
          await untilAborted(signal);
        });
        design.register(router);
        router.rpc(ActionService.method.watchActionRuns, async function* (_, { signal }) {
          const changes = runs.read(signal);
          yield { change: { case: 'all', value: { runs: [running, retry, first] } } };
          yield* changes;
        });
        router.rpc(ActionService.method.listActions, () => ({ actions: actionFiles }));
        router.rpc(ActionService.method.cancelActionRun, ({ runId }) => {
          expect(runId).toBe(running.id);
          const jobs = running.jobs.map((j) => {
            const state = j.state === RunState.RUNNING ? RunState.CANCELLED : j.state === RunState.QUEUED ? RunState.SKIPPED : j.state;
            return { ...j, state, steps: j.steps.map((s) => ({ ...s, state })) };
          });
          runs.attempts.at(-1)!.send({ change: { case: 'saved', value: { ...running, state: RunState.CANCELLED, jobs } } });
          return {};
        });
        router.rpc(ActionService.method.readActionLog, ({ offset }) => {
          logOffsets.push(offset);
          let start = 0;
          for (const data of chunks) {
            if (BigInt(start) === offset) return { data, size: BigInt(logSize) };
            start += data.length;
          }
          return { size: BigInt(logSize) };
        });
      } });
      try {
        await page.route('**/*', (route) => [web.origin, peer.origin].includes(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ design, logOffsets, open: (path) => page.goto(web.origin + '/#' + path) });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

test.use({ ignoreHTTPSErrors: true });

test('Action logs show plain text when escape sequences cross responses', async ({ page, rig }) => {
  await rig.open(actionsPath + '?run=running');
  const log = page.getByLabel('Log', { exact: true });
  await expect(log).toContainText('Details');
  const text = await log.textContent();
  expect(text).toContain('Error: one test failed');
  expect(text).not.toMatch(/\x1b|example\.invalid|\[31m/);
  expect(rig.logOffsets.slice(0, 3)).toEqual([0n, BigInt(chunks[0]!.length), BigInt(chunks[0]!.length + chunks[1]!.length)]);
});

test('Stopping a run labels its header and the job it interrupted', async ({ page, rig }) => {
  await rig.open(actionsPath + '?run=running');
  const detail = page.getByRole('region', { name: 'Run', exact: true });
  await detail.getByRole('button', { name: 'Stop run' }).click();
  await expect(detail.locator('header').getByText('Cancelled', { exact: true })).toBeVisible();
  const jobs = detail.getByRole('navigation', { name: 'Jobs' });
  await expect(jobs.getByRole('button', { name: /Tests.*Cancelled/ })).toHaveAttribute('aria-current', 'true');
  await expect(jobs.getByRole('button', { name: 'Build', exact: true })).toBeVisible();
  await expect(jobs.getByRole('button', { name: 'Publish', exact: true })).toBeVisible();
});

test('A retry is marked in the run list and links to its first run', async ({ page, rig }) => {
  await rig.open(actionsPath + '?run=retry');
  const rows = page.getByRole('list', { name: 'Runs' });
  await expect(rows.getByRole('button', { name: /Check.*Retry/ })).toHaveCount(1);
  const detail = page.getByRole('region', { name: 'Run', exact: true });
  await detail.getByRole('link', { name: 'Retry of Check' }).click();
  await expect(page).toHaveURL(/\?run=first$/);
  await expect(detail.locator('header').getByText('Errored', { exact: true })).toBeVisible();
  await expect(detail.getByRole('link', { name: /Retry of/ })).toHaveCount(0);
});

test('The dispatch dialog associates descriptions with their workflow fields', async ({ page, rig }) => {
  await rig.open(actionsPath);
  await page.getByRole('button', { name: 'Run an action' }).click();
  const menu = page.getByRole('menu');
  await expect(menu.getByRole('menuitem')).toHaveCount(1);
  await menu.getByRole('menuitem', { name: /^Publish/ }).click();
  const form = page.getByRole('dialog', { name: 'Run Publish' });
  await expect(form.getByLabel('version')).toHaveAccessibleDescription('The version to publish.');
  await expect(form.getByLabel('channel')).toHaveAccessibleDescription('The release channel.');
  await expect(form.getByLabel('target')).not.toHaveAttribute('aria-describedby');
});

test.describe('First-run setup', () => {
  test.use({ firstRun: true });
  test('Harnesses explains why Continue stays on the step', async ({ page, rig }) => {
    await rig.open('/setup');
    await startSetup(page);
    const statement = page.getByText('No harness is signed in.', { exact: true });
    await expect(statement).toHaveCount(0);
    await page.getByRole('button', { name: 'Continue', exact: true }).click();
    await expect(statement).toHaveAttribute('role', 'alert');
    await expect(page.getByRole('heading', { name: 'Choose your agents', exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Skip for now', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Models for your work', exact: true })).toBeVisible();
    await expect(statement).toHaveCount(0);
    await expect(page.getByText('Sign in to an agent to choose models.', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Continue without changing models', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Add repositories', exact: true })).toBeVisible();
    await expect(statement).toHaveCount(0);
  });
});

test('An uncommitted design save labels the file modification time beside the recorded commit', async ({ page, rig }) => {
  await rig.open(repositoryRoot + '/design/file');
  await expect.poll(() => rig.design.attempts.length).toBe(1);
  const watch = rig.design.attempts[0]!;
  const recorded = { exists: true, path: 'design/example.fig', commit: 'a'.repeat(40) };
  watch.send({ change: { case: 'all', value: { files: [recorded] } } });
  await page.locator('summary').filter({ hasText: 'Design details' }).click();
  await expect(page.getByTitle(recorded.commit)).toBeVisible();

  const modified = Date.now();
  watch.send({ change: { case: 'saved', value: { ...recorded, uncommitted: true, modifiedAt: timestampFromMs(modified) } } });
  await expect(page.getByText('Uncommitted changes', { exact: true })).toBeVisible();
  await expect(page.getByText('File changed just now', { exact: true })).toHaveAttribute('datetime', new Date(modified).toISOString());
  await expect(page.getByTitle(recorded.commit)).toHaveText('aaaaaaa');
});
