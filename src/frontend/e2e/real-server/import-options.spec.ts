import { expect, test } from '@playwright/test';
import { exact, plan, signIn } from './support';

test('Products confirmation unlocks the inventory and only Extras settles testing', async ({ page, request }) => {
  await signIn(page);
  await page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact }).click();
  await plan(request, { turns: [[
    { call: { tool: 'ask_owner', result: 'products-choice', arguments: {
      question: 'Which products are active?', import_choice: 'products', active_products: ['Site'],
      options: [{ label: 'Site', description: 'The active product.', component_paths: ['site'] },
        { label: 'Legacy', description: 'A retired product.', component_paths: ['legacy'] }],
    } } },
  ], [
    { call: { tool: 'ask_owner', result: 'testing-choice', arguments: {
      question: 'The project has a Go suite.', import_choice: 'testing',
    } } },
  ]] });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  // Keep the conversation on one step when its answer unlocks Extras.
  await page.getByRole('list', { name: 'Import steps' }).getByRole('button', { name: /Discover/ }).click();
  const lead = page.getByRole('button', { name: 'Import lead', ...exact });
  await lead.click();
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock.getByRole('checkbox', { name: /Site/ })).toBeChecked();
  const projectId = /\/p\/([^/?#]+)/.exec(page.url())![1];
  const inventory = async () => {
    const response = await page.request.post('/lgtm.v1.RequestService/GetImportExtrasInventory', {
      headers: { 'Connect-Protocol-Version': '1' }, data: { projectId },
    });
    expect(response.ok(), await response.text()).toBe(true);
    return response.json();
  };
  expect((await inventory()).productsPending).toBe(true);
  await dock.getByRole('button', { name: /Send/ }).click();
  await dock.getByText('Test settings and setup commands', exact).click();
  await expect(dock.locator('pre')).toContainText('go>=1.22');
  await expect(dock.getByRole('radio')).toHaveCount(0);
  await expect(dock.getByRole('button', { name: /Send/ })).toHaveCount(0);
  const link = dock.getByRole('link', { name: 'The Extras step records this decision.' });
  await expect(link).toHaveAttribute('href', '#/p/' + projectId + '/center/extras');
  const saved = await inventory();
  expect(saved.componentPaths).toEqual(['site']);
  expect(saved.inventory.head).toBeTruthy();
  await page.reload();
  await lead.click();
  await expect(link).toBeVisible();
  expect(await inventory()).toEqual(saved);
});
