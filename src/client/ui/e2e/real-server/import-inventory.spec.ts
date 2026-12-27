import { expect, test } from '@playwright/test';
import { exact, plan, record, signIn, text } from './support';

test('a direct import drafts its requirements from the checkout and refuses cleanup work', async ({ page, request }) => {
  await signIn(page);
  const repo = page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact });
  const scan = page.waitForResponse(r => r.url().endsWith('.FileService/RepositorySetup'));
  await repo.click();
  const response = await scan;
  const { inventory } = await response.json();
  const setup = await page.request.post('/lgtm.v1.FileService/RepositorySetup', {
    headers: { 'Lgtm-Request-Key': crypto.randomUUID(), 'Connect-Protocol-Version': '1' },
    data: { checkout: response.request().postDataJSON().checkout, head: inventory.head, expectedBranch: inventory.branch, action: 'register_tests' },
  });
  expect(setup.ok(), await setup.text()).toBe(true);
  await plan(request, { turns: [[
    { call: { tool: 'write_end_result', result: 'cleanup', arguments: {
      statements: [{ number: 1, scope: { guide: true }, text: 'Remove stray builder report' }],
    } } },
    text('Reviewing the requirements.'),
  ]] });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\/center/);
  await page.getByRole('list', { name: 'Import steps' }).getByRole('button', { name: /Discover/ }).click();
  await expect(page.getByRole('button', { name: 'Review deliverables', ...exact })).toBeDisabled();
  await page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: 'Deliverables', ...exact }).click();
  const refused = await record(request, 'cleanup') as { result?: { isError?: boolean } };
  expect(refused.result?.isError, JSON.stringify(refused)).toBe(true);
  expect(JSON.stringify(refused)).toContain('outside import');
  const draft = page.getByRole('complementary', { name: 'Import requirements' });
  await expect(draft).toContainText('The guide describes the repository');
  await expect(draft).not.toContainText('builder report');
});
