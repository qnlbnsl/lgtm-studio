import { DesignFileSchema, MockupService, ScreenKind, type MockupStateSchema } from '@lgtm/api/mockups';
import { ProjectService } from '@lgtm/api/projects';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { expect } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { project, projectRoot, registerHandoverWorkspace, repository, repositoryRoot, untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';

const display = 'https://127.0.0.1:18443';
const refreshName = 'Refresh the design';
const screen = (rev: number): MessageInitShape<typeof MockupStateSchema> => ({
  revision: rev, screens: [{ id: 'reports', name: 'Reports', kind: ScreenKind.DESKTOP, rev, states: ['Empty'] }],
});
const file = (commit: string, path: string): MessageInitShape<typeof DesignFileSchema> => ({
  exists: true, path: 'design/reports.fig', commit,
  flows: [{ screen: 'Reports', state: 'Empty', path }],
});

const designTest = test.extend<{ site: Awaited<ReturnType<typeof designSite>> }>({
  site: async ({ page, website }, use) => {
    const site = await designSite(website);
    try {
      await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), site.server.origin);
      await page.route(display + '/**', (route) => {
        const path = new URL(route.request().url()).pathname;
        return route.fulfill({ contentType: 'text/html', body: path === '/editor'
          ? '<h1>Sample editor</h1><label>Canvas label <input></label>'
          : '<h1>' + path + '</h1>' });
      });
      await use(site);
    } finally {
      await site.server.stop();
      await site.web.stop();
    }
  },
});
designTest.use({ ignoreHTTPSErrors: true });

async function designSite(website: string) {
  const web = await serveWebsite(website);
  const mockups = controlledAgentWatch(MockupService.method.watchMockups);
  const versions = controlledAgentWatch(MockupService.method.watchDesignFile);
  const editorRequests: { projectId: string; repositoryId: string }[] = [];
  let frame = 0;
  try {
    const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
      registerHandoverWorkspace(router, [MockupService.typeName]);
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [project] } } };
        await untilAborted(signal);
      });
      mockups.register(router);
      versions.register(router);
      router.rpc(MockupService.method.openMockFrame, (request) => {
        const id = String(++frame);
        return { frame: { id, url: display + '/preview/' + (request.rev ?? 'latest') + '/' + (request.state || 'default') + '?frame=' + id } };
      });
      router.rpc(MockupService.method.openDesignFlowFrame, (request) => ({
        frame: { id: String(++frame), url: display + '/flow/' + request.commit.slice(0, 7) + '/' + request.path },
      }));
      router.rpc(MockupService.method.openDesignEditor, ({ projectId, repositoryId }) => {
        editorRequests.push({ projectId, repositoryId });
        return { frame: { id: String(++frame), url: display + '/editor' } };
      });
      router.rpc(MockupService.method.releaseMockFrame, () => ({}));
    } });
    return { web, server, mockups, versions, editorRequests };
  } catch (error) {
    await web.stop();
    throw error;
  }
}

designTest('project refresh replaces the selected preview and preserves the open editor', async ({ page, site }) => {
  await page.goto(site.web.origin + '/#' + projectRoot + '/design/screen/reports');
  await expect.poll(() => site.mockups.attempts.length).toBe(1);
  site.mockups.attempts[0]!.send({ change: { case: 'all', value: { states: [screen(2)] } } });

  const preview = page.locator('iframe[title="Reports preview"]');
  await expect(page.getByText('Revision 2', { exact: true })).toBeVisible();
  await page.getByRole('combobox', { name: 'State' }).selectOption('Empty');
  const currentState = /\/preview\/latest\/Empty\?frame=\d+$/;
  await expect(preview).toHaveAttribute('src', currentState);
  const previousAddress = (await preview.getAttribute('src'))!;

  const recorded = screen(3);
  const refresh = page.getByRole('button', { name: refreshName });
  await refresh.click();
  await expect(page.getByRole('status').filter({ hasText: 'Refreshing design' })).toBeVisible();
  await expect(preview).toHaveAttribute('src', previousAddress);
  await expect.poll(() => site.mockups.attempts.length).toBe(2);
  await expect.poll(() => site.mockups.attempts[0]?.aborted).toBe(true);
  expect(site.mockups.calls[1]?.body.projectId).toBe(project.id);

  await page.getByRole('button', { name: 'Edit design', exact: true }).click();
  const dialog = page.getByRole('dialog');
  const editor = dialog.locator('iframe');
  await expect(editor).toHaveAttribute('sandbox', 'allow-scripts allow-popups allow-forms allow-same-origin allow-downloads');
  const canvasLabel = editor.contentFrame().getByRole('textbox', { name: 'Canvas label' });
  await canvasLabel.fill('Unsaved label');
  site.mockups.attempts[1]!.send({ change: { case: 'all', value: { states: [recorded] } } });
  await expect(page.getByText('Revision 3', { exact: true })).toBeVisible();
  await expect(preview).not.toHaveAttribute('src', previousAddress);
  await expect(preview).toHaveAttribute('src', currentState);
  await expect(canvasLabel).toHaveValue('Unsaved label');
  expect(site.editorRequests).toEqual([{ projectId: project.id, repositoryId: '' }]);
  await dialog.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(page.getByText('Revision 3', { exact: true })).toBeVisible();
  await expect(refresh).toBeEnabled();
});

