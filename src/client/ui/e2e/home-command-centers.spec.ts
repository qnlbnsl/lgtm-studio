import { WEB_CONTRACT } from '@lgtm/api/revision';
import { AddonService, HomeService } from '@lgtm/api/addons';
import { RunnerService } from '@lgtm/api/runners';
import { ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { UsageService, UsageDimension } from '@lgtm/api/usage';
import { SettingsService } from '@lgtm/api/settings';
import { RequestAction, RequestService, RequestState } from '@lgtm/api/requests';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { expect, type Locator, type Page } from '@playwright/test';
import { resolve } from 'node:path';
import { serveAgentServer } from './support/agent-server';
import { untilAborted } from './support/final-gaps-pages';
import { serveWebsite, test } from './support/repository-server';
import { openStudio, studioTest, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const exact = { exact: true };
const shots = resolve(import.meta.dirname, '../../../../design/builds/addons-and-home');
/** The design captures are written only when asked, so an ordinary run never changes tracked files. */
const capture = (page: Page, name: string) => process.env.HOME_CAPTURE === '1' ? page.screenshot({ path: `${shots}/${name}` }) : Promise.resolve();

const minutesAgo = (minutes: number) => timestampFromMs(Date.now() - minutes * 60_000);

// Two requests wait: an approval that has waited longest, and a question.
const homeTest = studioTest(() => workspace().set(RequestService.method.watchRequests, [
  { id: 'q-merge', projectId: 'apiref', agentId: 'apiref-lead', runnerId: 'studio', state: RequestState.OPEN, askedAt: minutesAgo(85),
    body: { case: 'permission', value: { action: RequestAction.EXECUTE, title: 'Merge docs/api-reference into main', subject: { case: 'command', value: 'git merge docs/api-reference' } } } },
  { id: 'q-size', projectId: 'console', agentId: 'threads-lead', runnerId: 'studio', state: RequestState.OPEN, askedAt: minutesAgo(72),
    body: { case: 'question', value: { message: 'How big is a large item?', questions: [{ text: 'How big is a large item?', ownText: true, options: [] }] } } },
]));
homeTest.use({ ignoreHTTPSErrors: true });

async function openHome(page: Page, studio: StudioSite) {
  await openStudio(page, studio);
  await expect(page.locator('.hc-grid')).toBeVisible();
  // The server's layout has arrived when "Coming up" is drawn.
  await expect(widget(page, 'Coming up')).toBeVisible();
}

const widget = (page: Page, name: string) => page.locator('.hc-grid > section.hc-w:not([data-dnd-placeholder])', { has: page.getByRole('heading', { name, ...exact }) });
const order = (page: Page) => page.locator('.hc-grid > section.hc-w:not([data-dnd-placeholder]) h2').allTextContents();
/** The "Widgets" panel: a side region on a desk, and a dialog where it covers the page. */
const panelOf = (page: Page) => page.locator('.hc-panel[aria-labelledby="hc-panel-title"]');
const sizeOf = async (tile: Locator) => (await tile.getAttribute('class'))!.split(/\s+/).find((c) => /^[SML]$/.test(c));

/** Waits until no widget is settling from the last change, so its box is where it stands. */
const settled = (page: Page) => page.waitForFunction(() => [...document.querySelectorAll('.hc-grid > .hc-w')].every((el) => !el.getAnimations().length));

/** Leaves Default and comes back, so the order on screen is the one the server saved. */
async function reopenDefault(page: Page) {
  await page.getByRole('link', { name: /Release watch/ }).click();
  await expect(page.getByRole('heading', { name: 'Failed runs', ...exact })).toBeVisible();
  await page.getByRole('link', { name: /^Default/ }).click();
  await expect(widget(page, 'Coming up')).toBeVisible();
}

homeTest('Home shows command center tabs over widgets, sorts Needs attention and opens the Widgets panel, in light and dark', async ({ page, studio }, info) => {
  const phone = info.project.name === 'phone';
  await openHome(page, studio);
  const tabs = page.getByRole('navigation', { name: 'Command centers', ...exact });
  await expect(tabs.getByRole('link', { name: /^Default/ })).toHaveAttribute('aria-current', 'page');
  await expect(tabs.getByRole('link', { name: 'Release watch by Example author', ...exact })).toBeVisible();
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
  await attention.getByRole('group', { name: 'Type' }).getByRole('button', { name: /^Approval/ }).click();
  await expect(titles).toHaveText(['Merge docs/api-reference into main']);
  await attention.getByRole('button', { name: 'Clear', ...exact }).click();

  // Nothing scrolls sideways, and on a phone a Small widget takes half of the one column.
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await page.emulateMedia({ colorScheme: 'light' });
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'light');
  await page.waitForTimeout(400);
  await capture(page, `T6-home-${phone ? 'phone' : 'desktop'}-light.png`);

  // The Widgets panel lists every widget with where it comes from. Needs attention loses three columns meanwhile.
  await page.getByRole('button', { name: /^Widgets/ }).click();
  const panel = panelOf(page);
  await expect(panel.getByText('On this command center · 3', exact)).toBeVisible();
  await expect(panel.getByText('From Release watch · by Example author').first()).toBeVisible();
  for (const name of ['Needs attention', 'Spend by repository']) {
    const entry = panel.getByRole('listitem').filter({ has: page.getByText(name, exact) });
    await expect(entry.getByText('Built in', exact)).toBeVisible();
  }
  await expect(panel.getByText(/by LGTM Studio/i)).toHaveCount(0);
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
  await capture(page, `T6-home-${phone ? 'phone' : 'desktop'}-dark.png`);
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
  // Neither waiting request is of a kind that this command center holds.
  await expect(widget(page, 'Needs attention')).toBeVisible();
  await expect(widget(page, 'Needs attention').locator('tr.rq')).toHaveCount(0);
  await page.getByRole('button', { name: 'New', ...exact }).click();
  await expect(page.getByRole('link', { name: 'My command center by you', ...exact })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByText('This command center has no widgets yet.', exact)).toBeVisible();
  await expect(panelOf(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Delete command center', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete command center', ...exact }).click();
  await expect(page.getByRole('link', { name: 'My command center by you', ...exact })).toHaveCount(0);
  await expect(page.getByRole('link', { name: /^Default/ })).toHaveAttribute('aria-current', 'page');
});

test('a shipped Dashboard shows Built in and renders its live usage table from the groups the server sends', async ({ browser, viewport, website }) => {
  const web = await serveWebsite(website);
  const server = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes(router) {
    router.rpc(SessionService.method.getServer, () => ({ product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [AddonService.typeName, HomeService.typeName, ProjectService.typeName, SettingsService.typeName, UsageService.typeName] }));
    router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { runners: [] } } };
      await untilAborted(signal);
    });
    router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { repositories: [] } } };
      await untilAborted(signal);
    });
    router.rpc(SettingsService.method.watchServiceSettings, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { views: [{ settings: { firstRunDone: true } }] } } };
      await untilAborted(signal);
    });
    router.rpc(AddonService.method.watchAddons, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { addons: [{ id: 'studio-board', shipped: true,
        manifest: { name: 'Studio board', kind: 'dashboard', by: 'LGTM Studio' }, installed: { effective: 'on' } }] } } };
      await untilAborted(signal);
    });
    router.rpc(UsageService.method.getUsage, ({ groupBy }) => ({
      groups: groupBy === UsageDimension.PROJECT ? [
        { key: 'a', label: 'First app', amount: { tokens: 42n } },
        { key: 'b', label: 'Second app', amount: { tokens: 203n } },
      ] : [],
    }));
    router.rpc(HomeService.method.watchCommandCenters, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { centers: [{ key: 'studio-board/main', name: 'Studio board',
        by: 'LGTM Studio', shown: true, origin: 'addon', placements: [{ widget: 'studio-board/usage', size: 'L' }] }],
        widgets: [{ key: 'studio-board/usage', name: 'Live usage', addonId: 'studio-board', available: true, size: 'L', sizes: ['L'],
          view: { from: 'usage', groupBy: 'project', sort: [{ field: 'tokens', direction: 'desc' }],
            large: { drawing: { case: 'table', value: { columns: [
              { title: 'Project', value: '{group}' }, { title: 'Tokens', value: '{tokens}' },
            ] } } } } }] } } };
      await untilAborted(signal);
    });
  } });
  const page = await browser.newPage({ ignoreHTTPSErrors: true, viewport });
  try {
    await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
    await page.goto(web.origin + '/#/home');
    const tabs = page.getByRole('navigation', { name: 'Command centers', ...exact });
    await expect(tabs.getByRole('link', { name: 'Studio board Built in', ...exact })).toBeVisible();
    const table = widget(page, 'Live usage').getByRole('table');
    await expect(table.locator('tbody td')).toHaveText(['Second app', '203', 'First app', '42']);
    await table.getByRole('button', { name: 'Tokens' }).click();
    await expect(table.locator('tbody td')).toHaveText(['First app', '42', 'Second app', '203']);
  } finally {
    await page.close();
    await server.stop();
    await web.stop();
  }
});

