import { expect, test } from '@playwright/test';
import { exact, plan, signIn } from './support';

// The lead starts no explorer and asks at once. The server refuses the question, the parts say why they lack a
// result, and the products follow only after the owner goes on without each of them.
test('Products follow the settled discovery, and their selection unlocks the inventory', async ({ page, request }) => {
  await signIn(page);
  await page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact }).click();
  // Each decision of the owner can start one more turn of the lead, and each turn asks again.
  await plan(request, { turns: Array.from({ length: 12 }, (_, i) => [
    { call: { tool: 'ask_owner', result: 'products-choice-' + i, arguments: {
      question: 'Which products are active?', import_choice: 'products', active_products: ['Site'],
      options: [{ label: 'Site', description: 'The active product.', component_paths: ['site'] },
        { label: 'Legacy', description: 'A retired product.', component_paths: ['legacy'] }],
    } } },
  ]) });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  const steps = page.getByRole('list', { name: 'Import steps' });
  const products = steps.getByRole('button', { name: /Products/ });
  const open = page.getByRole('region', { name: 'Progress', ...exact });
  await expect(open.locator('[data-part="tests"]')).toContainText('before it started this explorer');
  await expect(products).toBeDisabled();
  await expect(page.getByRole('checkbox', { name: /Site/ })).toHaveCount(0);
  const projectId = /\/p\/([^/?#]+)/.exec(page.url())![1];
  for (const part of ['products', 'dependencies', 'interface', 'tests', 'architecture']) {
    const row = open.locator(`[data-part="${part}"]`);
    await row.getByRole('button', { name: 'Skip', ...exact }).click();
    await expect(row.getByRole('button', { name: 'Skip', ...exact })).toHaveCount(0);
  }
  await expect(products).toHaveAttribute('aria-current', 'step');
  const inventory = async () => {
    const response = await page.request.post('/lgtm.v1.RequestService/GetImportExtrasInventory', {
      headers: { 'Connect-Protocol-Version': '1' }, data: { projectId },
    });
    expect(response.ok(), await response.text()).toBe(true);
    return response.json();
  };
  await expect(page.getByRole('checkbox', { name: /Site/ })).toBeChecked();
  await expect(page.getByRole('checkbox', { name: /Legacy/ })).not.toBeChecked();
  expect((await inventory()).productsPending).toBe(true);
  await page.getByRole('button', { name: 'Continue with 1 product' }).click();
  await expect(steps.getByRole('button', { name: /Extras/ })).toHaveAttribute('aria-current', 'step');
  const saved = await inventory();
  expect(saved.componentPaths).toEqual(['site']);
  expect(saved.inventory.head).toBeTruthy();
  await page.reload();
  await expect(steps.getByRole('button', { name: /Extras/ })).toHaveAttribute('aria-current', 'step');
  expect(await inventory()).toEqual(saved);
});
