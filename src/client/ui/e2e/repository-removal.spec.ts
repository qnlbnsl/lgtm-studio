import { ProjectService } from '@lgtm/api/projects';
import { createEngine } from '@lgtm/mock-server/engine';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from './support/agent-server';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const untrack = '/' + ProjectService.typeName + '/' + ProjectService.method.untrackRepository.name;

const removalTest = test.extend<{ websiteOrigin: string }>({
  websiteOrigin: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const mock = createEngine({ repositoryMode: true });
      const server = await serveAgentServer({ pageOrigin: web.origin, routes: mock.routes });
      try {
        const origins = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => origins.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use(web.origin);
      } finally {
        await server.stop();
      }
    } finally {
      await web.stop();
    }
  },
});

async function openSettings(page: Page, websiteOrigin: string, id: string) {
  await page.goto(`${websiteOrigin}/#/r/${id}`);
  await page.getByLabel('Password', exact).fill('browser fixture input');
  await page.getByRole('button', { name: 'Sign in', ...exact }).click();
  const views = page.getByRole('navigation', { name: 'Repository views', ...exact });
  await views.getByRole('link', { name: 'Settings', ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`#/r/${id}/settings$`));
}

const removeButton = (page: Page) => page.getByRole('button', { name: 'Remove repository', ...exact });
const confirmation = (page: Page, name: string) => page.getByRole('dialog', { name: `Remove ${name}?`, ...exact });

removalTest('repository removal can be cancelled and a confirmed removal returns to Home', async ({ page, websiteOrigin }) => {
  const requests: unknown[] = [];
  page.on('request', (request) => {
    if (request.method() === 'POST' && new URL(request.url()).pathname === untrack) requests.push(request.postDataJSON());
  });
  await openSettings(page, websiteOrigin, 'removal-none');
  const dialog = confirmation(page, 'Removable sample');
  await removeButton(page).click();
  await expect(dialog.locator('.dialog-body')).toHaveText(
    'The repository leaves LGTM Studio. If it has its own project, its agents stop and the project is archived. Its folders stay on their machines.',
  );
  await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(dialog).toBeHidden();
  expect(requests).toEqual([]);

  await removeButton(page).click();
  await dialog.getByRole('button', { name: 'Remove repository', ...exact }).click();
  await expect(page).toHaveURL(/#\/home$/);
  await expect(dialog).toBeHidden();
  await expect(page.getByText('Removed Removable sample.', exact), 'The toast names the action that the owner pressed.').toBeVisible();
  expect(requests).toEqual([{ repositoryId: 'removal-none' }]);

  await page.goto(`${websiteOrigin}/#/r/removal-none`);
  await expect(page.getByText('This repository is not known', exact)).toBeVisible();
});

for (const [kind, name, sentence] of [
  ['preview', 'Preview sample', 'A preview of the repository has not stopped.'],
  ['terminal', 'Terminal sample', 'A terminal of the repository has not ended.'],
  ['action', 'Action sample', 'An action run of the repository has not ended.'],
  ['test', 'Test sample', 'A test run of the repository has not ended.'],
]) {
  removalTest(`repository removal shows the server refusal for ${kind}`, async ({ page, websiteOrigin }) => {
    await openSettings(page, websiteOrigin, 'removal-' + kind);
    await removeButton(page).click();
    const dialog = confirmation(page, name);
    const remove = dialog.getByRole('button', { name: 'Remove repository', ...exact });
    await remove.click();
    const alert = dialog.getByRole('alert');
    await expect(alert).toBeVisible();
    await expect(alert).toHaveText(sentence);
    await expect(page).toHaveURL(new RegExp(`#/r/removal-${kind}/settings$`));
    await expect(remove).toBeEnabled();
    await dialog.getByRole('button', { name: 'Cancel', ...exact }).click();
    await expect(dialog).toBeHidden();
    await expect(removeButton(page)).toBeVisible();
  });
}