homeTest('a widget moves by dragging its handle and resizes by its corner and by the size buttons', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'Dragging is checked with a mouse at desk width.');
  await openHome(page, studio);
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
  // The widgets settle from their old places first; the corner is measured once they stand still.
  await settled(page);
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
});

homeTest('the keyboard alone moves, resizes and removes a widget', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'The keyboard path is the same on a phone; the desk run covers it.');
  await openHome(page, studio);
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
  // Focus goes to the handle of the widget beside the removed one, not to the page.
  await expect(page.getByRole('button', { name: 'Move Coming up', ...exact })).toBeFocused();

  await page.getByRole('button', { name: 'Done', ...exact }).focus();
  await page.keyboard.press('Enter');
  await reopenDefault(page);
  expect(await order(page)).toEqual(['Needs attention', 'Coming up']);
  expect(await sizeOf(widget(page, 'Coming up'))).toBe('S');
});

homeTest('Change scope saves the repositories and request types of a command center', async ({ page, studio }) => {
  await openHome(page, studio);
  // Default holds everything, so it offers no scope to change.
  await expect(page.getByRole('button', { name: 'Change scope', ...exact })).toHaveCount(0);
  await page.getByRole('link', { name: /Release watch/ }).click();
  const chips = page.getByRole('list', { name: 'Scope', ...exact }).getByRole('listitem');
  await expect(chips).toHaveText(['lgtm-studio', 'billing-api', 'Merge and Errored start']);
  await page.getByRole('button', { name: 'Change scope', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Change scope' });
  await expect(dialog.getByRole('checkbox', { name: 'billing-api', ...exact })).toBeChecked();
  await dialog.getByRole('checkbox', { name: 'billing-api', ...exact }).uncheck();
  await dialog.getByRole('checkbox', { name: 'Approval', ...exact }).check();
  await dialog.getByRole('button', { name: 'Save scope', ...exact }).click();
  await expect(dialog).toHaveCount(0);
  await expect(chips).toHaveText(['lgtm-studio', 'Approval, Merge and Errored start']);
  // The scope was saved: it stands after leaving the command center and coming back.
  await page.getByRole('link', { name: /^Default/ }).click();
  await expect(page.getByRole('list', { name: 'Scope', ...exact }).getByRole('listitem')).toHaveText(['All repositories', 'Every type']);
  await page.getByRole('link', { name: /Release watch/ }).click();
  await expect(chips).toHaveText(['lgtm-studio', 'Approval, Merge and Errored start']);
  // Clearing every box means every repository and every type.
  await page.getByRole('button', { name: 'Change scope', ...exact }).click();
  await dialog.getByRole('checkbox', { name: 'lgtm-studio', ...exact }).uncheck();
  for (const kind of ['Approval', 'Merge', 'Errored start']) await dialog.getByRole('checkbox', { name: kind, ...exact }).uncheck();
  await dialog.getByRole('button', { name: 'Save scope', ...exact }).click();
  await expect(chips).toHaveText(['All repositories', 'Every type']);
});

homeTest('on a phone, Needs attention sorts from a menu and the Widgets panel keeps the keyboard', async ({ page, studio }, info) => {
  test.skip(info.project.name !== 'phone', 'The column titles sort on a desk.');
  await openHome(page, studio);
  const attention = widget(page, 'Needs attention');
  const titles = attention.locator('tr.rq .rq-title .truncate');
  await expect(attention.getByRole('columnheader', { name: 'Title' })).toBeHidden();
  const sort = attention.getByRole('button', { name: /^Sort requests by/ });
  await expect(sort).toHaveAccessibleName('Sort requests by Waiting, descending');
  await expect(titles.first()).toHaveText('Merge docs/api-reference into main');
  await sort.click();
  await page.getByRole('menuitemradio', { name: 'Title', ...exact }).click();
  await expect(sort).toHaveAccessibleName('Sort requests by Title, ascending');
  await expect(titles.first()).toHaveText('How big is a large item?');
  await sort.click();
  await page.getByRole('menuitemradio', { name: 'Descending', ...exact }).click();
  await expect(sort).toHaveAccessibleName('Sort requests by Title, descending');
  await expect(titles.first()).not.toHaveText('How big is a large item?');

  // The panel covers the page here, so it is a dialog that Tab and Shift+Tab do not leave.
  const opener = page.getByRole('button', { name: /^Widgets/ });
  await opener.click();
  const panel = page.getByRole('dialog', { name: 'Widgets' });
  await expect(panel.getByRole('button', { name: 'Close Widgets', ...exact })).toBeFocused();
  for (let i = 0; i < 4; i++) {
    await page.keyboard.press('Shift+Tab');
    expect(await panel.evaluate((el) => el.contains(document.activeElement))).toBe(true);
  }
  for (let i = 0; i < 12; i++) {
    await page.keyboard.press('Tab');
    expect(await panel.evaluate((el) => el.contains(document.activeElement))).toBe(true);
  }
  // Escape closes it from any control inside, and focus goes back to the button that opened it.
  await panel.getByRole('button', { name: 'Add Working now', ...exact }).focus();
  await page.keyboard.press('Escape');
  await expect(panel).toHaveCount(0);
  await expect(opener).toBeFocused();
});

homeTest('a change made while a save runs wins, and an interrupted corner drag changes nothing', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'The corner is checked with a mouse at desk width.');
  await openHome(page, studio);
  await page.getByRole('button', { name: 'Arrange', ...exact }).click();
  const tile = widget(page, 'Coming up');
  // Three sizes in a row, with no wait between them: the last one is what stays and what is saved.
  await page.evaluate(() => {
    const tile = [...document.querySelectorAll('.hc-grid > section.hc-w')].find((el) => el.querySelector('h2')?.textContent === 'Coming up')!;
    for (const name of ['Small', 'Large', 'Small']) tile.querySelector<HTMLButtonElement>(`button[aria-label="${name}"]`)!.click();
  });
  await expect.poll(() => sizeOf(tile)).toBe('S');
  await settled(page);
  await page.getByRole('button', { name: 'Done', ...exact }).click();
  await reopenDefault(page);
  expect(await sizeOf(widget(page, 'Coming up'))).toBe('S');

  // A corner drag that the browser cancels puts the widget back as it was and saves nothing.
  await page.getByRole('button', { name: 'Arrange', ...exact }).click();
  const waiting = widget(page, 'Agents waiting on you');
  const corner = waiting.locator('.hc-corner');
  expect((await corner.boundingBox())!.width).toBeGreaterThanOrEqual(24);
  const box = (await corner.boundingBox())!;
  const left = (await waiting.boundingBox())!.x;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(left + 200, box.y, { steps: 6 });
  await expect(waiting).toHaveClass(/\bS\b/);
  await corner.dispatchEvent('pointercancel', { pointerId: 1, bubbles: true });
  await page.mouse.up();
  await expect.poll(() => sizeOf(waiting)).toBe('M');
  await page.getByRole('button', { name: 'Done', ...exact }).click();
  await reopenDefault(page);
  expect(await sizeOf(widget(page, 'Agents waiting on you'))).toBe('M');
});

