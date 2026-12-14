import { expect, type Locator, type Page } from '@playwright/test';
import { resolve } from 'node:path';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const shots = resolve(import.meta.dirname, '../../../design/builds/addons-and-home');

async function openSample(page: Page, origin: string) {
  await page.goto(origin + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.locator('.hc-grid')).toBeVisible();
  // The sample engine's layout has arrived when "Coming up" is drawn.
  await expect(widget(page, 'Coming up')).toBeVisible();
}

const widget = (page: Page, name: string) => page.locator('.hc-grid > section.hc-w:not([data-dnd-placeholder])', { has: page.getByRole('heading', { name, ...exact }) });
const order = (page: Page) => page.locator('.hc-grid > section.hc-w:not([data-dnd-placeholder]) h2').allTextContents();
const sizeOf = async (tile: Locator) => (await tile.getAttribute('class'))!.split(/\s+/).find((c) => /^[SML]$/.test(c));

/** Leaves Default and comes back, so the order on screen is the one the server saved. */
async function reopenDefault(page: Page) {
  await page.getByRole('link', { name: /Release watch/ }).click();
  await expect(page.getByRole('heading', { name: 'Failed runs', ...exact })).toBeVisible();
  await page.getByRole('link', { name: /^Default/ }).click();
  await expect(widget(page, 'Coming up')).toBeVisible();
}

