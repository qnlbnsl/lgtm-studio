// The page for any browser with the recent work and the read-only controls of the board, opened from the disk with the
// network blocked. The recent changes are grouped by task, the Recent work board shows the changed files with their
// notes, and the switch hides the highlights. An arrow is chosen to read its connections, the arrow keys move between
// the cards, and a context menu offers only actions that need no server.
//
// The page is exported from the sample workspace of the test server, which writes it with the shell, the style and
// the viewer of the Go server (src/server/internal/architecture/graph/offline). The sample graph of `dockside` names
// the task behind two of its three changes.
import { expect, type Locator, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test } from './support/architecture-site';

const exact = { exact: true };
const TASK = 'Task 4.2: Approve an import from the review screen';
const ASKED = 'Let me approve or reject an import after I read its rows.';
const DONE = 'The review screen sends the decision, and the server applies an approved import.';
// The agent's own note of each changed card of the sample task, distinct from the task's words.
const NOTES: Record<string, string> = {
  'f:web/src/screens/import-review.tsx': 'Now shows an approve and a reject button under the rows, so that the person decides after reading them.',
  'f:server/imports/approve.go': 'Applies an approved import and drops a rejected one, which is what the decision on the review screen needed.',
};

/** Exports the page with every part, and returns the path of the downloaded file. */
async function exportPage(page: Page, path: string): Promise<string> {
  await page.locator('.archb-tools').getByRole('button', { name: 'Export', ...exact }).click();
  await page.getByRole('menuitem', { name: /^Page for any browser/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Export a page for any browser', ...exact });
  await expect(dialog.getByRole('checkbox', { name: 'Recent work', ...exact })).toBeChecked();
  const [download] = await Promise.all([page.waitForEvent('download'), dialog.getByRole('button', { name: 'Export page', ...exact }).click()]);
  await expect(dialog).toBeHidden();
  await download.saveAs(path);
  return path;
}

const place = (page: Page) => new URLSearchParams(new URL(page.url()).hash.slice(1));
const card = (page: Page, id: string) => page.locator(`.card[data-id="${id}"]`);
/** The item of the card that holds the focus, or the empty string. */
const focused = (page: Page) => page.evaluate(() => document.activeElement?.closest('.card')?.getAttribute('data-id') ?? '');

/**
 * Clicks or right-clicks an arrow on the canvas where its line is: the point nearest its middle that no card and no
 * other arrow covers, because an arrow is not routed around the cards between its ends, and arrows that leave one
 * card meet near its side.
 */
async function onArrow(page: Page, from: string, to: string, button: 'left' | 'right' = 'left'): Promise<void> {
  const hit = page.locator(`.link-hit[data-from="${from}"][data-to="${to}"]`);
  await expect(hit).toHaveCount(1);
  await page.getByRole('region', { name: 'Map', ...exact }).scrollIntoViewIfNeeded();
  const at = await hit.evaluate((path) => {
    const line = path as SVGPathElement, m = line.getScreenCTM()!, length = line.getTotalLength();
    for (const part of [0.5, 0.45, 0.55, 0.4, 0.6, 0.35, 0.65, 0.3, 0.7, 0.25, 0.75, 0.2, 0.8, 0.15, 0.85, 0.1, 0.9]) {
      const p = line.getPointAtLength(length * part), x = m.a * p.x + m.c * p.y + m.e, y = m.b * p.x + m.d * p.y + m.f;
      const under = document.elementsFromPoint(x, y);
      if (under[0] === line && under.filter((e) => e.classList.contains('link-hit')).length === 1) return { x, y };
    }
    return null;
  });
  expect(at, 'A part of the arrow is free of cards.').not.toBeNull();
  await page.mouse.click(at!.x, at!.y, { button });
}

/** The names of the actions of an open context menu. */
async function actions(menu: Locator): Promise<string[]> {
  await expect(menu).toBeVisible();
  return menu.getByRole('menuitem').allTextContents();
}

test('the exported page groups recent work by task, chooses arrows, moves by the arrow keys and offers a read-only menu offline', async ({ page, site, browser }, info) => {
  await page.goto(site.page(sample.saved.id));
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  const file = await exportPage(page, info.outputPath('dockside.html'));
  const address = 'file://' + file;

  const context = await browser.newContext({ viewport: page.viewportSize()!, offline: true, permissions: ['clipboard-read', 'clipboard-write'] });
  const requests: string[] = [];
  context.on('request', (request) => requests.push(request.url()));
  const offline = await context.newPage();
  const errors: string[] = [];
  offline.on('pageerror', (error) => errors.push(error.message));
  await offline.goto(address);
  await expect(card(offline, 'a:web')).toBeVisible();

  // ---- Recent work: the grouping of the board, the marks of the changed cards, the Recent work board and the switch.
  const recent = offline.getByRole('group', { name: 'Recent work', ...exact });
  await expect(recent).toHaveAttribute('open', '');
  const task = recent.getByRole('region', { name: TASK, ...exact });
  await expect(task).toContainText('Asked for ' + ASKED);
  await expect(task).toContainText('Done ' + DONE);
  await expect(task.locator('.path')).toHaveText(['web/src/screens/import-review.tsx', 'server/imports/approve.go']);
  await expect(recent.getByRole('region', { name: 'Other changes', ...exact }).locator('.path')).toHaveText(['store/migrations/0002_queue.sql']);
  await expect(card(offline, 'a:web')).toHaveAttribute('data-changed', '1');
  // The area counts its changed card and carries no note, so it names no task on its card.
  await expect(card(offline, 'a:web')).not.toHaveAttribute('data-change-task');
  await expect(card(offline, 'a:web').locator('.card-flag')).toHaveText(' · 1 changed');

  await recent.getByRole('button', { name: 'Recent work board', ...exact }).click();
  const strip = offline.getByRole('region', { name: 'Recent work board', ...exact });
  await expect(strip).toContainText(/Recent work: \d+ changed files, grouped by task\./);
  expect(place(offline).get('rw')).toBe('1');
  const taskCards = offline.getByRole('group', { name: TASK, ...exact }).locator('.card');
  await expect(taskCards).toHaveCount(2);
  for (const id of ['f:web/src/screens/import-review.tsx', 'f:server/imports/approve.go']) {
    await expect(card(offline, id).locator('[data-change-note]')).toHaveText(NOTES[id]!);
    await expect(card(offline, id)).toHaveAttribute('data-change-task', 'task-sample-approve');
  }
  await expect(offline.getByRole('group', { name: 'Other changes', ...exact }).locator('.card[data-id="f:store/migrations/0002_queue.sql"] [data-change-note]')).toHaveCount(0);
  // The switch hides the marks and the notes, and a reload keeps the board and the choice.
  const highlight = recent.getByRole('switch', { name: 'Highlight changes', ...exact });
  await expect(highlight).toHaveAttribute('aria-checked', 'true');
  await highlight.click();
  await expect(offline.getByRole('switch', { name: 'Highlight changes', ...exact })).toHaveAttribute('aria-checked', 'false');
  await expect(offline.locator('[data-change-note]')).toHaveCount(0);
  await expect(offline.locator('.card[data-changed]')).toHaveCount(0);
  expect(place(offline).get('hc')).toBe('0');
  await offline.reload();
  await expect(offline.getByRole('region', { name: 'Recent work board', ...exact })).toBeVisible();
  await expect(card(offline, 'f:server/imports/approve.go')).toBeVisible();
  await expect(offline.locator('[data-change-note]')).toHaveCount(0);
  await offline.getByRole('switch', { name: 'Highlight changes', ...exact }).click();
  expect(place(offline).get('hc')).toBeNull();
  await expect(card(offline, 'f:server/imports/approve.go').locator('[data-change-note]')).toHaveText(NOTES['f:server/imports/approve.go']!);
  await offline.getByRole('region', { name: 'Recent work board', ...exact }).getByRole('button', { name: 'Close', ...exact }).click();
  expect(place(offline).get('rw')).toBeNull();
  await expect(offline.locator('[data-change-note]')).toHaveCount(0);
  await expect(card(offline, 'a:web')).toHaveAttribute('data-changed', '1');

  // ---- An arrow: a click on its line chooses it, and the details list its single connections.
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  const web = (await card(offline, 'a:web').locator('.card-label').textContent())!;
  const server = (await card(offline, 'a:server').locator('.card-label').textContent())!;
  await onArrow(offline, 'a:web', 'a:server');
  const connection = offline.getByRole('complementary', { name: `Connection ${web} → ${server}`, ...exact });
  await expect(connection).toContainText('Crosses a process boundary');
  await expect(connection).toContainText('Observed in the source');
  await expect(connection.getByRole('list', { name: 'Single connections', ...exact }).getByRole('listitem')).not.toHaveCount(0);
  await expect(offline.locator('.link[data-from="a:web"][data-to="a:server"]')).toHaveAttribute('data-selected', 'true');
  expect([place(offline).get('lf'), place(offline).get('lt')]).toEqual(['a:web', 'a:server']);
  // The address keeps the chosen arrow, and an end of it opens its card.
  await offline.reload();
  await expect(offline.getByRole('complementary', { name: `Connection ${web} → ${server}`, ...exact })).toBeVisible();
  await offline.getByRole('list', { name: 'Ends', ...exact }).getByRole('button', { name: new RegExp('^' + server) }).click();
  await expect(card(offline, 'a:server')).toHaveAttribute('data-selected', 'true');
  expect(place(offline).get('lf')).toBeNull();
  // The list of connections chooses an arrow by keyboard too.
  const row = offline.getByRole('list', { name: 'Connections on this board', ...exact }).locator('li[data-from="a:web"][data-to="a:server"] button');
  await row.focus();
  await offline.keyboard.press('Enter');
  await expect(offline.getByRole('complementary', { name: `Connection ${web} → ${server}`, ...exact })).toBeVisible();
  await expect(row).toHaveAttribute('aria-pressed', 'true');
  await offline.keyboard.press('Escape');
  await expect(offline.getByRole('complementary', { name: `Connection ${web} → ${server}`, ...exact })).toHaveCount(0);

  // ---- The arrow keys move the focus from card to card, one card is in the order of the Tab key, and Enter chooses one.
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  await card(offline, 'a:web').locator('.card-main').click();
  expect(await focused(offline)).toBe('a:web');
  const moves: string[] = [];
  for (const key of ['ArrowRight', 'ArrowDown', 'ArrowLeft', 'ArrowUp']) {
    const before = await focused(offline);
    await offline.keyboard.press(key);
    const after = await focused(offline);
    if (after !== before) moves.push(after);
    await expect(offline.locator('.card-main[tabindex="0"]')).toHaveCount(1);
    await expect(card(offline, after).locator('.card-main')).toHaveAttribute('tabindex', '0');
  }
  expect(moves.length, 'The arrow keys moved the focus to other cards.').toBeGreaterThan(1);
  const reached = await focused(offline);
  await offline.keyboard.press('Enter');
  await expect(card(offline, reached)).toHaveAttribute('data-selected', 'true');
  expect(await focused(offline)).toBe(reached);

  // ---- The context menu of a card: only actions that need no server, by pointer and by keyboard.
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  await card(offline, 'a:web').locator('.card-label').click({ button: 'right' });
  let menu = offline.getByRole('menu', { name: `Actions of ${web}`, ...exact });
  expect(await actions(menu)).toEqual(['Open', 'Show connections', 'Copy the name', 'Focus']);
  await expect(menu.getByRole('menuitem', { name: 'Open', ...exact })).toBeFocused();
  await offline.keyboard.press('ArrowDown');
  await offline.keyboard.press('ArrowDown');
  await expect(menu.getByRole('menuitem', { name: 'Copy the name', ...exact })).toBeFocused();
  await offline.keyboard.press('Enter');
  await expect(menu).toHaveCount(0);
  await expect(offline.getByRole('status')).toHaveText(`Copied “${web}”.`);
  expect(await offline.evaluate(() => navigator.clipboard.readText())).toBe(web);
  // Show connections chooses the card, and its arrows stand out.
  await card(offline, 'a:web').locator('.card-label').click({ button: 'right' });
  await offline.getByRole('menu').getByRole('menuitem', { name: 'Show connections', ...exact }).click();
  await expect(card(offline, 'a:web')).toHaveAttribute('data-selected', 'true');
  await expect(offline.getByRole('complementary', { name: `Details of ${web}`, ...exact }).getByRole('list', { name: 'Uses', ...exact })).toBeVisible();
  await expect(offline.locator('.link[data-near="true"]')).not.toHaveCount(0);
  // Focus brings the card to the middle of the map.
  await card(offline, 'a:server').locator('.card-label').click({ button: 'right' });
  await offline.getByRole('menu').getByRole('menuitem', { name: 'Focus', ...exact }).click();
  const map = (await offline.getByRole('region', { name: 'Map', ...exact }).boundingBox())!;
  const middle = (await card(offline, 'a:server').boundingBox())!;
  expect(Math.abs(middle.x + middle.width / 2 - (map.x + map.width / 2))).toBeLessThan(4);
  expect(Math.abs(middle.y + middle.height / 2 - (map.y + map.height / 2))).toBeLessThan(4);
  await expect(card(offline, 'a:server')).toHaveAttribute('data-selected', 'true');
  expect(await focused(offline)).toBe('a:server');
  // The context-menu key opens the menu of the card with the focus, and Escape gives the focus back.
  await offline.keyboard.press('Shift+F10');
  menu = offline.getByRole('menu', { name: `Actions of ${server}`, ...exact });
  await expect(menu).toBeVisible();
  await offline.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  expect(await focused(offline)).toBe('a:server');
  // Open opens the board of the card.
  await offline.keyboard.press('Shift+F10');
  await offline.getByRole('menu').getByRole('menuitem', { name: 'Open', ...exact }).click();
  await expect(offline.getByRole('navigation', { name: 'Path from the system view', ...exact }).getByRole('button').last()).toHaveText(server);

  // ---- The context menu of an arrow.
  await offline.getByRole('navigation', { name: 'Path from the system view', ...exact }).getByRole('button').first().click();
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  await onArrow(offline, 'a:web', 'a:server', 'right');
  menu = offline.getByRole('menu', { name: `Actions of ${web} → ${server}`, ...exact });
  expect(await actions(menu)).toEqual(['Show connections', 'Copy the name', 'Focus']);
  await menu.getByRole('menuitem', { name: 'Show connections', ...exact }).click();
  await expect(offline.getByRole('complementary', { name: `Connection ${web} → ${server}`, ...exact })).toBeVisible();

  // ---- Nothing left the page, and nothing on it links to a file of the computer or to a source file.
  expect(errors).toEqual([]);
  expect(requests.length).toBeGreaterThan(0);
  expect(requests.filter((url) => url.split('#')[0] !== address), 'The page asks nothing of a network or of another file.').toEqual([]);
  expect(await offline.locator('a, link, img, iframe, object, embed, script[src], [href], [src]').count()).toBe(0);
  const named = await offline.evaluate(() => [...document.querySelectorAll('*')].flatMap((el) => [...el.attributes].map((a) => a.value)).filter((v) => /file:|https?:/.test(v)));
  expect(named).toEqual([]);
  expect(await offline.locator('body').innerText()).not.toMatch(/file:|https?:\/\//);
  await context.close();
});
