import { MockupService } from '@lgtm/api/mockups';
import { ProjectService } from '@lgtm/api/projects';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { project, registerHandoverWorkspace, repositoryRoot, untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

test.use({ ignoreHTTPSErrors: true });

test('the Design file shows an uncommitted change and an outdated drawing beside the recorded commit', async ({ page, website }) => {
  const web = await serveWebsite(website);
  const design = controlledAgentWatch(MockupService.method.watchDesignFile);
  try {
    const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      registerHandoverWorkspace(router, [MockupService.typeName]);
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      router.rpc(MockupService.method.watchMockups, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { states: [] } } };
        await untilAborted(signal);
      });
      design.register(router);
    } });
    try {
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
      await page.goto(web.origin + '/#' + repositoryRoot + '/design/file');
      await expect.poll(() => design.attempts.length).toBe(1);
      const watch = design.attempts[0]!;
      const recorded = { exists: true, path: 'design/reports.fig', commit: 'a'.repeat(40) };
      watch.send({ change: { case: 'all', value: { files: [recorded] } } });
      await page.locator('summary').filter({ hasText: 'Design details' }).click();
      const label = page.getByText('Uncommitted changes', { exact: true });
      await expect(page.getByText(recorded.path, { exact: true })).toBeVisible();
      await expect(label).toHaveCount(0);

      watch.send({ change: { case: 'saved', value: { ...recorded, uncommitted: true } } });
      await expect(label).toBeVisible();
      await expect(page.getByTitle(recorded.commit)).toBeVisible();

      watch.send({ change: { case: 'saved', value: { ...recorded, commit: 'b'.repeat(40) } } });
      await expect(page.getByTitle('b'.repeat(40))).toBeVisible();
      await expect(label).toHaveCount(0);

      // An outdated drawing stays, with a mark beside its commit.
      const outdated = page.getByText('Outdated', { exact: true });
      await expect(outdated).toHaveCount(0);
      watch.send({ change: { case: 'saved', value: { ...recorded, commit: 'b'.repeat(40), outdated: true } } });
      await expect(outdated).toBeVisible();
      await expect(page.getByText(recorded.path, { exact: true })).toBeVisible();
    } finally {
      await server.stop();
    }
  } finally {
    await web.stop();
  }
});
