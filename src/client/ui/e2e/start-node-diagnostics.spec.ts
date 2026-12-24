import { WEB_CONTRACT } from '@lgtm/api/revision';
import { ActionService, RunState } from '@lgtm/api/actions';
import { AgentService, HarnessDescriptionFailure } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'machine', name: 'Fixture machine', state: RunnerState.ONLINE, harnessesScanned: true,
  harnesses: [{ harness: 'claude', version: 'fixture' }] };
const repository = { id: 'repository', name: 'Fixture repository', mainBranch: 'main',
  folders: [{ id: 'folder', runnerId: machine.id, resolvedPath: '/fixture/main' }] };
const adapterCause = 'An adapter file is group-writable or world-writable.';
const nodeCause = "Node.js (node) is not on the action's search path.";

const untilAborted = (signal: AbortSignal) => new Promise<void>((resolve) => {
  if (signal.aborted) resolve();
  else signal.addEventListener('abort', () => resolve(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });

test('Harnesses and Actions show the machine’s failure diagnostics', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
        services: [AgentService.typeName, ActionService.typeName, ProjectService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { choices: [{
          id: 'choice', runnerId: machine.id, harness: 'claude',
          result: { case: 'failure', value: HarnessDescriptionFailure.ADAPTER_MISSING }, adapterRefusal: adapterCause,
        }] } } };
        await untilAborted(signal);
      });
      router.rpc(ActionService.method.listActions, () => ({ actions: [] }));
      router.rpc(ActionService.method.watchActionRuns, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runs: [{
          id: 'missing-node', repositoryId: repository.id, branch: 'main', name: 'Local action',
          state: RunState.FAILED, path: '.github/workflows/check.yml', reason: nodeCause,
        }] } } };
        await untilAborted(signal);
      });
    } });
    try {
      const allowed = new Set([web.origin, peer.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
      await page.goto(`${web.origin}/#/harnesses`);
      await expect(page.getByRole('group', { name: machine.name }).getByText(`Adapter missing · ${adapterCause}`, { exact: true })).toBeVisible();

      await page.goto(`${web.origin}/#/r/${repository.id}/actions?run=missing-node`);
      await expect(page.getByRole('region', { name: 'Run', exact: true }).getByText(nodeCause, { exact: true })).toBeVisible();
    } finally {
      await peer.stop();
    }
  } finally {
    await web.stop();
  }
});