homeTest('a three-quarter widget leaves room for two stacked widgets and retains its height', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'Narrow screens use the stacked layout.');
  await openHome(page, studio);
  await page.getByRole('button', { name: 'Arrange', ...exact }).click();
  for (const name of ['Agents waiting on you', 'Coming up']) {
    await widget(page, name).getByRole('button', { name: 'Small', ...exact }).click();
  }
  await settled(page);
  const attention = widget(page, 'Needs attention');
  const box = (await attention.boundingBox())!;
  const side = (await attention.locator('[data-edge=e]').boundingBox())!;
  const step = (box.width + 12) / 12;
  await page.mouse.move(side.x + 5, side.y + 10);
  await page.mouse.down();
  for (const delta of [2, 3]) {
    await page.mouse.move(side.x + 5 - delta * step, side.y + 10);
    await expect.poll(async () => Math.abs((await attention.boundingBox())!.width - (box.width - delta * step))).toBeLessThan(2);
  }
  await page.mouse.up();
  await attention.locator('.hc-corner').press('ArrowDown');
  const height = (await attention.boundingBox())!.height;
  expect(height).toBeGreaterThan(box.height);
  await page.getByRole('button', { name: 'Done', ...exact }).click();
  await reopenDefault(page);
  await settled(page);
  const saved = (await attention.boundingBox())!;
  const first = (await widget(page, 'Agents waiting on you').boundingBox())!;
  const second = (await widget(page, 'Coming up').boundingBox())!;
  expect(saved.height).toBe(height);
  expect(Math.abs(saved.width - box.width + 3 * step)).toBeLessThan(2);
  expect(first.x).toBeGreaterThan(saved.x + saved.width);
  expect(second.x).toBe(first.x);
  expect(second.y).toBeGreaterThan(first.y);
  expect(second.y).toBeLessThan(saved.y + saved.height);
});
