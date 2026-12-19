import { expect, test } from '@playwright/test';
import { exact, machine, plan, signIn, text } from './support';

test('an existing repository survey reconciles the checkout with Studio before asking for approval', async ({ page, request }) => {
  await signIn(page);
  const repo = page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact });
  const repositoryId = /\/r\/([^/?#]+)/.exec((await repo.getAttribute('href'))!)![1];
  const scan = page.waitForResponse(r => r.url().endsWith('/FileService/RepositorySetup') || r.url().endsWith('.FileService/RepositorySetup'));
  await repo.click();
  const response = await scan;
  const { inventory } = await response.json();
  const headers = () => ({ 'Lgtm-Request-Key': crypto.randomUUID(), 'Connect-Protocol-Version': '1' });
  const setup = await page.request.post('/lgtm.v1.FileService/RepositorySetup', {
    headers: headers(),
    data: { checkout: response.request().postDataJSON().checkout, head: inventory.head, expectedBranch: inventory.branch, action: 'register_tests' },
  });
  expect(setup.ok(), await setup.text()).toBe(true);
  await plan(request, { turns: [[
    { call: { tool: 'set_read_up', result: 'summary', arguments: { text: 'The checkout already contains app.fig.' } } },
    { call: { tool: 'ask_owner', result: 'proposal', arguments: {
      question: 'Start?', import_deliverables: ['Remove stray builder report'],
    } } },
  ]] });
  const created = await page.request.post('/lgtm.v1.ProjectService/CreateProject', {
    headers: headers(),
    data: { clientId: (await machine(page.request)).id, repositoryId, goal: 'Survey the repository.', importRepository: true,
      kind: 'PROJECT_KIND_REPOSITORY', permissionLevel: 'PERMISSION_LEVEL_EDIT_WITHOUT_ASKING' },
  });
  expect(created.ok(), await created.text()).toBe(true);
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock).toContainText('Record design sources');
  await expect(dock).toContainText('Record sample-data mockups');
  await expect(dock).not.toContainText('builder report');
  await plan(request, { turns: [[text('Review the draft.')]] });
  await dock.getByRole('radio', { name: /Start import project/ }).check();
  await dock.getByRole('button', { name: 'Send answer', ...exact }).click();
  const draft = page.getByRole('complementary', { name: 'Import requirements' });
  await expect(draft).toContainText('Record design sources');
  await expect(draft).toContainText('Record sample-data mockups');
  await expect(draft).toContainText('interactive demo');
  await expect(draft).not.toContainText('builder report');
});
