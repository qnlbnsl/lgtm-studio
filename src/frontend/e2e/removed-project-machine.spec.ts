import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const machine = { id: 'service-host', name: 'Service machine', state: RunnerState.ONLINE, hostsServer: true };
const repository = { id: 'reports', name: 'Reports' };
const project = {
  id: 'weekly', name: 'Weekly reports', repositoryId: repository.id, folderId: 'removed-folder',
  runnerId: 'removed-machine', leadAgentId: 'lead', removedMachineName: 'Retired build machine',
};
const lead = { id: project.leadAgentId, name: 'Project lead', projectId: project.id, runnerId: project.runnerId, role: AgentRole.PROJECT_LEAD, state: AgentState.FAILED };
const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

test.use({ ignoreHTTPSErrors: true });

test('a fresh All projects visit shows the removed machine name in muted text', async ({ page, website }) => {
  const web = await serveWebsite(website);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin, tls: true,
      routes(router) {
        router.rpc(SessionService.method.getServer, () => ({
          product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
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
          yield { change: { case: 'all', value: { projects: [project] } } };
          await untilAborted(signal);
        });
        router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { agents: [lead] } } };
          await untilAborted(signal);
        });
        router.rpc(AgentService.method.watchHarnessChoices, async function* (_, { signal }) {
          yield { change: { case: 'all', value: { choices: [] } } };
          await untilAborted(signal);
        });
      },
    });
    try {
      const allowed = new Set([web.origin, server.origin]);
      await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(`${web.origin}/#/projects`);
      const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: project.name, exact: true }) });
      await expect(row).toBeVisible();
      const cell = row.getByRole('cell', { name: project.removedMachineName, exact: true });
      await expect(cell).toBeVisible();
      await expect(cell).toHaveClass('muted');
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