designTest('repository refresh reopens a selected flow at the new recorded commit', async ({ page, site }) => {
  const first = file('a'.repeat(40), 'flows/old.html');
  const second = file('b'.repeat(40), 'flows/new.html');
  await page.goto(site.web.origin + '/#' + repositoryRoot + '/design');
  await expect.poll(() => site.mockups.attempts.length).toBe(1);
  await expect.poll(() => site.versions.attempts.length).toBe(1);
  site.mockups.attempts[0]!.send({ change: { case: 'all', value: { states: [] } } });
  site.versions.attempts[0]!.send({ change: { case: 'all', value: { files: [first] } } });
  await page.getByRole('button', { name: 'Reports / Empty', exact: true }).click();
  const preview = page.locator('iframe[title="Reports / Empty"]');
  await expect(preview).toHaveAttribute('src', display + '/flow/aaaaaaa/flows/old.html');
  await page.getByRole('button', { name: refreshName }).click();
  await expect.poll(() => site.mockups.attempts.length).toBe(2);
  await expect.poll(() => site.versions.attempts.length).toBe(2);
  expect(site.versions.calls[1]?.body.repositoryId).toBe(repository.id);
  site.mockups.attempts[1]!.send({ change: { case: 'all', value: { states: [] } } });
  site.versions.attempts[1]!.send({ change: { case: 'all', value: { files: [second] } } });
  await expect(preview).toHaveAttribute('src', display + '/flow/bbbbbbb/flows/new.html');
  await expect(page.getByRole('button', { name: 'Reports / Empty', exact: true })).toHaveAttribute('aria-pressed', 'true');

  await page.getByRole('link', { name: 'Design file', exact: true }).click();
  await expect.poll(() => site.versions.attempts.length).toBe(3);
  site.versions.attempts[2]!.send({ change: { case: 'all', value: { files: [second] } } });
  await expect(page.getByText('bbbbbbb', { exact: false })).toBeVisible();
  await page.getByRole('button', { name: 'Open in OpenPencil', exact: true }).click();
  await expect(page.getByRole('dialog').locator('iframe')).toHaveAttribute('src', display + '/editor');
  expect(site.editorRequests).toEqual([{ projectId: '', repositoryId: repository.id }]);
});

designTest('Design Data scrolls to the last saved field while the tabs stay visible', async ({ page, site }) => {
  await page.goto(site.web.origin + '/#' + projectRoot + '/design/data');
  await expect.poll(() => site.mockups.attempts.length).toBe(1);
  const fields = Array.from({ length: 159 }, (_, i) => ({ entity: 'Page', name: 'field' + i, sample: 'sample' }));
  site.mockups.attempts[0]!.send({ change: { case: 'all', value: { states: [{ ...screen(2), fields }] } } });
  const body = page.locator('.wf-body');
  const rows = body.locator('tbody tr');
  await expect(rows).toHaveCount(159);
  await rows.nth(1).hover();
  await page.mouse.wheel(0, 1000);
  await expect.poll(() => body.evaluate(el => el.scrollTop)).toBeGreaterThan(0);
  await body.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await expect(rows.last()).toBeInViewport();
  await expect(page.locator('.mk-nav')).toBeInViewport();
});