test('Home shows command center tabs over widgets, sorts Needs attention and opens the Widgets panel, in light and dark', async ({ page, website }, info) => {
  const web = await serveWebsite(website);
  try {
    const phone = info.project.name === 'phone';
    await openSample(page, web.origin);
    const tabs = page.getByRole('navigation', { name: 'Command centers', ...exact });
    await expect(tabs.getByRole('link', { name: /^Default/ })).toHaveAttribute('aria-current', 'page');
    await expect(tabs.getByRole('link', { name: 'Release watch by tomas-lind', ...exact })).toBeVisible();
    await expect(tabs.getByRole('button', { name: 'New', ...exact })).toBeVisible();
    await expect(page.getByRole('list', { name: 'Scope', ...exact }).getByRole('listitem')).toHaveText(['All repositories', 'Every type']);
    expect(await order(page)).toEqual(['Needs attention', 'Agents waiting on you', 'Coming up']);
    // Widgets at rest carry no controls.
    await expect(page.locator('.hc-grid').getByRole('button', { name: /^(Move|Remove) / })).toHaveCount(0);
    await expect(page.locator('.hc-corner')).toHaveCount(0);

    // Every column title sorts the table, which opens with the longest wait first.
    const attention = widget(page, 'Needs attention');
    const titles = attention.locator('tr.rq .rq-title .truncate');
    await expect(titles.first()).toHaveText('Merge docs/api-reference into main');
    if (!phone) {
      await expect(attention.getByRole('columnheader', { name: 'Waiting' })).toHaveAttribute('aria-sort', 'descending');
      await attention.getByRole('button', { name: 'Title', ...exact }).click();
      await expect(attention.getByRole('columnheader', { name: 'Title' })).toHaveAttribute('aria-sort', 'ascending');
      await expect(titles.first()).toHaveText('How big is a large item?');
      await attention.getByRole('button', { name: 'Waiting', ...exact }).click();
      await expect(titles.first()).toHaveText('Merge docs/api-reference into main');
    }
    // "Show answered" and the type segments are kept.
    await expect(attention.getByRole('checkbox', { name: 'Show answered', ...exact })).toBeVisible();
    await attention.getByRole('group', { name: 'Type' }).getByRole('button', { name: /^Merge/ }).click();
    await expect(titles).toHaveText(['Merge docs/api-reference into main']);
    await attention.getByRole('button', { name: 'Clear', ...exact }).click();

    // Nothing scrolls sideways, and on a phone a Small widget takes half of the one column.
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await page.emulateMedia({ colorScheme: 'light' });
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${shots}/T6-home-${phone ? 'phone' : 'desktop'}-light.png` });

    // The Widgets panel lists every widget with where it comes from. Needs attention loses three columns meanwhile.
    await page.getByRole('button', { name: /^Widgets/ }).click();
    const panel = page.getByRole('complementary', { name: 'Widgets' });
    await expect(panel.getByText('On this command center · 3', exact)).toBeVisible();
    await expect(panel.getByText('From Release watch · by tomas-lind').first()).toBeVisible();
    if (!phone) {
      await expect(attention.getByRole('columnheader', { name: 'Repository' })).toBeHidden();
      await expect(attention.getByRole('columnheader', { name: 'Stage' })).toBeVisible();
      expect((await panel.boundingBox())!.width).toBe(344);
    }
    await panel.getByRole('button', { name: 'Add Working now', ...exact }).click();
    await expect(panel.getByText('On this command center · 4', exact)).toBeVisible();
    await page.emulateMedia({ colorScheme: 'dark' });
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    // Colours change with a short transition; the picture waits for it to end.
    await page.waitForTimeout(400);
    await page.screenshot({ path: `${shots}/T6-home-${phone ? 'phone' : 'desktop'}-dark.png` });
    await panel.getByRole('button', { name: 'Remove Working now', ...exact }).click();
    await expect(panel.getByText('On this command center · 3', exact)).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    if (!phone) await expect(attention.getByRole('columnheader', { name: 'Repository' })).toBeVisible();

    if (phone) {
      await page.getByRole('button', { name: 'Arrange', ...exact }).click();
      await widget(page, 'Coming up').getByRole('button', { name: 'Small', ...exact }).click();
      const small = await widget(page, 'Coming up').boundingBox();
      const grid = await page.locator('.hc-grid').boundingBox();
      expect(Math.abs(small!.width - (grid!.width - 12) / 2)).toBeLessThan(2);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    }

    // Release watch is scoped to two repositories and two kinds, and "New" makes an empty command center.
    await page.getByRole('link', { name: /Release watch/ }).click();
    await expect(page.getByRole('list', { name: 'Scope', ...exact }).getByRole('listitem')).toHaveText(['lgtm-studio', 'billing-api', 'Merge and Errored start']);
    await expect(widget(page, 'Needs attention').locator('tr.rq')).toHaveCount(1);
    await page.getByRole('button', { name: 'New', ...exact }).click();
    await expect(page.getByRole('link', { name: 'My command center by you', ...exact })).toHaveAttribute('aria-current', 'page');
    await expect(page.getByText('This command center has no widgets yet.', exact)).toBeVisible();
    await expect(page.getByRole('complementary', { name: 'Widgets' })).toBeVisible();
  } finally {
    await web.stop();
  }
});

test('a widget moves by dragging its handle and resizes by its corner and by the size buttons', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'Dragging is checked with a mouse at desk width.');
  const web = await serveWebsite(website);
  try {
    await openSample(page, web.origin);
    await page.getByRole('button', { name: 'Arrange', ...exact }).click();
    await expect(page.getByRole('button', { name: 'Done', ...exact })).toBeVisible();

    // Drag "Coming up" by its handle to the left half of "Agents waiting on you".
    const handle = widget(page, 'Coming up').getByRole('button', { name: 'Move Coming up', ...exact });
    const from = (await handle.boundingBox())!;
    const target = (await widget(page, 'Agents waiting on you').boundingBox())!;
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
    await page.mouse.down();
    for (let i = 1; i <= 12; i++) {
      await page.mouse.move(from.x + (target.x + 40 - from.x) * i / 12, from.y + (target.y + 60 - from.y) * i / 12);
    }
    // The widget stays in place at half opacity, a line marks where it will land, and nothing has moved yet.
    await expect(page.locator('.hc-drop')).toBeVisible();
    expect(await page.locator('.hc-drop').evaluate((el) => el.getBoundingClientRect().width)).toBe(2);
    await expect(page.locator('.hc-w[data-dnd-placeholder]')).toHaveCSS('opacity', '0.5');
    expect(await order(page)).toEqual(['Needs attention', 'Agents waiting on you', 'Coming up']);
    await page.mouse.up();
    await expect.poll(() => order(page)).toEqual(['Needs attention', 'Coming up', 'Agents waiting on you']);
    await expect(page.locator('.hc-drop')).toBeHidden();

    // Drag the corner of "Agents waiting on you" to one column: it becomes Small.
    const tile = widget(page, 'Agents waiting on you');
    const corner = tile.locator('.hc-corner');
    const box = (await corner.boundingBox())!;
    const left = (await tile.boundingBox())!.x;
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(left + 200, box.y, { steps: 6 });
    await page.mouse.up();
    await expect.poll(() => sizeOf(tile)).toBe('S');
    await expect(tile.getByRole('button', { name: 'Small', ...exact })).toHaveAttribute('aria-pressed', 'true');
    // "Needs attention" offers only Medium and Large.
    await expect(widget(page, 'Needs attention').getByRole('button', { name: 'Small', ...exact })).toBeDisabled();
    await widget(page, 'Needs attention').getByRole('button', { name: 'Medium', ...exact }).click();
    await expect.poll(() => sizeOf(widget(page, 'Needs attention'))).toBe('M');
    await expect(widget(page, 'Needs attention').getByRole('columnheader', { name: 'Repository' })).toBeHidden();
    await tile.getByRole('button', { name: 'Large', ...exact }).click();
    await expect.poll(() => sizeOf(tile)).toBe('L');

    await page.getByRole('button', { name: 'Done', ...exact }).click();
    await expect(page.locator('.hc-corner')).toHaveCount(0);
    await reopenDefault(page);
    expect(await order(page)).toEqual(['Needs attention', 'Coming up', 'Agents waiting on you']);
    expect(await sizeOf(widget(page, 'Agents waiting on you'))).toBe('L');
    expect(await sizeOf(widget(page, 'Needs attention'))).toBe('M');
  } finally {
    await web.stop();
  }
});

test('the keyboard alone moves, resizes and removes a widget', async ({ page, website }, info) => {
  test.skip(info.project.name === 'phone', 'The keyboard path is the same on a phone; the desk run covers it.');
  const web = await serveWebsite(website);
  try {
    await openSample(page, web.origin);
    const arrange = page.getByRole('button', { name: 'Arrange', ...exact });
    await arrange.focus();
    await page.keyboard.press('Enter');

    // dnd kit's keyboard sensor: Space picks up from the handle, an arrow chooses the place, Space drops. From the
    // right-hand widget, the nearest place to the left is before "Needs attention" across the top.
    await page.getByRole('button', { name: 'Move Coming up', ...exact }).focus();
    await page.keyboard.press('Space');
    await page.keyboard.press('ArrowLeft');
    await expect(page.locator('.hc-drop')).toBeVisible();
    expect(await page.locator('.hc-drop').evaluate((el) => el.getBoundingClientRect().height)).toBe(2);
    await page.keyboard.press('Space');
    await expect.poll(() => order(page)).toEqual(['Coming up', 'Needs attention', 'Agents waiting on you']);

    // "Move earlier" and "Move later" reach the same results as a drag.
    await page.getByRole('button', { name: 'Move Coming up later', ...exact }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => order(page)).toEqual(['Needs attention', 'Coming up', 'Agents waiting on you']);
    await page.getByRole('button', { name: 'Move Coming up later', ...exact }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => order(page)).toEqual(['Needs attention', 'Agents waiting on you', 'Coming up']);
    await page.getByRole('button', { name: 'Move Coming up earlier', ...exact }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => order(page)).toEqual(['Needs attention', 'Coming up', 'Agents waiting on you']);

    await widget(page, 'Coming up').getByRole('button', { name: 'Small', ...exact }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => sizeOf(widget(page, 'Coming up'))).toBe('S');
    await page.getByRole('button', { name: 'Remove Agents waiting on you', ...exact }).focus();
    await page.keyboard.press('Enter');
    await expect.poll(() => order(page)).toEqual(['Needs attention', 'Coming up']);

    await page.getByRole('button', { name: 'Done', ...exact }).focus();
    await page.keyboard.press('Enter');
    await reopenDefault(page);
    expect(await order(page)).toEqual(['Needs attention', 'Coming up']);
    expect(await sizeOf(widget(page, 'Coming up'))).toBe('S');
  } finally {
    await web.stop();
  }
});
