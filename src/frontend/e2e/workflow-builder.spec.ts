import { expect } from '@playwright/test';
import { workflowTest as test } from './support/workflow-server';

test('The list explains precedence and opens the shipped workflow as read only', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/workflows`);
  await expect(page.getByText("A project uses its repository's workflow, then this server's, then LGTM Studio's.")).toBeVisible();
  const list = page.getByRole('table', { name: 'Workflows', exact: true });
  await expect(list).toContainText('LGTM Studio');
  await expect(list).toContainText('Read only');
  await expect(list.getByRole('button', { name: 'Workflow actions', exact: true }).first()).toBeVisible();
  await list.getByRole('link', { name: 'Build loop', exact: true }).click();
  await expect(page).toHaveURL(/workflows\/default\/phases/);
  await expect(page.getByText("LGTM Studio's workflow is read only")).toBeVisible();
  await expect(page.getByRole('button', { name: 'Make a copy for this server', exact: true })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveCount(0);
  await expect(page.getByRole('link', { name: 'History', exact: true })).toBeVisible();
});

test('The skip link reaches the workflow content and a closed drawer keeps focus outside', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await expect(page.locator('.wfb-table')).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Skip to content', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('#main-content')).toBeFocused();
  if (info.project.name === 'phone') {
    await expect(page.locator('.sidebar')).toHaveAttribute('inert', '');
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press('Tab');
      expect(await page.evaluate(() => !!document.activeElement?.closest('.sidebar'))).toBe(false);
    }
    await page.getByRole('button', { name: 'Open navigation', exact: true }).click();
    await expect(page.locator('.sidebar')).not.toHaveAttribute('inert');
  }
});

test('The navigator supports the keyboard, and a move is added and edited beside its phase', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page).toHaveURL(/workflows\/server\/phases/);
  const nav = page.getByRole('navigation', { name: 'Workflow phases', exact: true });
  const define = nav.getByRole('button', { name: /^Define/ });
  await define.focus();
  await define.press('ArrowDown');
  await expect(page).toHaveURL(/phase=plan/);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Phases', exact: true }).click();
  await nav.getByRole('button', { name: /^Build/ }).click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Build');
  const add = page.getByRole('group', { name: 'Add move', exact: true });
  await add.getByRole('combobox', { name: 'To', exact: true }).selectOption('done|');
  await add.getByRole('textbox', { name: 'Label', exact: true }).fill('Ready for delivery');
  await add.getByRole('combobox', { name: 'Made by', exact: true }).selectOption('2');
  await add.getByRole('combobox', { name: 'Gate', exact: true }).selectOption('tasks_done');
  await add.getByRole('button', { name: 'Add move', exact: true }).click();
  const row = page.getByRole('row').filter({ hasText: 'Ready for delivery' });
  await expect(row).toContainText('Tasks done');
  await row.getByRole('button', { name: 'Move actions', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click();
  await page.getByRole('textbox', { name: 'Label', exact: true }).first().fill('Ready to ship');
  await page.getByRole('textbox', { name: 'Label', exact: true }).first().press('Enter');
  await expect(page.getByRole('row').filter({ hasText: 'Ready to ship' })).toContainText('Owner');
  const name = page.getByRole('textbox', { name: 'Phase name', exact: true });
  await name.fill('');
  await page.getByRole('button', { name: '1 problem', exact: true }).click();
  await expect(page.getByRole('menu')).toContainText('has a name that is missing or not valid');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('menu')).toHaveCount(0);
  await expect(page.getByRole('button', { name: '1 problem', exact: true })).toBeFocused();
  await expect(page.getByRole('button', { name: /Save as version 2|^Save$/ }).filter({ visible: true })).toBeDisabled();
  await name.fill('Build');
  await expect(page.getByRole('button', { name: /Save as version 2|^Save$/ }).filter({ visible: true })).toBeEnabled();
  await name.press('ControlOrMeta+s');
  await expect(page.locator('.wfb-state').filter({ visible: true })).toHaveText('Saved as version 2');
});

test('Outgoing brackets reach the target rows and explain their marks', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await page.locator('.wfb-nav-row[data-select="build"]').click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Build');
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Phases', exact: true }).click();
  await expect(page.locator('.wfb-nav-legend')).toContainText('Forward');
  await expect.poll(() => page.locator('.wfb-arcs > g').count()).toBe(2);
  const brackets = await page.locator('.wfb-arcs').evaluate((svg) => {
    const origin = svg.getBoundingClientRect();
    return [...svg.querySelectorAll(':scope > g')].map((g) => {
      const path = g.querySelector('path')!;
      const end = path.getPointAtLength(path.getTotalLength()).matrixTransform(path.getScreenCTM()!);
      const target = document.querySelector(`[data-phase="${g.getAttribute('data-to')}"]`)!.getBoundingClientRect();
      return { width: origin.width, error: Math.abs(end.y - target.top - target.height / 2), turns: path.getAttribute('d'), gate: !!g.querySelector('svg') };
    });
  });
  expect(brackets.every((b) => b.width === 36 && b.error < 1 && /H .* V .* H /.test(b.turns!))).toBe(true);
  expect(brackets.filter((b) => b.gate)).toHaveLength(1);
});

test('Workflow content keeps its inset, compact controls, and single-line move height', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  const heading = page.getByRole('heading', { name: 'Workflows', exact: true });
  await expect(heading).toBeVisible();
  const inset = await heading.evaluate((el) => {
    const pane = el.closest('.svc-page')!.getBoundingClientRect();
    const table = document.querySelector('.wfb-table')!.getBoundingClientRect();
    return { left: el.getBoundingClientRect().left - pane.left, right: pane.right - table.right };
  });
  expect(inset.left).toBeGreaterThanOrEqual(12);
  expect(inset.right).toBeGreaterThanOrEqual(12);
  expect((await page.locator('.wfb-list').boundingBox())!.width).toBeLessThanOrEqual(900);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await page.locator('.wfb-nav-row[data-select="build"]').click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Build');
  const lane = page.getByRole('combobox', { name: 'Board lane', exact: true });
  await expect(lane).toBeVisible();
  const compact = await lane.evaluate((el) => ({
    lane: el.getBoundingClientRect().width,
    scope: document.querySelector('.wfb-props .seg')!.getBoundingClientRect().width,
    row: document.querySelector('.wfb-moves tbody tr')!.getBoundingClientRect().height,
    token: parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--row')),
  }));
  expect(compact.lane).toBeLessThan(180);
  expect(compact.scope).toBeLessThan(190);
  if (info.project.name === 'desktop') expect(compact.row).toBe(compact.token);
  await page.locator('.wfb-detail').evaluate((el) => { el.scrollTop = el.scrollHeight; });
  await page.goto(`${site.origin}/#/workflows/server/phases?phase=done`);
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Done');
  await expect.poll(() => page.locator('.wfb-detail').evaluate((el) => el.scrollTop)).toBe(0);
});

