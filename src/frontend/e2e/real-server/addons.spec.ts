import { expect, test } from '@playwright/test';
import { exact, signIn } from './support';

test('Home saves an added widget and restores it in place after toggling its add-on and creating a local widget', async ({ page, request }) => {
  await signIn(page);
  const dashboard = page.locator('.hc-grid > section.hc-w h2');
  const initial = ['Needs attention', 'Agents waiting on you', 'Coming up', 'Recommendations'];
  await expect(dashboard).toHaveText(initial);
  await page.getByRole('link', { name: /^Activity/ }).click();
  await expect(dashboard).toHaveText(['Working now', 'Workflow runs', 'Usage']);
  await page.getByRole('link', { name: /^Default/ }).click();
  await expect(dashboard).toHaveText(initial);
  await page.getByRole('button', { name: /^Widgets/ }).click();
  await page.getByRole('button', { name: 'Add Working now', ...exact }).click();
  await expect(dashboard).toHaveText([...initial, 'Working now']);
  await expect(page.locator('.hc-panel-body')).toHaveAttribute('aria-busy', 'false');
  await page.reload();
  await expect(dashboard).toHaveText([...initial, 'Working now']);

  const toggle = async (turnOn: boolean) => {
    await page.goto('/#/settings?section=addons');
    await page.getByRole('searchbox', { name: 'Search add-ons' }).fill('Coming up');
    await page.getByRole('table', { name: 'Add-ons' }).getByRole('button', { name: /^Coming up/ }).click();
    const detail = page.getByRole('complementary', { name: 'Coming up', ...exact });
    const control = detail.getByRole('switch');
    await expect(control).toBeChecked({ checked: !turnOn });
    await control.click();
    await expect(control).toBeChecked({ checked: turnOn });
    await page.goto('/#/home');
    await page.reload();
  };
  await toggle(false);
  await expect(dashboard).toHaveText(['Needs attention', 'Agents waiting on you', 'Recommendations', 'Working now']);
  await toggle(true);
  await expect(dashboard).toHaveText([...initial, 'Working now']);

  await page.goto('/#/settings?section=addons');
  await page.getByRole('button', { name: 'New from a template', ...exact }).click();
  await page.getByRole('menuitem', { name: /^Widget/ }).click();
  const form = page.getByRole('dialog', { name: 'New Widget from a template' });
  await form.getByLabel('Name', exact).fill('Local test widget');
  await form.getByRole('combobox', { name: 'Machine', ...exact }).selectOption({ label: 'Browser machine' });
  const response = await request.get('/.harness/picker');
  expect(response.ok()).toBe(true);
  const { root } = await response.json() as { root: string };
  await form.getByLabel('Folder path on the selected machine').fill(root + '/local-widget');
  await form.getByRole('button', { name: 'Create', ...exact }).click();
  const widget = page.getByRole('complementary', { name: 'Local test widget', ...exact });
  await expect(widget.getByRole('switch')).toBeChecked({ checked: false });
  await widget.getByRole('button', { name: 'Refresh', ...exact }).click();
  await expect(widget.getByText('Folder checked', exact)).toBeVisible();
  await widget.getByRole('switch').click();
  await expect(widget.getByRole('switch')).toBeChecked();
});
