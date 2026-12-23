import { WEB_CONTRACT } from '@lgtm/api/revision';
import { RunnerService } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

test('Repository Settings offers Remove after the last folder is gone', async ({ page, website }) => {
  const repository = { id: 'folderless', name: 'Local sample', mainBranch: 'main', tracked: false, folders: [] };
  const clients = controlledAgentWatch(RunnerService.method.watchRunners);
  const repositories = controlledAgentWatch(ProjectService.method.watchRepositories);
  const web = await serveWebsite(website);
  const peer = await serveAgentServer({
    pageOrigin: web.origin,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName],
      }));
      clients.register(router);
      repositories.register(router);
      router.rpc(ProjectService.method.untrackRepository, (request) => {
        expect(request.repositoryId).toBe(repository.id);
        repositories.attempts[0]!.send({ change: { case: 'removedId', value: repository.id }, position: { value: 2n } });
        return {};
      });
    },
  });
  try {
    const allowed = new Set([web.origin, peer.origin]);
    await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
    await page.goto(web.origin + '/#/r/' + repository.id);
    await expect.poll(() => [clients.attempts.length, repositories.attempts.length]).toEqual([1, 1]);
    clients.attempts[0]!.send({ change: { case: 'all', value: { runners: [] } }, position: { value: 1n } });
    repositories.attempts[0]!.send({ change: { case: 'all', value: { repositories: [repository] } }, position: { value: 1n } });

    const views = page.getByRole('navigation', { name: 'Repository views', exact: true });
    await views.getByRole('link', { name: 'Settings', exact: true }).click();
    await page.getByRole('button', { name: 'Remove repository', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: 'Remove Local sample?', exact: true });
    await dialog.getByRole('button', { name: 'Remove repository', exact: true }).click();
    await expect(page).toHaveURL(/#\/home$/);
    await expect(page.getByText('Removed Local sample.', { exact: true })).toBeVisible();
  } finally {
    await Promise.all([peer.stop(), web.stop()]);
  }
});