test('The Map attaches gate marks to cross-scope routes and opens a phase', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await page.locator('.wfb-nav-row[data-select="build"]').click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Build');
  if (info.project.name === 'phone') {
    await expect(page.getByRole('link', { name: 'Map', exact: true })).toBeHidden();
    return;
  }
  const add = page.getByRole('group', { name: 'Add move', exact: true });
  await add.getByRole('combobox', { name: 'To', exact: true }).selectOption('define|');
  await add.getByRole('textbox', { name: 'Label', exact: true }).fill('Agree again');
  await add.getByRole('combobox', { name: 'Gate', exact: true }).selectOption('tasks_done');
  await add.getByRole('button', { name: 'Add move', exact: true }).click();
  await page.getByRole('link', { name: 'Map', exact: true }).click();
  const distance = await page.locator('.wfb-map-svg').evaluate((svg) => {
    const group = [...svg.querySelectorAll('g')].find((g) => g.querySelector('text')?.textContent === 'Agree again')!;
    const path = svg.querySelector<SVGPathElement>(`.wfb-map-route[data-move="${group.getAttribute('data-move')}"]`)!;
    const lock = group.querySelector('svg')!;
    const rect = lock.getBoundingClientRect(), center = new DOMPoint(rect.x + rect.width / 2, rect.y + rect.height / 2);
    let closest = Infinity;
    for (let i = 0; i <= path.getTotalLength(); i++) {
      const point = path.getPointAtLength(i).matrixTransform(path.getScreenCTM()!);
      closest = Math.min(closest, Math.hypot(point.x - center.x, point.y - center.y));
    }
    return closest;
  });
  expect(distance).toBeLessThan(8);
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Done');
});
