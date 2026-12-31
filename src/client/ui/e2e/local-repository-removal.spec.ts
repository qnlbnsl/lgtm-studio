import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { Code, ConnectError } from '@connectrpc/connect';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

test('Remove detaches the folders of a local repository and stops its agents', async ({ page, website }) => {
  const machine = { id: 'workstation', name: 'Workstation', state: RunnerState.ONLINE };
  const repository = {
    id: 'local-sample', name: 'Local sample', mainBranch: 'main', tracked: false,
    folders: [
      { id: 'first-folder', runnerId: machine.id, resolvedPath: '/fixture/first' },
      { id: 'second-folder', runnerId: machine.id, resolvedPath: '/fixture/second' },
    ],
  };
  const project = {
    id: 'sample-work', name: 'Sample work', repositoryId: repository.id, runnerId: machine.id,
    folderId: repository.folders[0]!.id, leadAgentId: 'sample-lead', kind: ProjectKind.WORK,
  };
  const lead = {
    id: project.leadAgentId, name: 'Project lead', runnerId: machine.id, projectId: project.id,
    role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE,
  };
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const projects = controlledAgentWatch(ProjectService.method.watchProjects);
  const agents = controlledAgentWatch(AgentService.method.watchAgents);
  const choices = controlledAgentWatch(AgentService.method.watchHarnessChoices);
  let running = true;
  const web = await serveWebsite(website);
  try {
    const server = await serveAgentServer({
      pageOrigin: web.origin,
      routes(router) {
        router.rpc(SessionService.method.getServer, () => ({
          product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName],
        }));
        clients.register(router);
        repositories.register(router);
        projects.register(router);
        agents.register(router);
        choices.register(router);
        router.rpc(ProjectService.method.untrackRepository, (request) => {
          expect(request.repositoryId).toBe(repository.id);
          if (running) throw new ConnectError('A preview of the repository has not stopped.', Code.FailedPrecondition);
          repositories.attempts.at(-1)!.send({ change: { case: 'removedId', value: repository.id }, position: { value: 2n } });
          projects.attempts.at(-1)!.send({ change: { case: 'saved', value: {
            ...project, archived: true, folderId: '', removedRepositoryName: repository.name,
          } }, position: { value: 2n } });
          return {};
        });
      },
    });
    try {
      const origins = new Set([web.origin, server.origin]);
      await page.route('**/*', (route) => origins.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(`${web.origin}/#/r/${repository.id}/settings`);
      await expect.poll(() => clients.attempts.length).toBeGreaterThan(0);
      clients.attempts.at(-1)!.send({ change: { case: 'all', value: { runners: [machine] } }, position: { value: 1n } });
      await expect.poll(() => repositories.attempts.length).toBeGreaterThan(0);
      repositories.attempts.at(-1)!.send({ change: { case: 'all', value: { repositories: [repository] } }, position: { value: 1n } });
      await expect.poll(() => projects.attempts.length).toBeGreaterThan(0);
      projects.attempts.at(-1)!.send({ change: { case: 'all', value: { projects: [project] } }, position: { value: 1n } });
      await expect.poll(() => agents.attempts.length).toBeGreaterThan(0);
      agents.attempts.at(-1)!.send({ change: { case: 'all', value: { agents: [lead] } }, position: { value: 1n } });
      await expect.poll(() => choices.attempts.length).toBeGreaterThan(0);
      choices.attempts.at(-1)!.send({ change: { case: 'all', value: { choices: [] } }, position: { value: 1n } });

      await page.getByRole('button', { name: 'Remove repository', exact: true }).click();
      const dialog = page.getByRole('dialog', { name: 'Remove Local sample?', exact: true });
      await expect(dialog.locator('.dialog-body')).toHaveText(
        'All folders for this repository are detached. Its agents stop and its projects are archived. The files stay on their machines.',
      );
      const remove = dialog.getByRole('button', { name: 'Remove repository', exact: true });
      await remove.click();
      await expect(dialog.getByRole('alert')).toHaveText('A preview of the repository has not stopped.');
      running = false;
      await remove.click();
      await expect(page).toHaveURL(/#\/home$/);
      await expect(page.getByText('Removed Local sample.', { exact: true })).toBeVisible();
      await expect(dialog).toBeHidden();
      await page.goto(`${web.origin}/#/projects`);
      await page.getByRole('button', { name: /^Archived/ }).click();
      const row = page.getByRole('row').filter({ has: page.getByRole('link', { name: project.name, exact: true }) });
      await expect(row.getByRole('cell', { name: repository.name, exact: true })).toBeVisible();
      await expect(row.getByRole('cell', { name: 'Archived', exact: true })).toBeVisible();
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
