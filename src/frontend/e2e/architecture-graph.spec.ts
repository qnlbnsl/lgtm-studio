// Reading a saved Architecture graph: the system view, the way down to a file and its definitions and back, a flow
// across a process boundary, evidence that opens the Files page at its line, a question to the dedicated
// conversation, the place in the address, a refresh after a change, an offline client and a large area.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). The repository `dockside` holds a saved graph from the start, so nothing here needs
// an analysis, and every check ends by counting that none was started unless the person asked for a refresh.
import { expect, type Locator, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, boardOnPhone, closeGraphDetails, graphDetails, openConversation, shot } from './support/architecture-site';

const exact = { exact: true };
const repository = sample.saved.id;
const arch = (page: Page) => page.locator('section.arch');
const card = (page: Page, id: string) => page.locator(`.archb-card[data-id="${id}"]`);
const crumbs = (page: Page) => page.getByRole('navigation', { name: 'Path from the system view', ...exact });
const details = (page: Page, label: string) => page.getByRole('complementary', { name: 'Details of ' + label, ...exact });
const toolbar = (page: Page) => page.locator('.archb-tools');
const place = (page: Page) => new URL('http://page' + new URL(page.url()).hash.slice(1)).searchParams;
const query = (values: Record<string, string>) => new URLSearchParams(values).toString();
const symbol = (path: string, name: string) => `s:${path}#${name}`;

/** The share of the height of the Architecture page that the board has, with its bar and its canvas. */
async function boardShare(page: Page): Promise<number> {
  const [board, whole] = await Promise.all([page.locator('.arch-board').boundingBox(), arch(page).boundingBox()]);
  return board!.height / whole!.height;
}
/**
 * On a phone a tour, a flow and an answer are one line, and a button opens the rest. This opens the rest, as a person
 * would who wants to read the note and the evidence. A tight page folds an answer the same way. A wide window shows the
 * rest, and has no such button.
 */
async function unfold(player: Locator): Promise<void> {
  const more = player.getByRole('button', { name: 'Details of the step', ...exact });
  if (await more.count() && await more.getAttribute('aria-expanded') === 'false') await more.click();
}
type Box = { x: number; y: number; width: number; height: number };
const apart = (a: Box, b: Box) => a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y;
/**
 * The floating chat button of the website covers no control: not the zoom in the corner of the map, and not the question
 * field while the Architecture conversation is open.
 */
async function expectChatButtonClear(page: Page): Promise<void> {
  const button = await page.locator('.studio-launch').boundingBox();
  expect(button, 'The floating chat button is shown.').not.toBeNull();
  const zoom = page.getByRole('group', { name: 'Zoom', ...exact });
  const controls: Record<string, Locator> = { 'zoom out': zoom.getByRole('button', { name: 'Zoom out', ...exact }), fit: zoom.getByRole('button', { name: 'Fit', ...exact }) };
  const form = page.getByRole('form', { name: 'Ask the Architecture agent', ...exact });
  if (await form.count()) Object.assign(controls, { field: form.getByRole('textbox', { name: 'Question', ...exact }), ask: form.getByRole('button', { name: 'Ask', ...exact }) });
  for (const [name, control] of Object.entries(controls)) {
    const box = await control.boundingBox();
    expect(box, name).not.toBeNull();
    expect(apart(button!, box!), `The floating chat button does not cover the ${name} control.`).toBe(true);
    // The controls of the question keep a size that a finger can press.
    if (name === 'field' || name === 'ask') expect(box!.width, name).toBeGreaterThanOrEqual(24);
  }
}

/** Opens the board inside a card with the small arrow of the card. */
const open = (page: Page, id: string) => card(page, id).locator('.archb-card-open').click();
/** Shows the details of a card. */
const select = (page: Page, id: string) => card(page, id).locator('.archb-card-main').click();

test('a saved graph opens on its system view from the cache, without any job', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(arch(page)).toHaveAttribute('data-phase', 'graph');
  await expect(arch(page).getByRole('heading', { name: 'Dockside', level: 2 })).toBeVisible();
  // The three processes and the shared parts are cards of the system.
  const inside = page.getByRole('group', { name: 'Inside Dockside', ...exact });
  await expect(inside.locator('.archb-card')).toHaveCount(9);
  for (const id of ['a:web', 'a:server', 'a:worker', 'a:store', 'a:contract', 'a:adapters']) await expect(card(page, id)).toBeVisible();
  await expect(card(page, 'a:web').locator('.archb-card-process')).toHaveText('Website');
  await expect(card(page, 'a:worker').locator('.archb-card-process')).toHaveText('Import worker');
  await expect(card(page, 'a:legacy').locator('.archb-card-status')).toHaveText('Legacy');
  // The stores and the outside services stand beside the system as what its parts use.
  const used = page.getByRole('group', { name: 'Outside, used by Dockside', ...exact });
  await expect(used.locator('.archb-card')).toHaveCount(8);
  await expect(card(page, 't:import_jobs')).toHaveAttribute('data-group', 'uses');
  // The website reaches the server across a process boundary, and the scan observed it.
  const request = page.locator('.archb-link[data-from="a:web"][data-to="a:server"]');
  await expect(request).toHaveAttribute('data-crosses', 'true');
  await expect(request).toHaveAttribute('data-basis', 'observed');
  // The agent stated the connection from the server to the worker. The line says so.
  await expect(page.locator('.archb-link[data-from="a:server"][data-to="a:worker"]')).toHaveAttribute('data-basis', 'inferred');
  // A wide window explains the line styles under the board. A phone has no room for the legend.
  if (info.project.name !== 'phone') await expect(page.getByRole('group', { name: 'Line styles', ...exact })).toContainText('Crosses a process boundary');
  // The path folds the summary and the commit. Its button opens them.
  await expect(arch(page)).not.toContainText('The checkout has not changed since.');
  await expect(await graphDetails(page)).toContainText('The agent reviewed the boundaries. The checkout has not changed since.');
  await page.keyboard.press('Escape');
  await expectChatButtonClear(page);
  await shot(page, info, 'system-view');

  // The page read the saved state, the lists of the graph and one board. It started nothing.
  expect([...site.calls()].sort()).toEqual(['GetArchitectureBoard', 'GetArchitectureGraph', 'WatchArchitecture']);
  expect(site.control.jobs()).toEqual([]);
  // Another page and back: the saved graph is shown again, and no job starts.
  await page.goto(site.other(repository, 'board'));
  await expect(arch(page)).toHaveCount(0);
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  // A reload reads the saved graph again.
  await page.reload();
  await expect(card(page, 'a:web')).toBeVisible();
  await page.waitForTimeout(300);
  expect(new Set(site.calls())).toEqual(new Set(['WatchArchitecture', 'GetArchitectureGraph', 'GetArchitectureBoard']));
  expect(site.control.jobs()).toEqual([]);
});

test('the board goes down to a file and its definitions, and back by the breadcrumbs', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await open(page, 'a:web');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await expect(card(page, 'a:web.api')).toBeVisible();
  expect(place(page).get('at')).toBe('a:web');
  // An area with many files shows folders.
  await open(page, 'a:web.ui');
  await expect(card(page, 'd:web/src/ui/forms')).toContainText('8 files');
  await crumbs(page).getByRole('button', { name: 'Website', ...exact }).click();

  await open(page, 'a:web.api');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website', 'Calls to the server']);
  // The server is one card beside this board, however deep its addresses lie.
  await expect(card(page, 'a:server')).toHaveAttribute('data-group', 'uses');
  await expect(page.locator('.archb-link[data-from="f:web/src/api/imports.ts"][data-to="a:server"]')).toHaveAttribute('data-crosses', 'true');
  await shot(page, info, 'drilled-view');

  await open(page, 'f:web/src/api/imports.ts');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website', 'Calls to the server', 'Import requests']);
  const approve = symbol('web/src/api/imports.ts', 'approveImport');
  await expect(page.getByRole('group', { name: 'Inside Import requests', ...exact }).locator('.archb-card')).toHaveCount(5);
  await expect(card(page, approve)).toBeVisible();
  // A definition holds no cards, so it has no arrow to open.
  await expect(card(page, approve).locator('.archb-card-open')).toHaveCount(0);

  // The details of the definition name its file and line as evidence.
  await select(page, approve);
  const panel = details(page, 'approveImport');
  await expect(panel).toBeVisible();
  await expect(panel).toContainText('Symbol: function');
  await expect(panel.getByRole('button', { name: /^Open web\/src\/api\/imports\.ts.*48/ }).first()).toBeVisible();
  await expect(panel).toContainText('Where approveImport is defined.');
  await expect(panel).toContainText('Approve an import');
  expect(place(page).get('item')).toBe(approve);
  await shot(page, info, 'item-panel-evidence');
  await panel.getByRole('button', { name: 'Close details', ...exact }).click();
  await expect(panel).toHaveCount(0);

  // Back by the breadcrumbs, and then by Up.
  await crumbs(page).getByRole('button', { name: 'Website', ...exact }).click();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await expect(card(page, 'a:web.imports')).toBeVisible();
  await page.getByRole('button', { name: 'Up to Dockside', ...exact }).click();
  await expect(card(page, 'a:server')).toHaveAttribute('data-group', 'inside');
  expect(place(page).get('at')).toBeNull();
  await expect(page.getByRole('button', { name: 'Up', ...exact })).toBeDisabled();
  expect(site.control.jobs()).toEqual([]);
});

test('the keyboard alone moves over the cards, opens them, shows details and goes back', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const focused = () => page.evaluate(() => (document.activeElement as HTMLElement | null)?.dataset.card ?? '');
  // The Tab key reaches one card of the board from the bar above it.
  await page.getByRole('button', { name: 'Fit', ...exact }).focus();
  await page.keyboard.press('Tab');
  expect(await focused()).toBe('a:web');
  // The arrow keys move between the cards, and Home returns to the first card.
  await page.keyboard.press('ArrowRight');
  const second = await focused();
  expect(second).not.toBe('a:web');
  expect(second).not.toBe('');
  await page.keyboard.press('ArrowDown');
  expect(await focused()).not.toBe('');
  await page.keyboard.press('Home');
  expect(await focused()).toBe('a:web');

  // Enter opens a card that holds other cards.
  await page.keyboard.press('Enter');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await expect(card(page, 'a:web.imports')).toBeVisible();
  await page.getByRole('button', { name: 'Fit', ...exact }).focus();
  await page.keyboard.press('Tab');
  const first = await focused();
  expect(first.startsWith('a:web.') || first.startsWith('f:web/')).toBe(true);
  // Space shows the details, and Escape closes them and then goes up.
  await page.keyboard.press('Space');
  await expect(page.locator('.archb-panel[data-item]')).toHaveAttribute('data-item', first);
  expect(place(page).get('item')).toBe(first);
  await page.locator(`.archb-card-main[data-card="${first}"]`).focus();
  await page.keyboard.press('Escape');
  await expect(page.locator('.archb-panel')).toHaveCount(0);
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await page.keyboard.press('Escape');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside']);
  await expect(card(page, 'a:server')).toBeVisible();

  // The slash key reaches the search, and Enter on a result goes to its board.
  await page.locator('.archb-card-main[tabindex="0"]').focus();
  await page.keyboard.press('/');
  await expect(page.getByRole('combobox', { name: 'Search the map', ...exact })).toBeFocused();
  await page.keyboard.type('handleApprove');
  await expect(page.getByRole('listbox', { name: 'Search results', ...exact }).getByRole('option').first()).toContainText('handleApprove');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(crumbs(page).getByRole('listitem').last()).toHaveText('Import handlers');
  await expect(details(page, 'handleApprove')).toBeVisible();

  // The question field of the conversation takes a question from the keyboard.
  await (await openConversation(page)).getByRole('textbox', { name: 'Question', ...exact }).focus();
  await page.keyboard.type('What calls this?');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('complementary', { name: 'Architecture conversation', ...exact })).toBeVisible();
  expect(site.calls().filter((method) => method === 'AskArchitecture')).toHaveLength(1);
  expect(site.control.jobs()).toEqual([]);
});

test('F fits the board, P shows and hides the details, and the Back of the browser returns to the board before', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const zoom = page.locator('.archb-zoom .num');
  // A phone opens at a readable zoom, so the zoom of Fit comes from its button.
  await page.getByRole('button', { name: 'Fit', ...exact }).click();
  const fit = (await zoom.textContent())!;
  await page.getByRole('button', { name: 'Fit', ...exact }).focus();
  await page.keyboard.press('Tab');
  await page.keyboard.press('+');
  await page.keyboard.press('+');
  await expect(zoom).not.toHaveText(fit);
  await page.keyboard.press('f');
  await expect(zoom).toHaveText(fit);

  // P shows the details of the card with the focus, and P again hides them.
  await page.keyboard.press('p');
  await expect(page.locator('.archb-panel[data-item]')).toHaveAttribute('data-item', 'a:web');
  await page.locator('.archb-card-main[data-card="a:web"]').focus();
  await page.keyboard.press('p');
  await expect(page.locator('.archb-panel')).toHaveCount(0);

  // Each board that the person opens is a step of the history. Selecting a card is not.
  await page.keyboard.press('Enter');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await card(page, 'a:web.imports').locator('.archb-card-main').dblclick();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website', 'Import review']);
  await page.goBack();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  await page.goBack();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside']);
  await expect(card(page, 'a:server')).toBeVisible();
  await page.goForward();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
  expect(site.control.jobs()).toEqual([]);
});

test('the arrow keys step a flow and Escape ends it while nothing has the focus, and the board keeps its own arrow keys', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Flows', ...exact }).click();
  await page.getByRole('complementary', { name: 'Flows', ...exact }).getByRole('button', { name: /^Approve an import/ }).click();
  const player = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await expect(player).toContainText('Step 1 of 10');
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await page.keyboard.press('ArrowRight');
  await expect(player).toContainText('Step 2 of 10');
  await page.keyboard.press('ArrowRight');
  await expect(player).toContainText('Step 3 of 10');
  await page.keyboard.press('ArrowLeft');
  await expect(player).toContainText('Step 2 of 10');
  // On the board, the arrow keys move between the cards and leave the flow at its step.
  const first = page.locator('.archb-card-main[tabindex="0"]');
  await first.focus();
  await page.keyboard.press('ArrowDown');
  await expect(player).toContainText('Step 2 of 10');
  await page.evaluate(() => (document.activeElement as HTMLElement | null)?.blur());
  await page.keyboard.press('Escape');
  await expect(player).toHaveCount(0);
});

test('a flow is played step by step across a process boundary, and its evidence opens the Files page at the line', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Flows', ...exact }).click();
  const list = page.getByRole('complementary', { name: 'Flows', ...exact });
  await expect(list.locator('.arch-row-title')).toContainText(['Approve an import', 'Apply an approved import', 'Upload a supplier file', 'Sign in']);
  await list.getByRole('button', { name: /^Approve an import/ }).click();

  const phone = info.project.name === 'phone';
  const player = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await expect(player).toBeVisible();
  await expect(player).toContainText('Step 1 of 10');
  if (phone) {
    // A phone has no room for a list and the board, so the list closes, and the player is one line above the board.
    await expect(list).toHaveCount(0);
    await expect(player.getByRole('heading', { level: 3 })).toHaveText('Import review screen');
    expect((await player.boundingBox())!.height).toBeLessThanOrEqual(56);
    expect(await boardShare(page)).toBeGreaterThanOrEqual(0.6);
    await shot(page, info, 'flow-one-line');
  } else {
    // A wide window keeps the list beside the board, so the person sees the steps being marked while the list is open.
    await expect(list).toBeVisible();
    const [listBox, boardBox] = await Promise.all([list.boundingBox(), page.locator('.archb-shell-board').boundingBox()]);
    expect(listBox!.x + listBox!.width).toBeLessThanOrEqual(boardBox!.x + 1);
    expect(boardBox!.width).toBeGreaterThanOrEqual(600);
    // The player is a few short rows, and the board keeps most of the height of the page.
    expect(await boardShare(page)).toBeGreaterThanOrEqual(0.6);
  }
  await unfold(player);
  await expect(player).toContainText('The flow starts here.');
  const steps = player.getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button');
  await expect(steps).toHaveCount(10);
  await expect(steps.nth(0)).toHaveAttribute('aria-current', 'step');
  // The board went to the board of the first step and marks it.
  await expect(card(page, 'f:web/src/screens/import-review.tsx')).toHaveAttribute('data-mark', 'current');
  expect(place(page).get('flow')).toBe('approve-import');

  // The second step is a call inside the website.
  await player.getByRole('button', { name: 'Next step', ...exact }).click();
  await expect(player).toContainText('Step 2 of 10');
  await expect(player).toContainText('Reached by a function call. The scan observed this connection in the source.');
  await expect(player.locator('.arch-cross')).toHaveCount(0);
  // The third step crosses from the website into the server. The arrow keys step as well.
  await steps.nth(1).focus();
  await page.keyboard.press('ArrowRight');
  await expect(player).toContainText('Step 3 of 10');
  await expect(player.locator('.arch-cross')).toHaveText(/This step crosses a process boundary, from Website to Server\./);
  await expect(player).toContainText('Reached by a web request. The scan observed this connection in the source.');
  await expect(steps.nth(2)).toHaveAttribute('aria-current', 'step');
  await expect(steps.nth(2)).toHaveClass(/cross/);
  await expect(player.getByRole('heading', { level: 3 })).toContainText('POST /api/imports/{id}/approve');
  await expect(player.locator('.tag')).toHaveText('Server');
  if (!phone) expect(await boardShare(page)).toBeGreaterThanOrEqual(0.6);
  await expect(card(page, 'e:POST /api/imports/{id}/approve')).toHaveAttribute('data-mark', 'current');
  expect(place(page).get('step')).toBe('3');
  // The board keeps the current step in sight.
  await expect(card(page, 'e:POST /api/imports/{id}/approve')).toBeInViewport();
  await shot(page, info, 'flow-process-crossing');

  // A reload keeps the flow and its step.
  await page.reload();
  const again = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await expect(again).toContainText('Step 3 of 10');
  await expect(card(page, 'e:POST /api/imports/{id}/approve')).toHaveAttribute('data-mark', 'current');

  // The evidence of the step is the line of the website that sends the request.
  await unfold(again);
  const from = new URL(page.url()).hash.slice(1);
  const evidence = again.getByRole('list', { name: 'Evidence in the source', ...exact }).getByRole('button', { name: 'web/src/api/imports.ts:50', ...exact });
  await evidence.click();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
  // The link names the file, the line and the place on the Architecture page to return to.
  expect(Object.fromEntries(place(page))).toEqual({ checkout: 'f:folder-dockside', f: 'web/src/api/imports.ts', line: '50', back: from });
  const editor = page.locator('.cm-editor');
  await expect(editor).toHaveClass(/cm-linked-line/);
  await expect(editor.locator('.cm-activeLine')).toContainText("return request('POST', '/api/imports/{id}/approve');");
  await expect(editor.locator('.cm-activeLine')).toBeInViewport();
  await shot(page, info, 'files-at-line');

  // The Files page offers the way back.
  const back = page.getByRole('link', { name: 'Back to Architecture', ...exact });
  await expect(back).toBeVisible();
  await shot(page, info, 'files-way-back');
  await back.click();
  // It returns to the same flow at the same step, on the same board.
  expect(new URL(page.url()).hash.slice(1)).toBe(from);
  await expect(page.getByRole('region', { name: 'Flow: Approve an import', ...exact })).toContainText('Step 3 of 10');
  await expect(card(page, 'e:POST /api/imports/{id}/approve')).toHaveAttribute('data-mark', 'current');
  // The Back of the browser still leads to the file.
  await page.goBack();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
  await page.goForward();
  await expect(page.getByRole('region', { name: 'Flow: Approve an import', ...exact })).toContainText('Step 3 of 10');
  // The last step returns to the website, which is the second crossing of this flow.
  await unfold(page.getByRole('region', { name: 'Flow: Approve an import', ...exact }));
  await page.getByRole('region', { name: 'Flow: Approve an import', ...exact }).getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button').nth(9).click();
  await expect(page.getByRole('region', { name: 'Flow: Approve an import', ...exact }).locator('.arch-cross')).toHaveText(/crosses a process boundary into Website\./);
  // Closing the player leaves the board where the flow put it.
  await page.getByRole('region', { name: 'Flow: Approve an import', ...exact }).getByRole('button', { name: 'Close and stay here', ...exact }).click();
  await expect(page.locator('.arch-guide')).toHaveCount(0);
  expect(place(page).get('flow')).toBeNull();
  expect(site.control.jobs()).toEqual([]);
});

test('a definition in the details opens the Files page at its line', async ({ page, site }) => {
  const approve = symbol('server/imports/approve.go', 'Approve');
  await page.goto(site.page(repository, query({ at: 'f:server/imports/approve.go', item: approve })));
  const panel = details(page, 'Approve');
  await expect(panel).toBeVisible();
  await panel.getByRole('button', { name: 'Open source', ...exact }).click();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
  expect(Object.fromEntries(place(page))).toEqual({
    checkout: 'f:folder-dockside', f: 'server/imports/approve.go', line: '21',
    back: `/r/${repository}/design/architecture?` + query({ at: 'f:server/imports/approve.go', item: approve }),
  });
  await expect(page.getByRole('link', { name: 'Back to Architecture', ...exact })).toBeVisible();
  await expect(page.locator('.cm-editor')).toHaveClass(/cm-linked-line/);
  await expect(page.locator('.cm-editor .cm-activeLine')).toContainText('func Approve() {');
  // A link without a line still opens the file, and marks nothing.
  await page.goto(site.other(repository, 'files?' + query({ checkout: 'f:folder-dockside', f: 'server/imports/approve.go' })));
  await expect(page.locator('.cm-editor .cm-content')).toContainText('func Approve() {');
  await expect(page.locator('.cm-editor')).not.toHaveClass(/cm-linked-line/);
  // A file that was not opened from the Architecture page offers no way back to it.
  await expect(page.getByRole('link', { name: 'Back to Architecture', ...exact })).toHaveCount(0);
  // An address that names another place as the way back offers none either.
  await page.goto(site.other(repository, 'files?' + query({ checkout: 'f:folder-dockside', f: 'server/imports/approve.go', back: '/home' })));
  await expect(page.locator('.cm-editor .cm-content')).toContainText('func Approve() {');
  await expect(page.getByRole('link', { name: 'Back to Architecture', ...exact })).toHaveCount(0);
});

test('an answer has a short title and offers questions to ask next, and choosing one asks it', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const form = await openConversation(page);
  await form.getByRole('textbox', { name: 'Question', ...exact }).fill('What happens after I approve an import?');
  await form.getByRole('button', { name: 'Ask', ...exact }).click();
  const chat = page.getByRole('complementary', { name: 'Architecture conversation', ...exact });
  await expect(chat).toContainText('What happens after I approve an import?');
  site.control.advance();
  await boardOnPhone(page, info);
  const answer = page.getByRole('region', { name: 'Answer of the agent', ...exact });
  await expect(answer).toContainText('Import review screen');
  await unfold(answer);
  await expect(answer).toContainText('Approving an import');
  const next = answer.getByRole('list', { name: 'Questions to ask next', ...exact }).getByRole('button');
  await expect(next).toHaveText(['What happens when the worker fails?', 'Where is the approval stored?', 'Who may approve an import?']);
  await shot(page, info, 'answer-follow-ups');

  // The answer opens at once on its own board: one card for each item, across the website, the server and the worker, numbered in order.
  await expect(answer.getByRole('button', { name: 'Show on the map', ...exact })).toHaveAttribute('aria-pressed', 'true');
  expect(place(page).get('one')).toBe('1');
  const items = [...new Set(site.control.state(repository).answers[0]!.items.map((one) => one.itemId))];
  expect(items.length).toBeGreaterThanOrEqual(10);
  await expect(page.locator('.archb-card')).toHaveCount(items.length);
  await expect(card(page, items[0]!)).toHaveAttribute('data-mark', 'current');
  await expect(card(page, items.at(-1)!).locator('.archb-mark')).toHaveText(String(items.length));
  expect(await page.locator('.archb-link').count()).toBeGreaterThanOrEqual(items.length / 2);
  await shot(page, info, 'answer-board');
  await unfold(answer);
  await answer.getByRole('button', { name: 'Show on the map', ...exact }).click();
  await expect(page.locator('.archb-card')).not.toHaveCount(items.length);

  // The whole answer is headed by its title and offers the same questions. A phone hid the conversation above.
  if (info.project.name !== 'phone') await chat.getByRole('button', { name: 'Hide the Architecture conversation', ...exact }).click();
  await answer.getByRole('button', { name: 'Show the whole answer', ...exact }).click();
  const whole = page.getByRole('complementary', { name: 'The whole answer', ...exact });
  await expect(whole.getByRole('heading', { name: 'Approving an import', ...exact })).toBeVisible();
  await expect(whole.getByRole('list', { name: 'Questions to ask next', ...exact }).getByRole('button')).toHaveCount(3);

  // Choosing a question asks it in the dedicated conversation, and its answer becomes the newest.
  await whole.getByRole('button', { name: 'Where is the approval stored?', ...exact }).click();
  await expect(chat).toContainText('Where is the approval stored?');
  await expect.poll(() => site.control.state(repository).answers.length).toBe(1);
  site.control.advance();
  await expect.poll(() => site.control.state(repository).answers.length).toBe(2);
  await boardOnPhone(page, info);
  await expect(answer).toContainText('Import review');
  await unfold(answer);
  const pick = answer.getByRole('combobox', { name: 'Answer to show', ...exact });
  await expect(pick.locator('option:checked')).not.toContainText('Approving an import');
  await expect(pick.locator('option').nth(1)).toHaveText('Answer 2 · Approving an import');
});

test('a question opens the dedicated conversation beside the graph, and the answer is marked on the board', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  // The chat button of the rail opens the conversation. On a wide window it takes the column of the repository agent.
  const form = await openConversation(page);
  const field = form.getByRole('textbox', { name: 'Question', ...exact });
  await field.fill('What happens after I approve an import?');
  await form.getByRole('button', { name: 'Ask', ...exact }).click();

  // The conversation opens beside the board with the question in it. The board stays.
  const chat = page.getByRole('complementary', { name: 'Architecture conversation', ...exact });
  await expect(chat).toBeVisible();
  await expect(chat).toContainText('What happens after I approve an import?');
  // Only the question field of this conversation sends the selected graph and its item references. The conversation has
  // no other message field.
  await expect(chat.getByRole('textbox')).toHaveCount(1);
  await expect(field).toHaveValue('');
  expect(place(page).get('ask')).toBe('1');
  expect(site.control.state(repository).answers).toHaveLength(0);

  // The agent answers. The page draws the answer at once: a walkthrough in order, with its first item current.
  site.control.advance();
  const phone = info.project.name === 'phone';
  const answer = page.getByRole('region', { name: 'Answer of the agent', ...exact });
  await expect(answer).toBeVisible();
  await expect(answer).toContainText('Import review screen');
  // The answer is a card over the foot of the map. Beside the conversation the map is tight, so the card is one line, and
  // a phone shows it as one line too. The conversation covers the board of a phone until the person closes it.
  expect((await answer.boundingBox())!.height).toBeLessThanOrEqual(56);
  if (!phone) expect(await boardShare(page)).toBeGreaterThanOrEqual(0.6);
  // The floating chat button stays clear of the question field while the conversation is open.
  await expectChatButtonClear(page);
  await expect(chat).toContainText('Import review screen');
  await boardOnPhone(page, info);
  await unfold(answer);
  if (!phone) await expect(answer).toContainText('Approving an import starts in the website');
  const items = answer.getByRole('list', { name: 'Items of the answer', ...exact }).getByRole('button');
  await expect(items.first()).toHaveAttribute('aria-current', 'step');
  expect(await items.count()).toBeGreaterThan(8);
  await expect(answer).toContainText(/Item 1 of \d+/);
  await expect(card(page, 'f:web/src/screens/import-review.tsx')).toHaveAttribute('data-mark', 'current');
  await expect(card(page, 'f:web/src/screens/import-review.tsx')).toBeInViewport();
  await shot(page, info, 'answer-highlight');

  // The walkthrough steps across the process boundary into the server.
  await answer.getByRole('button', { name: 'Next step', ...exact }).click();
  await answer.getByRole('button', { name: 'Next step', ...exact }).click();
  await expect(answer).toContainText(/Item 3 of \d+/);
  await expect(card(page, 'e:POST /api/imports/{id}/approve')).toHaveAttribute('data-mark', 'current');
  await expect(card(page, 'e:POST /api/imports/{id}/approve').locator('.archb-card-process')).toHaveText('Server');
  await expect(answer.getByRole('heading', { level: 3 })).toContainText('POST /api/imports/{id}/approve');

  // The conversation is the dedicated one of this repository, and the ordinary list of chats does not hold it.
  const listed = await page.evaluate(async ({ server, repositoryId }) => {
    const ask = async (body: object) => (await (await fetch(server + '/lgtm.v1.ChatService/ListChats', {
      method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
    })).json() as { chats?: { id: string }[] }).chats ?? [];
    return { ordinary: await ask({ scope: 'CHAT_SCOPE_GLOBAL' }), dedicated: await ask({ scope: 'CHAT_SCOPE_GLOBAL', architectureRepositoryId: repositoryId }) };
  }, { server: site.server, repositoryId: repository });
  expect(listed.ordinary).toEqual([]);
  expect(listed.dedicated.map((one) => one.id)).toEqual(['architecture-chat-' + repository]);
  // Hiding the conversation keeps the answer on the board. A phone hid it above, to reach the board.
  if (!phone) await chat.getByRole('button', { name: 'Hide the Architecture conversation', ...exact }).click();
  await expect(chat).toHaveCount(0);
  await expect(answer).toBeVisible();
  await expectChatButtonClear(page);

  // The whole answer opens beside the board with its text and every item. It takes no height from the board.
  const before = (await page.locator('.arch-board').boundingBox())!.height;
  await answer.getByRole('button', { name: 'Show the whole answer', ...exact }).click();
  const whole = page.getByRole('complementary', { name: 'The whole answer', ...exact });
  await expect(whole).toBeVisible();
  await expect(whole).toContainText('Approving an import starts in the website');
  const all = whole.getByRole('list', { name: 'Every item of the answer', ...exact }).getByRole('listitem');
  expect(await all.count()).toBe(await items.count());
  await expect(all.nth(2)).toContainText('The request arrives at this address of the server.');
  expect(place(page).get('list')).toBe('answer');
  expect((await page.locator('.arch-board').boundingBox())!.height).toBeGreaterThanOrEqual(before - 1);
  if (!phone) {
    const [wholeBox, boardBox] = await Promise.all([whole.boundingBox(), page.locator('.archb-shell-board').boundingBox()]);
    expect(wholeBox!.x + wholeBox!.width).toBeLessThanOrEqual(boardBox!.x + 1);
    expect(await boardShare(page)).toBeGreaterThanOrEqual(0.6);
    // An item of the whole answer steps the walkthrough, and the board follows.
    await all.nth(0).getByRole('button').click();
    await expect(answer).toContainText(/Item 1 of \d+/);
    await expect(card(page, 'f:web/src/screens/import-review.tsx')).toHaveAttribute('data-mark', 'current');
  }
  await shot(page, info, 'answer-whole');
  await whole.getByRole('button', { name: 'Close the whole answer', ...exact }).click();
  await expect(whole).toHaveCount(0);
  await expect(answer).toBeVisible();
  expect(site.calls().filter((method) => method === 'AskArchitecture')).toHaveLength(1);
  expect(site.control.jobs()).toEqual([]);
});

test('the details and the corrections say when they were written before the item changed what it offers', async ({ page, site }) => {
  await page.goto(site.page(repository, query({ at: 'a:server.http', item: 'f:server/http/imports.go' })));
  const panel = details(page, 'Import handlers');
  await expect(panel.getByRole('note')).toHaveText('This description was written before the exports or the routes of the item changed.');
  // A rename written before the change stays applied, and the details and the Corrections list ask for a look at it.
  await page.evaluate(async ({ server, repositoryId }) => {
    const reply = await fetch(server + '/lgtm.v1.ArchitectureService/SaveArchitectureCorrection', {
      method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json', 'Lgtm-Request-Key': crypto.randomUUID() },
      body: JSON.stringify({ repositoryId, correction: { kind: 'ARCHITECTURE_CORRECTION_KIND_RENAME', itemId: 'f:server/http/imports.go', text: 'Import answers' } }),
    });
    if (!reply.ok) throw new Error(await reply.text());
  }, { server: site.server, repositoryId: repository });
  await page.goto(site.page(repository, query({ at: 'a:server.http', item: 'f:server/http/imports.go', list: 'corrections' })));
  await page.reload();
  const renamed = details(page, 'Import answers');
  await expect(renamed).toContainText('Written before the exports or the routes of this item changed.');
  // The person's own name never goes out of date, so the details no longer carry the note about the description.
  await expect(renamed.getByRole('note')).toHaveCount(0);
  await expect(page.getByRole('complementary', { name: 'Corrections', ...exact })).toContainText('Applied, and written before the exports or the routes of its item changed.');
  // A description that matches its item carries no such note.
  await page.goto(site.page(repository, query({ at: 'a:server.http', item: 'f:server/http/products.go' })));
  await expect(details(page, 'Product handlers')).toBeVisible();
  await expect(details(page, 'Product handlers').getByRole('note')).toHaveCount(0);
});

test('the place is kept in the address, so a reload returns to the same board and the same details', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await open(page, 'a:server');
  await open(page, 'a:server.imports');
  await select(page, 'f:server/imports/approve.go');
  await expect(details(page, 'Approval')).toBeVisible();
  expect(Object.fromEntries(place(page))).toEqual({ at: 'a:server.imports', item: 'f:server/imports/approve.go' });
  await page.reload();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Server', 'Import rules']);
  await expect(details(page, 'Approval')).toBeVisible();
  await expect(card(page, 'f:server/imports/approve.go')).toHaveClass(/selected/);
  // The address alone opens the same place in a new window.
  const other = await page.context().newPage();
  await other.goto(page.url());
  await expect(crumbs(other).getByRole('listitem')).toHaveText(['Dockside', 'Server', 'Import rules']);
  await expect(details(other, 'Approval')).toBeVisible();
  await other.close();
  expect(site.control.jobs()).toEqual([]);
});

test('a change in the checkout shows the stale strip, and a refresh keeps the graph readable and then lists the changes', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const before = site.control.state(repository).graph!.id;
  const changed = ['server/imports/approve.go', 'web/src/api/imports.ts', 'docs/imports.md'];
  site.control.stale(repository, changed);

  // The path says the graph is out of date. Its details say how far the checkout moved, and name the files on request.
  // It starts nothing.
  await expect(page.locator('.archb-bar')).toContainText('Out of date');
  await graphDetails(page);
  const strip = page.locator('.arch-fresh');
  await expect(strip).toHaveClass(/stale/);
  await expect(strip).toContainText(/The checkout is now at [0-9a-f]{8}, and 3 files have changed\./);
  await strip.getByRole('button', { name: 'Which files', ...exact }).click();
  await expect(strip.locator('.arch-paths li')).toHaveText(changed);
  await shot(page, info, 'stale-strip');
  expect(site.control.jobs()).toEqual([]);

  // Refresh asks first: it says what it reads and what it costs.
  await strip.getByRole('button', { name: 'Refresh', ...exact }).click();
  const form = page.getByRole('form', { name: 'Refresh the graph', ...exact });
  await expect(form).toContainText('A refresh reads only the files that changed, on Workbench.');
  await expect(form).toContainText('No agent, no tokens');
  expect(site.control.jobs()).toEqual([]);
  await form.getByRole('button', { name: 'Start the refresh', ...exact }).click();

  // The job runs in one line above the graph, and the old graph stays readable.
  const job = page.getByRole('status', { name: 'Refreshing the graph', ...exact });
  await expect(job).toContainText('Refreshing.');
  expect(site.control.jobs()).toHaveLength(1);
  expect(site.control.jobs()[0]).toMatchObject({ refresh: true, useAgent: false, repositoryId: repository });
  site.control.advance(2);
  await expect(job).toContainText(/files reused/);
  await open(page, 'a:server');
  await expect(card(page, 'a:server.imports')).toBeVisible();
  expect(site.control.state(repository).graph!.id).toBe(before);

  // The new graph takes its place, and the list of recent changes names the files.
  site.control.advance(20);
  await expect(job).toHaveCount(0);
  await expect(page.locator('.archb-bar')).not.toContainText('Out of date');
  await graphDetails(page);
  await expect(strip).not.toHaveClass(/stale/);
  await expect(strip).toContainText('The checkout has not changed since.');
  expect(site.control.state(repository).graph!.id).not.toBe(before);
  await expect(card(page, 'a:server.imports').locator('.archb-card-flag.changed')).toHaveText('1');
  await closeGraphDetails(page);
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Recent changes/ }).click();
  const list = page.getByRole('complementary', { name: 'Recent changes', ...exact });
  await expect(list.locator('.arch-row-title')).toHaveText(changed);
  expect(site.control.jobs()).toHaveLength(1);
});

test('an offline client leaves the graph readable, and offers no refresh', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  site.control.set({ clientOffline: true });
  await expect(page.locator('.archb-bar')).toContainText('Client offline');
  await graphDetails(page);
  const strip = page.locator('.arch-fresh');
  await expect(strip).toHaveClass(/offline/);
  await expect(strip).toContainText('Workbench is offline, so the page cannot compare the checkout. The graph stays readable.');
  // Boards, details and flows are read from the server, so they still open.
  await open(page, 'a:worker');
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Import worker']);
  await select(page, 'f:worker/loop.go');
  await expect(details(page, 'Job loop')).toBeVisible();
  await shot(page, info, 'offline-client');
  // A reload while the client is offline shows the graph again.
  await page.reload();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Import worker']);
  await graphDetails(page);
  await expect(page.locator('.arch-fresh')).toHaveClass(/offline/);
  // The refresh says why it cannot start.
  await page.locator('.arch-fresh').getByRole('button', { name: 'Refresh', ...exact }).click();
  const form = page.getByRole('form', { name: 'Refresh the graph', ...exact });
  await expect(form).toContainText('Workbench is offline. Connect that client to refresh.');
  await expect(form.getByRole('button', { name: 'Start the refresh', ...exact })).toBeDisabled();
  expect(site.control.jobs()).toEqual([]);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');
});

test('a question while the client is offline is refused with the name of the client, and the graph stays readable', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  site.control.set({ clientOffline: true });
  await expect(page.locator('.archb-bar')).toContainText('Client offline');
  const form = await openConversation(page);
  const field = form.getByRole('textbox', { name: 'Question', ...exact });
  await field.fill('What happens after I approve an import?');
  await form.getByRole('button', { name: 'Ask', ...exact }).click();
  await expect(form.getByRole('alert')).toHaveText('The client Workbench is offline, so the Architecture agent cannot answer.');
  // The question stays in the field, no answer arrives, and the board still opens.
  await expect(field).toHaveValue('What happens after I approve an import?');
  site.control.advance();
  expect(site.control.state(repository).answers).toHaveLength(0);
  // Beside the conversation the board still opens. A phone shows the conversation over the board.
  if (info.project.name !== 'phone') {
    await open(page, 'a:worker');
    await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Import worker']);
  }
  await shot(page, info, 'offline-question');
  // Once the client is online again, the same question is answered.
  site.control.set({ clientOffline: false });
  await form.getByRole('button', { name: 'Ask', ...exact }).click();
  await expect(form.getByRole('alert')).toHaveCount(0);
  await expect.poll(() => site.calls().filter((call) => call === 'AskArchitecture').length).toBe(2);
  site.control.advance();
  await expect.poll(() => site.control.state(repository).answers.length).toBe(1);
  await expect(page.getByRole('region', { name: 'Answer of the agent', ...exact })).toBeVisible();
});

test('a large area stays bounded: its cards come in pages, and its many users are counted', async ({ page, site }, info) => {
  await page.goto(site.page(repository, query({ at: 'd:adapters/formats' })));
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Supplier file adapters', 'formats']);
  const inside = page.locator('.archb-card.inside');
  const pager = page.getByRole('group', { name: 'Pages of cards', ...exact });
  await expect(inside).toHaveCount(48);
  await expect(pager).toContainText('Page 1 of 3');
  await expect(pager).toContainText('82 more cards');
  await expect(pager.getByRole('button', { name: 'Previous cards', ...exact })).toBeDisabled();
  await shot(page, info, 'large-area-page');
  const first = await inside.first().getAttribute('data-id');

  await pager.getByRole('button', { name: 'More', ...exact }).click();
  await expect(pager).toContainText('Page 2 of 3');
  await expect(inside).toHaveCount(48);
  expect(await inside.first().getAttribute('data-id')).not.toBe(first);
  expect(place(page).get('pg')).toBe('1');
  await pager.getByRole('button', { name: 'More', ...exact }).click();
  await expect(pager).toContainText('Page 3 of 3');
  await expect(inside).toHaveCount(34);
  await expect(pager.getByRole('button', { name: 'More', ...exact })).toBeDisabled();
  // A reload stays on the page of cards.
  await page.reload();
  await expect(page.getByRole('group', { name: 'Pages of cards', ...exact })).toContainText('Page 3 of 3');
  await expect(inside).toHaveCount(34);

  // A definition that 130 files use shows twelve of them and counts the rest.
  await page.goto(site.page(repository, query({ at: symbol('adapters/core/row.go', 'Row') })));
  await expect(page.locator('.archb-card.outside')).toHaveCount(12);
  await expect(page.locator('.archb-more')).toHaveText('118 more users not shown');
  // The details list thirty of the users and say how many there are.
  await page.goto(site.page(repository, query({ at: 'f:adapters/core/row.go', item: symbol('adapters/core/row.go', 'Row') })));
  await expect(details(page, 'Row')).toContainText('Showing 30 of 130');
  // The whole area still opens as four cards, although it holds 467 files.
  await page.goto(site.page(repository, query({ at: 'a:adapters' })));
  await expect(page.locator('.archb-card.inside')).toHaveCount(4);
  await expect(card(page, 'd:adapters/formats')).toContainText('130 files');
  expect(site.control.jobs()).toEqual([]);
});

test('the page fits the window: nothing is wider than the window, and a list gives way to the board on a phone', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(await overflow()).toBeLessThanOrEqual(0);
  const phone = info.project.name === 'phone';
  // Every tool of the board keeps its name, also where only its icon is drawn.
  for (const name of ['Filters', 'Start here', 'Flows', 'Lists', 'Export']) await expect(toolbar(page).getByRole('button', { name, ...exact })).toBeVisible();
  await shot(page, info, 'graph-' + (phone ? 'phone' : 'desktop'));

  // The tour moves the board, and its strip stays inside the window.
  await toolbar(page).getByRole('button', { name: 'Start here', ...exact }).click();
  const tour = page.getByRole('region', { name: 'Start here', ...exact });
  await expect(tour).toContainText('Stop 1 of 6');
  await tour.getByRole('button', { name: 'Next step', ...exact }).click();
  await expect(tour).toContainText('Stop 2 of 6');
  expect(await overflow()).toBeLessThanOrEqual(0);
  await shot(page, info, 'tour-' + (phone ? 'phone' : 'desktop'));
  await tour.getByRole('button', { name: 'Close and stay here', ...exact }).click();

  // A list sits beside the board on a wide window. On a phone it is a sheet over the board, and it closes when an item is picked.
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Health findings/ }).click();
  const list = page.getByRole('complementary', { name: 'Health findings', ...exact });
  await expect(list.locator('.arch-finding')).toHaveCount(7);
  expect(await overflow()).toBeLessThanOrEqual(0);
  const [listBox, shellBox] = await Promise.all([list.boundingBox(), page.locator('.archb-shell-board').boundingBox()]);
  if (phone) {
    // The sheet leaves the top of the board in sight.
    expect(listBox!.y).toBeGreaterThan(shellBox!.y + 40);
  } else {
    expect(listBox!.x + listBox!.width).toBeLessThanOrEqual(shellBox!.x + 1);
    expect(shellBox!.width).toBeGreaterThanOrEqual(600);
  }
  await shot(page, info, 'list-' + (phone ? 'phone' : 'desktop'));
  // A finding marks its items on the board, and an item of its strip opens the details.
  await list.locator('.arch-finding .arch-row-main').first().click();
  await expect(list).toHaveCount(phone ? 0 : 1);
  const strip = page.getByRole('region', { name: /^Finding: / });
  await unfold(strip);
  await strip.getByRole('list', { name: 'Items of the finding', ...exact }).getByRole('button').first().click();
  await expect(page.locator('.archb-panel[data-item]')).toBeVisible();
  expect(await overflow()).toBeLessThanOrEqual(0);
  await shot(page, info, 'details-' + (phone ? 'phone' : 'desktop'));
  expect(site.control.jobs()).toEqual([]);
});

test('a correction is saved from the details and removed from its list, and both change the graph at once', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  await page.goto(site.page(repository, query({ at: 'a:server.imports', item: 'f:server/imports/approve.go' })));
  const panel = details(page, 'Approval');
  await expect(panel).toBeVisible();
  // On a phone the details are a low sheet. Its handle makes it tall enough for the form.
  if (phone) await page.getByRole('button', { name: 'Show more of the details', ...exact }).click();
  await panel.getByRole('button', { name: 'Correct this', ...exact }).click();
  const form = page.getByRole('form', { name: 'Correct Approval', ...exact });
  await form.getByLabel('Name', exact).fill('Approval rule');
  await form.getByRole('button', { name: 'Save', ...exact }).click();

  // The server keeps the correction, and the page reads the graph again: the card and the details show the new name.
  const renamed = details(page, 'Approval rule');
  await expect(renamed).toBeVisible();
  await expect(card(page, 'f:server/imports/approve.go')).toContainText('Approval rule');
  expect(site.calls().filter((method) => method === 'SaveArchitectureCorrection')).toHaveLength(1);
  expect(site.control.state(repository).graph!.corrections).toBe(1);
  await shot(page, info, 'correction-saved');

  // The list of corrections names it in a sentence, and Remove takes it back.
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Corrections/ }).click();
  const list = page.getByRole('complementary', { name: 'Corrections', ...exact });
  await expect(list.locator('.arch-row-title')).toHaveText(['server/imports/approve.go is named “Approval rule”.']);
  await list.getByRole('button', { name: 'Remove', ...exact }).click();
  await expect(list).toContainText('No corrections.');
  await expect(card(page, 'f:server/imports/approve.go')).not.toContainText('Approval rule');
  await expect(details(page, 'Approval')).toBeVisible();
  expect(site.calls().filter((method) => method === 'RemoveArchitectureCorrection')).toHaveLength(1);
  expect(site.control.jobs()).toEqual([]);
});

test('a person edits a step of a flow and a stop of the tour, and both edits outlive a reload and a refresh', async ({ page, site }, info) => {
  // The second step of the agent's flow shows another item with the person's note.
  await page.goto(site.page(repository, query({ flow: 'approve-import', step: '2' })));
  const player = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await expect(player).toContainText('Step 2 of 10');
  const before = (await player.getByRole('heading', { level: 3 }).textContent())!;
  await unfold(player);
  await player.getByRole('button', { name: 'Edit this step', ...exact }).click();
  const stepForm = page.getByRole('form', { name: 'Edit step 2', ...exact });
  await stepForm.getByRole('combobox', { name: 'Item of the step', ...exact }).fill('server/imports/approve.go');
  await stepForm.getByRole('option').filter({ hasText: 'server/imports/approve.go' }).first().click();
  await stepForm.getByLabel('Note of the step', exact).fill('The website asks the server to approve the import.');
  await shot(page, info, 'edit-flow-step');
  await stepForm.getByRole('button', { name: 'Save the step', ...exact }).click();
  await expect(stepForm).toHaveCount(0);
  const flowStep = async () => {
    const strip = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
    await expect(strip).toContainText('Step 2 of 10');
    await unfold(strip);
    await expect(strip.getByRole('heading', { level: 3 })).toContainText('Approval');
    await expect(strip).toContainText('The website asks the server to approve the import.');
    await expect(strip).toContainText('Edited by you');
  };
  await flowStep();
  expect(site.calls().filter((method) => method === 'SaveArchitectureCorrection')).toHaveLength(1);

  // The second stop of the tour gets the person's title and note.
  await page.goto(site.page(repository, query({ tour: '2' })));
  const tour = page.getByRole('region', { name: 'Start here', ...exact });
  await expect(tour).toContainText('Stop 2 of 6');
  await unfold(tour);
  await tour.getByRole('button', { name: 'Edit this stop', ...exact }).click();
  const stopForm = page.getByRole('form', { name: 'Edit stop 2', ...exact });
  await expect(stopForm.getByLabel('Title of the stop', exact)).toHaveValue('The only door to the server');
  await stopForm.getByLabel('Title of the stop', exact).fill('Every request leaves here');
  await stopForm.getByLabel('Note of the stop', exact).fill('The website talks to the server only through these files.');
  await stopForm.getByRole('button', { name: 'Save the stop', ...exact }).click();
  await expect(stopForm).toHaveCount(0);
  const tourStop = async () => {
    const strip = page.getByRole('region', { name: 'Start here', ...exact });
    await expect(strip).toContainText('Stop 2 of 6');
    await unfold(strip);
    await expect(strip.getByRole('heading', { level: 3 })).toContainText('Every request leaves here');
    await expect(strip).toContainText('The website talks to the server only through these files.');
  };
  await tourStop();
  await shot(page, info, 'edit-tour-stop');

  // A reload reads both edits from the server again.
  await page.reload();
  await tourStop();
  await page.goto(site.page(repository, query({ flow: 'approve-import', step: '2' })));
  await flowStep();

  // A refresh builds a new graph, and the new graph draws both edits again.
  const graphBefore = site.control.state(repository).graph!.id;
  site.control.stale(repository, ['server/imports/approve.go']);
  await expect(page.locator('.archb-bar')).toContainText('Out of date');
  await graphDetails(page);
  const fresh = page.locator('.arch-fresh');
  await expect(fresh).toHaveClass(/stale/);
  await fresh.getByRole('button', { name: 'Refresh', ...exact }).click();
  await page.getByRole('form', { name: 'Refresh the graph', ...exact }).getByRole('button', { name: 'Start the refresh', ...exact }).click();
  const job = page.getByRole('status', { name: 'Refreshing the graph', ...exact });
  await expect(job).toContainText('Refreshing.');
  site.control.advance(20);
  await expect(job).toHaveCount(0);
  await expect(fresh).not.toHaveClass(/stale/);
  expect(site.control.state(repository).graph!.id).not.toBe(graphBefore);
  await page.reload();
  await flowStep();
  await page.goto(site.page(repository, query({ tour: '2' })));
  await tourStop();

  // The list of corrections names both edits, and Undo my edit returns the step to what the agent wrote.
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Corrections/ }).click();
  await expect(page.getByRole('complementary', { name: 'Corrections', ...exact }).locator('.arch-row-title')).toHaveText([
    'Step 2 of “Approve an import” shows Approval, with the note “The website asks the server to approve the import.”.',
    'Stop 2 of the tour is titled “Every request leaves here”.',
  ]);
  await page.goto(site.page(repository, query({ flow: 'approve-import', step: '2' })));
  const strip = page.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await unfold(strip);
  await strip.getByRole('button', { name: 'Undo my edit of this step', ...exact }).click();
  await expect(strip.getByRole('heading', { level: 3 })).toHaveText(before);
  await expect(strip).not.toContainText('Edited by you');
  expect(site.control.jobs()).toHaveLength(1);
});

test('a path is traced between two items chosen in the list of flows, and it plays as a flow', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Flows', ...exact }).click();
  const list = page.getByRole('complementary', { name: 'Flows', ...exact });
  const form = list.getByRole('form', { name: 'Trace a path', ...exact });
  // Each end is found by a search of the graph. A chosen end becomes a chip, so the next field is the other end.
  await form.locator('input[type="search"]').first().fill('Import review screen');
  await form.locator('.arch-hits .arch-row-main').filter({ hasText: 'Import review screen' }).first().click();
  await expect(form.getByRole('button', { name: 'Trace the path', ...exact })).toBeDisabled();
  await form.locator('input[type="search"]').first().fill('handleApprove');
  await form.locator('.arch-hits .arch-row-main').filter({ hasText: 'handleApprove' }).first().click();
  await form.getByRole('button', { name: 'Trace the path', ...exact }).click();

  // The server finds the path, and the page plays it as a flow that says where it came from.
  const player = page.getByRole('region', { name: /^Flow: Import review screen to handleApprove$/ });
  await expect(player).toBeVisible();
  await expect(player).toContainText(/Step 1 of \d+/);
  expect(place(page).get('flow')).toBe('trace');
  expect(place(page).get('tf')).toBe('f:web/src/screens/import-review.tsx');
  expect(site.calls().filter((method) => method === 'TraceArchitecturePath')).toHaveLength(1);
  // The first step is a function of the screen's file, so the board opens on that file and marks the function.
  await expect(card(page, 's:web/src/screens/import-review.tsx#onApprove')).toHaveAttribute('data-mark', 'current');
  // The list keeps its place beside the board on a wide window, and it gives way to the board on a phone.
  await expect(list).toHaveCount(phone ? 0 : 1);
  await unfold(player);
  await expect(player).toContainText('traced from the source');
  const steps = player.getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button');
  expect(await steps.count()).toBeGreaterThanOrEqual(3);
  // The path crosses from the website into the server on its way to the handler.
  await steps.last().click();
  await expect(player.getByRole('heading', { level: 3 })).toContainText('handleApprove');
  await expect(steps.locator('xpath=self::*[contains(@class, "cross")]')).not.toHaveCount(0);
  await shot(page, info, 'traced-path');
  // A reload traces the same path again and returns to the same step.
  await page.reload();
  await expect(page.getByRole('region', { name: /^Flow: Import review screen to handleApprove$/ }).getByRole('heading', { level: 3 })).toContainText('handleApprove');
  expect(site.control.jobs()).toEqual([]);
});

test('a traced path is saved as a flow that a reload keeps, and a saved flow can be removed', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Flows', ...exact }).click();
  const form = page.getByRole('complementary', { name: 'Flows', ...exact }).getByRole('form', { name: 'Trace a path', ...exact });
  await form.locator('input[type="search"]').first().fill('Import review screen');
  await form.locator('.arch-hits .arch-row-main').filter({ hasText: 'Import review screen' }).first().click();
  await form.locator('input[type="search"]').first().fill('handleApprove');
  await form.locator('.arch-hits .arch-row-main').filter({ hasText: 'handleApprove' }).first().click();
  await form.getByRole('button', { name: 'Trace the path', ...exact }).click();
  const traced = page.getByRole('region', { name: 'Flow: Import review screen to handleApprove', ...exact });
  await expect(traced).toContainText(/Step 1 of \d+/);
  const count = Number((await traced.locator('.arch-guide-count').textContent())!.match(/of (\d+)/)![1]);

  // Save as a flow offers the title of the path, which the person may change.
  await unfold(traced);
  await traced.getByRole('button', { name: 'Save as a flow', ...exact }).click();
  const title = traced.getByRole('textbox', { name: 'Title of the flow', ...exact });
  await expect(title).toHaveValue('Import review screen to handleApprove');
  await expect(title).toBeFocused();
  await title.fill('Approving an import, end to end');
  await shot(page, info, 'save-flow');
  await traced.getByRole('button', { name: 'Save', ...exact }).click();

  const saved = page.getByRole('region', { name: 'Flow: Approving an import, end to end', ...exact });
  await expect(saved).toContainText(`Step 1 of ${count}`);
  expect(place(page).get('flow')).toMatch(/^saved:/);
  await unfold(saved);
  await expect(saved).toContainText('written by you');
  await expect(saved.getByRole('button', { name: 'Save as a flow', ...exact })).toHaveCount(0);
  // A reload finds the flow among the flows of the graph, with no new trace.
  const traces = site.calls().filter((method) => method === 'TraceArchitecturePath').length;
  await page.reload();
  await expect(page.getByRole('region', { name: 'Flow: Approving an import, end to end', ...exact })).toContainText(`Step 1 of ${count}`);
  expect(site.calls().filter((method) => method === 'TraceArchitecturePath')).toHaveLength(traces);
  // The address may keep the list open. A press of Flows would then close it.
  const flows = page.getByRole('complementary', { name: 'Flows', ...exact });
  const openFlows = async () => {
    const button = toolbar(page).getByRole('button', { name: 'Flows', ...exact });
    await expect(button).toBeVisible();
    if (await button.getAttribute('aria-pressed') !== 'true') await button.click();
    await expect(flows).toBeVisible();
  };
  await openFlows();
  await expect(flows).toContainText('Approving an import, end to end');

  // A saved flow whose code is partly gone leaves those steps out and says so.
  const flowId = place(page).get('flow')!;
  await page.evaluate(async ({ server, repositoryId }) => {
    const reply = await fetch(server + '/lgtm.v1.ArchitectureService/SaveArchitectureCorrection', {
      method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json', 'Lgtm-Request-Key': crypto.randomUUID() },
      body: JSON.stringify({ repositoryId, correction: { kind: 'ARCHITECTURE_CORRECTION_KIND_SAVE_FLOW', itemId: 'a:web', text: 'Half gone',
        steps: [{ itemId: 'a:web', note: 'Starts here.' }, { itemId: 'f:web/src/gone.tsx', note: 'Was here.' }, { itemId: 'a:server', note: 'Ends here.' }] } }),
    });
    if (!reply.ok) throw new Error(await reply.text());
  }, { server: site.server, repositoryId: repository });
  await page.reload();
  await expect(page.getByRole('region', { name: /^Flow: / })).toBeVisible();
  await openFlows();
  await flows.getByText('Half gone', exact).click();
  const halfPlayer = page.getByRole('region', { name: 'Flow: Half gone', ...exact });
  await expect(halfPlayer).toContainText('Step 1 of 2');
  await unfold(halfPlayer);
  await expect(halfPlayer).toContainText('1 step was left out because its code is gone.');

  // Remove this flow takes it out of the graph and closes the strip.
  await page.goto(site.page(repository, query({ flow: flowId })));
  const again = page.getByRole('region', { name: 'Flow: Approving an import, end to end', ...exact });
  await unfold(again);
  await again.getByRole('button', { name: 'Remove this flow', ...exact }).click();
  await expect(again).toHaveCount(0);
  await openFlows();
  await expect(flows).toContainText('Half gone');
  await expect(flows).not.toContainText('Approving an import, end to end');
});

test('a reload onto a file that the graph no longer holds shows the nearest board that still exists, and says so', async ({ page, site }) => {
  // The address names a file that is not in the graph. The page has shown nothing before, so it knows only the path.
  await page.goto(site.page(repository, query({ at: 'f:web/src/ui/forms/removed-field.tsx' })));
  await expect(crumbs(page).getByRole('listitem').last()).toHaveText('forms');
  expect(place(page).get('at')).toBe('d:web/src/ui/forms');
  await expect(arch(page).getByRole('status').filter({ hasText: 'is no longer in this graph' })).toHaveText(/web\/src\/ui\/forms\/removed-field\.tsx is no longer in this graph\. The page shows forms instead\./);
  // A folder that is no card of the graph is found through the files beside the lost one.
  await page.goto(site.page(repository, query({ at: symbol('server/imports/removed.go', 'Gone') })));
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Server', 'Import rules']);
  expect(place(page).get('at')).toBe('a:server.imports');
  await expect(arch(page).getByRole('status').filter({ hasText: 'is no longer in this graph' })).toContainText('The page shows Import rules instead.');
  expect(site.control.jobs()).toEqual([]);
});

test('the coverage list counts the product code that the areas place, and names the folders of the rest', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Coverage/ }).click();
  const list = page.getByRole('complementary', { name: 'Coverage', ...exact });
  const code = list.locator('[data-coverage="code"]');
  await expect(code).toHaveText(/^Areas place (\d+) of (\d+) files of product code\. [\d.]+% belong to no area, and less than 10% may\.$/);
  const [, mapped, total] = /place (\d+) of (\d+)/.exec((await code.textContent())!)!;
  expect(Number(total) - Number(mapped)).toBe(3);
  await expect(list.locator('.arch-coverage-folders li')).toHaveText(['tools/bench/ 2 files', 'scratch/ 1 file']);
  await shot(page, info, 'coverage-code');
});

test('technical detail names connections in developer terms, and a term explains itself on hover and on focus', async ({ page, site }, info) => {
  await page.goto(site.page(repository, query({ from: 'a:web', to: 'a:server' })));
  const panel = page.getByRole('complementary', { name: 'Link Website → Server', ...exact });
  const kinds = panel.locator('.archb-one-kind .archb-term');
  await expect(kinds.first()).toBeVisible();
  const plain = await kinds.allTextContents();
  expect(plain).toContain('Web requests');
  // The explanation of a kind shows on hover and is the description of the word.
  const web = kinds.filter({ hasText: 'Web requests' }).first();
  await web.hover();
  await expect(page.getByRole('tooltip')).toHaveText(/Hypertext Transfer Protocol \(HTTP\) request/);
  await expect(web).toHaveAccessibleDescription(/an address that another part answers/);
  await page.mouse.move(0, 0);
  await expect(page.getByRole('tooltip')).toHaveCount(0);

  await toolbar(page).getByRole('button', { name: 'Filters', ...exact }).click();
  const technical = page.getByRole('checkbox', { name: 'Technical detail', ...exact });
  await expect(technical).not.toBeChecked();
  await technical.check();
  await expect(kinds.filter({ hasText: 'HTTP requests' })).not.toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'HTTP requests', ...exact })).toBeVisible();
  await page.keyboard.press('Escape');
  // Cards inside the board show their path.
  await page.goto(site.page(repository));
  await card(page, 'a:web').locator('.archb-card-main').focus();
  await page.keyboard.press('Enter');
  const file = page.locator('.archb-card.inside[data-id^="f:"]').first();
  await expect(file.locator('.archb-card-summary')).toHaveText((await file.getAttribute('data-id'))!.slice(2));

  // The legend's words explain themselves on focus too, and the choice outlives a reload.
  await page.reload();
  const legend = page.getByRole('group', { name: 'Line styles', ...exact }).locator('.archb-term').filter({ hasText: 'Crosses a process boundary' });
  if (info.project.name !== 'phone') {
    await legend.focus();
    await expect(page.getByRole('tooltip')).toHaveText(/leaves one running program and enters another/);
    await shot(page, info, 'technical-term');
    await page.keyboard.press('Escape');
    await expect(page.getByRole('tooltip')).toHaveCount(0);
  }
  await toolbar(page).getByRole('button', { name: 'Filters', ...exact }).click();
  await expect(page.getByRole('checkbox', { name: 'Technical detail', ...exact })).toBeChecked();
});

test('a right click or the context-menu key opens the actions of a card, an arrow or the board', async ({ page, site, context }, info) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const menu = page.getByRole('menu');
  const ask = page.getByRole('form', { name: 'Ask the Architecture agent', ...exact });
  const names = () => menu.getByRole('menuitem').allTextContents();

  // A card: the actions that the details panel offers, without opening it.
  await card(page, 'a:web').click({ button: 'right' });
  await expect(menu).toHaveAccessibleName('Actions for Website');
  expect(await names()).toEqual(['Open', 'Show details', 'Ask about this', 'Copy name', 'Copy path', 'Fit']);
  await shot(page, info, 'context-card');
  await menu.getByRole('menuitem', { name: 'Ask about this', ...exact }).click();
  await expect(menu).toHaveCount(0);
  await expect(ask.getByRole('button', { name: 'Ask without Website', ...exact })).toBeVisible();
  await expect(page.locator('#arch-ask-field')).toBeFocused();

  // The keyboard: Shift and F10 on the card with the focus, Escape gives the focus back, and Enter runs an action.
  const server = card(page, 'a:server').locator('.archb-card-main');
  await page.mouse.move(0, 0);
  await server.focus();
  await page.keyboard.press('Shift+F10');
  await expect(menu).toHaveAccessibleName('Actions for Server');
  await expect(menu.getByRole('menuitem').first()).toBeFocused();
  await page.keyboard.press('f');
  await expect(menu).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu).toHaveCount(0);
  await expect(server).toBeFocused();
  await page.keyboard.press('ContextMenu');
  await page.keyboard.press('ArrowDown');
  await expect(menu.getByRole('menuitem', { name: 'Show details', ...exact })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('.archb-panel[data-item]')).toContainText('Server');
  await page.keyboard.press('Escape');
  await expect(page.locator('.archb-panel[data-item]')).toHaveCount(0);

  // An arrow: its connections, or a question about both of its ends.
  const link = page.locator('.archb-link[data-from="a:web"][data-to="a:server"] .archb-link-hit');
  if (info.project.name === 'phone') {
    // The arrow lies outside the narrow view, so its menu opens from the keyboard. The list of arrows for the keyboard keeps their order.
    const index = await page.locator('.archb-link').evaluateAll((all) => all.findIndex((g) => g.getAttribute('data-from') === 'a:web' && g.getAttribute('data-to') === 'a:server'));
    await page.locator('.archb-linklist button').nth(index).focus();
    await page.keyboard.press('ContextMenu');
  } else {
    // The board settles after the details close, so the arrow is measured once it stopped moving.
    let before = '';
    await expect.poll(async () => { const now = JSON.stringify(await link.boundingBox()); const still = now === before; before = now; return still; }).toBe(true);
    // A point of the arrow where nothing else is drawn over it, such as a card or another arrow.
    const point = await link.evaluate((path: SVGPathElement) => {
      const m = path.getScreenCTM()!, length = path.getTotalLength();
      for (let i = 1; i < 20; i++) {
        const at = path.getPointAtLength((length * i) / 20);
        const x = at.x * m.a + at.y * m.c + m.e, y = at.x * m.b + at.y * m.d + m.f;
        if (document.elementFromPoint(x, y) === path) return { x, y };
      }
      throw new Error('No point of the arrow is free.');
    });
    await page.mouse.click(point.x, point.y, { button: 'right' });
  }
  await expect(menu).toHaveAccessibleName('Actions for Website → Server');
  expect(await names()).toEqual(['Show the connections', 'Ask about this connection', 'Fit']);
  await menu.getByRole('menuitem', { name: 'Ask about this connection', ...exact }).click();
  await expect(ask.getByRole('button', { name: 'Ask without Server', ...exact })).toBeVisible();

  // The background: a question about the board, search, and fit. A phone shows the conversation over the board, so it
  // closes the conversation first. The click lands on a free point of the canvas, clear of the islands over it.
  if (info.project.name === 'phone') await page.getByRole('complementary', { name: 'Architecture conversation', ...exact }).getByRole('button', { name: 'Hide the Architecture conversation', ...exact }).click();
  const stage = page.locator('.archb-scroll');
  const free = await stage.evaluate((el) => {
    const r = el.getBoundingClientRect();
    for (let y = r.bottom - 24; y > r.top + 24; y -= 16) for (let x = r.left + r.width / 2; x < r.right - 24; x += 16) {
      const hit = document.elementFromPoint(x, y);
      if (hit === el) return { x: Math.round(x - r.left), y: Math.round(y - r.top) };
    }
    return null;
  });
  expect(free, 'The canvas has a free point.').not.toBeNull();
  await stage.click({ button: 'right', position: free! });
  await expect(menu).toHaveAccessibleName('Actions for Dockside');
  expect(await names()).toEqual(['Ask about this board', 'Search', 'Fit']);
  await menu.getByRole('menuitem', { name: 'Search', ...exact }).click();
  await expect(page.locator('[data-archb-search]')).toBeFocused();

  // A file inside an area, from the keyboard: its path, its source and the way up.
  const keyMenu = async (id: string) => {
    await card(page, id).locator('.archb-card-main').focus();
    await page.keyboard.press('ContextMenu');
    await expect(menu).toBeVisible();
  };
  await card(page, 'a:web').locator('.archb-card-main').focus();
  await page.keyboard.press('Enter');
  const file = page.locator('.archb-card[data-id^="f:"]').first();
  await expect(file).toBeAttached();
  const fileId = (await file.getAttribute('data-id'))!;
  await keyMenu(fileId);
  expect(await names()).toEqual(expect.arrayContaining(['Copy path', 'Open source', 'Up one level']));
  await menu.getByRole('menuitem', { name: 'Copy path', ...exact }).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(fileId.slice(2));
  await keyMenu(fileId);
  await menu.getByRole('menuitem', { name: 'Up one level', ...exact }).click();
  await expect(card(page, 'a:server')).toBeAttached();
  // A press elsewhere closes a menu without running an action.
  await keyMenu('a:web');
  await page.mouse.click(page.viewportSize()!.width / 2, 12);
  await expect(menu).toHaveCount(0);
});

test('the tour starts on its own on the first visit of a map, and only once', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Start here', ...exact })).toHaveCount(0);
  // A browser that has not shown this map before.
  await page.evaluate(() => localStorage.setItem('lgtm-mock:architecture.toured', '[]'));
  await page.reload();
  const tour = page.getByRole('region', { name: 'Start here', ...exact });
  await expect(tour).toBeVisible();
  expect(place(page).get('tour')).toBe('1');
  await tour.getByRole('button', { name: 'Close and stay here', ...exact }).click();
  await expect(tour).toHaveCount(0);
  // The next visit leaves the tour to the Start here button.
  await page.reload();
  await expect(card(page, 'a:web')).toBeVisible();
  await expect(tour).toHaveCount(0);
  // A visit to a place in the address does not start the tour either.
  await page.evaluate(() => localStorage.setItem('lgtm-mock:architecture.toured', '[]'));
  await page.goto(site.page(repository, query({ at: 'a:server' })));
  await page.reload();
  await expect(card(page, 'a:server.http')).toBeVisible();
  await expect(tour).toHaveCount(0);
});

test('the tour ends by playing a real request from start to end', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const before = place(page).toString();
  await toolbar(page).getByRole('button', { name: 'Start here', ...exact }).click();
  const tour = page.getByRole('region', { name: 'Start here', ...exact });
  await expect(tour).toContainText('Stop 1 of 6');
  // Only the last stop offers the flow.
  await expect(tour.getByRole('button', { name: /^Play “/ })).toHaveCount(0);
  for (let stop = 2; stop <= 6; stop++) {
    await tour.getByRole('button', { name: 'Next step', ...exact }).click();
    await expect(tour).toContainText(`Stop ${stop} of 6`);
  }
  await unfold(tour);
  const offer = tour.getByRole('button', { name: /^Play “.+” from start to end$/ });
  await expect(offer).toHaveCount(1);
  const title = (await offer.textContent())!.match(/“(.+)”/)![1]!;
  await shot(page, info, 'tour-last-stop');
  await offer.click();

  // The flow plays from its first step, and it crosses from one process into another, as a real request does.
  const player = page.getByRole('region', { name: `Flow: ${title}`, ...exact });
  await expect(player).toContainText(/Step 1 of \d+/);
  const flowId = place(page).get('flow')!;
  const flows = await page.evaluate(async ({ server, repositoryId }) => (await (await fetch(server + '/lgtm.v1.ArchitectureService/GetArchitectureGraph', {
    method: 'POST', credentials: 'include', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ repositoryId }),
  })).json() as { graph: { flows: { id: string; steps: { crossesProcess?: boolean }[] }[] } }).graph.flows, { server: site.server, repositoryId: repository });
  const flow = flows.find((one) => one.id === flowId);
  expect(flow?.steps.some((step) => step.crossesProcess)).toBe(true);
  // Back to where I was returns to the place before the tour.
  await unfold(player);
  await player.getByRole('button', { name: 'Back to where I was', ...exact }).click();
  await expect(player).toHaveCount(0);
  expect(place(page).toString()).toBe(before);
});

test('a finding marks all of its items on the board and copies a request to fix it', async ({ page, site, context }, info) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await page.goto(site.page(repository, query({ list: 'findings' })));
  const list = page.getByRole('complementary', { name: 'Health findings', ...exact });
  await list.locator('.arch-finding', { hasText: 'A screen imports a test fixture' }).locator('.arch-row-main').click();
  const strip = page.getByRole('region', { name: 'Finding: A screen imports a test fixture', ...exact });
  await expect(strip).toBeVisible();
  expect(place(page).get('finding')).toBe('test-in-product');
  // Both items of the finding are marked on one board, which holds the two of them.
  await expect(page.locator('.archb-card[data-mark]')).toHaveCount(2);
  await shot(page, info, 'finding-on-board');
  await unfold(strip);
  await strip.getByRole('button', { name: 'Copy a request to fix', ...exact }).click();
  await expect(strip.getByRole('status')).toHaveText('The request to fix is on the clipboard.');
  const request = await page.evaluate(() => navigator.clipboard.readText());
  expect(request).toContain('A screen imports a test fixture');
  expect(request).toContain('web/src/lab/bulk-approve.tsx:4 The import.');
  // Closing the strip clears the marks.
  await strip.getByRole('button', { name: 'Close and stay here', ...exact }).click();
  await expect(strip).toHaveCount(0);
  await expect(page.locator('.archb-card[data-mark]')).toHaveCount(0);
});

test('what was checked says how much each health check read and how many findings it raised', async ({ page, site }) => {
  await page.goto(site.page(repository, query({ list: 'findings' })));
  const list = page.getByRole('complementary', { name: 'Health findings', ...exact });
  await list.getByText('What was checked', exact).click();
  const rows = list.locator('.arch-checks tbody tr');
  await expect(rows).toHaveCount(10);
  const large = rows.filter({ hasText: 'Very large files' });
  await expect(large.locator('td').nth(1)).toHaveText(/^[\d,]+ files$/);
  await expect(large.locator('td').nth(2)).toHaveText('1');
  await expect(rows.filter({ hasText: 'Endpoints that nothing calls' }).locator('td').nth(1)).toHaveText(/^[\d,]+ endpoints?$/);
  // Every check with a finding counts it, and the counts add up to the findings of the list.
  const found = (await rows.locator('td:nth-child(3)').allTextContents()).reduce((sum, n) => sum + Number(n), 0);
  await expect(list.locator('.arch-finding:not(.dismissed)')).toHaveCount(found);
});

test('a finding marked as not a problem leaves the count and stays apart until it is brought back', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await expect(page.getByRole('menuitemradio', { name: /^Health findings/ })).toContainText('7');
  await page.getByRole('menuitemradio', { name: /^Health findings/ }).click();
  const list = page.getByRole('complementary', { name: 'Health findings', ...exact });
  const open = list.locator('.arch-finding:not(.dismissed)');
  await expect(open).toHaveCount(7);
  const title = (await open.first().locator('.arch-row-title').textContent())!;
  await open.first().getByRole('button', { name: 'Not a problem', ...exact }).click();

  await expect(open).toHaveCount(6);
  const apart = list.locator('details.arch-dismissed');
  await expect(apart.locator('summary')).toHaveText('1 finding marked as not a problem');
  await apart.locator('summary').click();
  await expect(apart.locator('.arch-finding.dismissed .arch-row-title')).toHaveText(title);
  expect(site.control.state(repository).graph!.counts!.findings).toBe(6);
  await shot(page, info, 'finding-dismissed');
  // The dismissal is a correction of the person, so it is listed with the others and outlives a reload.
  await page.reload();
  // The address keeps the open list.
  const again = page.getByRole('complementary', { name: 'Health findings', ...exact });
  await expect(again.locator('.arch-finding:not(.dismissed)')).toHaveCount(6);
  await again.locator('details.arch-dismissed summary').click();
  await again.locator('.arch-finding.dismissed').getByRole('button', { name: 'Bring back', ...exact }).click();
  await expect(again.locator('.arch-finding:not(.dismissed)')).toHaveCount(7);
  await expect(again.locator('details.arch-dismissed')).toHaveCount(0);
});

test('a screen plays what lies behind it: its request, the code that answers, and the data where it ends', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Screens/ }).click();
  const list = page.getByRole('complementary', { name: 'Screens', ...exact });
  const row = list.getByRole('button', { name: /^Import review screen/ });
  await expect(row).toContainText('6 steps behind it · 24 items reached');
  await row.click();

  const player = page.getByRole('region', { name: 'Flow: Behind Import review screen', ...exact });
  await expect(player).toContainText('Step 1 of 6');
  await expect(card(page, 'f:web/src/screens/import-review.tsx')).toHaveAttribute('data-mark', 'current');
  expect(place(page).get('flow')).toBe('screen:f:web/src/screens/import-review.tsx');
  // A screen opens one board of everything behind it, as Floorplan's board of a screen: each step of the walkthrough is
  // its own card, numbered from the screen to the data, and the rest behind the screen stands beside them unnumbered.
  expect(place(page).get('one')).toBe('1');
  const walk = ['f:web/src/screens/import-review.tsx', 's:web/src/api/imports.ts#getImport', 'e:GET /api/imports/{id}',
    's:server/http/imports.go#handleGetImport', 's:store/imports.go#GetImport', 't:imports'];
  await expect(page.locator('.archb-card')).toHaveCount(25);
  for (const [at, id] of walk.entries()) await expect(card(page, id).locator('.archb-mark')).toHaveText(String(at + 1));
  // The second request of the screen, approving the import, with the code that answers it and the data it changes, is
  // on the board although the walkthrough follows the first request. So is the state of the page, which no request
  // reaches, and the library of components, as one card.
  for (const id of ['e:POST /api/imports/{id}/approve', 's:server/http/imports.go#handleApprove', 's:server/imports/approve.go#Approve',
    's:store/imports.go#MarkApproved', 't:import_jobs', 'e:POST /api/imports/{id}/reject', 's:web/src/state/imports.ts#setRows', 'f:web/src/ui/index.ts']) {
    await expect(card(page, id)).toBeVisible();
    await expect(card(page, id).locator('.archb-mark')).toHaveCount(0);
  }
  await expect(card(page, 'f:web/src/ui/buttons/button.tsx')).toHaveCount(0);
  expect(await page.locator('.archb-link').count()).toBeGreaterThanOrEqual(walk.length - 1);
  await unfold(player);
  await expect(player.getByRole('button', { name: 'Show on the map', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await shot(page, info, 'screen-board');
  await unfold(player);
  const steps = player.getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button');
  await expect(steps).toHaveCount(6);

  // The request crosses into the server, and its evidence is the line that sends it.
  await steps.nth(2).click();
  await expect(player).toContainText('Step 3 of 6');
  await expect(player.getByRole('heading', { level: 3 })).toContainText('GET /api/imports/{id}');
  await expect(player).toContainText('Reached by a web request. The scan observed this connection in the source.');
  await expect(card(page, 'e:GET /api/imports/{id}')).toHaveAttribute('data-mark', 'current');
  // The board keeps the current step in sight.
  await expect(card(page, 'e:GET /api/imports/{id}')).toBeInViewport();
  await shot(page, info, 'screen-request');

  // The source line opens and the way back returns to the same step.
  const from = new URL(page.url()).hash.slice(1);
  await player.getByRole('list', { name: 'Evidence in the source', ...exact }).getByRole('button').first().click();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
  await page.getByRole('link', { name: 'Back to Architecture', ...exact }).click();
  expect(new URL(page.url()).hash.slice(1)).toBe(from);
  const again = page.getByRole('region', { name: 'Flow: Behind Import review screen', ...exact });
  await expect(again).toContainText('Step 3 of 6');

  // The last step is the table where the request ends.
  await unfold(again);
  await again.getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button').nth(5).click();
  await expect(again).toContainText('Step 6 of 6');
  await expect(card(page, 't:imports')).toHaveAttribute('data-mark', 'current');
  await shot(page, info, 'screen-data');

  // A step replaces its place in the history, so the Back of the browser leads to the file, and Forward to the last step.
  await page.goBack();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
  await page.goForward();
  await expect(page.getByRole('region', { name: 'Flow: Behind Import review screen', ...exact })).toContainText('Step 6 of 6');
  await expect(card(page, 't:imports')).toHaveAttribute('data-mark', 'current');

  // On the map the steps move across the usual boards. A card that holds several steps keeps all their numbers.
  const last = page.getByRole('region', { name: 'Flow: Behind Import review screen', ...exact });
  await unfold(last);
  await last.getByRole('button', { name: 'Show on the map', ...exact }).click();
  expect(place(page).get('one')).toBeNull();
  await unfold(last);
  await last.getByRole('list', { name: 'Steps of the flow', ...exact }).getByRole('button').nth(2).click();
  await expect(card(page, 'e:GET /api/imports/{id}')).toHaveAttribute('data-mark', 'current');
  await expect(card(page, 'a:web').locator('.archb-mark')).toHaveText('1·2');
  await expect(card(page, 'a:web').locator('[aria-label*="step 1, also holds steps 2"]')).toHaveCount(1);
  await unfold(last);
  await expect(last.getByRole('button', { name: 'All on one board', ...exact })).toHaveAttribute('aria-pressed', 'false');
  expect(site.control.jobs()).toEqual([]);
});

test('the owner shares the saved map with leads and builders from the Export menu, and takes it back', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  const share = async () => {
    await toolbar(page).getByRole('button', { name: 'Export', ...exact }).click();
    return page.getByRole('menuitemradio', { name: /Leads and builders read this map/ });
  };
  let item = await share();
  await expect(item).toHaveAttribute('aria-checked', 'false');
  // A change reaches an agent at its next start or resume; a running agent's calls follow the setting (issue 2447).
  await expect(item).toContainText("Offered to agents that start or resume after a change; a running agent's calls follow the current setting");
  await item.click();
  // The consent belongs to the repository on the server, so another visit shows it too.
  await page.reload();
  await expect(card(page, 'a:web')).toBeVisible();
  item = await share();
  await expect(item).toHaveAttribute('aria-checked', 'true');
  await item.click();
  await page.reload();
  await expect(card(page, 'a:web')).toBeVisible();
  await expect(await share()).toHaveAttribute('aria-checked', 'false');
});

test('a page for any browser is exported with the chosen parts, and opens offline with its system view, search and flows', async ({ page, site }, info) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  /** Exports the page with some parts left out, and returns the path of the downloaded file. */
  const exportPage = async (name: string, without: string[]) => {
    await toolbar(page).getByRole('button', { name: 'Export', ...exact }).click();
    await page.getByRole('menuitem', { name: /^Page for any browser/ }).click();
    const dialog = page.getByRole('dialog', { name: 'Export a page for any browser', ...exact });
    const flows = dialog.getByRole('checkbox', { name: 'Flows and screen walkthroughs', ...exact });
    await expect(flows).toBeChecked();
    await expect(dialog.getByRole('checkbox', { name: 'Health findings', ...exact })).toBeChecked();
    for (const part of without) await dialog.getByRole('checkbox', { name: part, ...exact }).uncheck();
    const [download] = await Promise.all([page.waitForEvent('download'), dialog.getByRole('button', { name: 'Export page', ...exact }).click()]);
    await expect(dialog).toBeHidden();
    expect(download.suggestedFilename()).toBe('dockside-architecture.html');
    const path = info.outputPath(name);
    await download.saveAs(path);
    return path;
  };
  const whole = await exportPage('whole.html', []);
  const plain = await exportPage('plain.html', ['Flows and screen walkthroughs', 'Health findings']);
  expect(site.control.jobs()).toEqual([]);

  // The file opens from the disk in a new tab, and asks nothing of a network.
  const offline = await page.context().newPage();
  const requests: string[] = [];
  offline.on('request', (request) => requests.push(request.url()));
  await offline.goto('file://' + whole);
  const inside = offline.getByRole('group', { name: 'Inside Dockside', ...exact });
  await expect(inside.locator('.card[data-id="a:web"]')).toBeVisible();
  await expect(inside.locator('.card')).toHaveCount(9);
  await expect(offline.getByRole('group', { name: 'Outside, used by Dockside', ...exact }).locator('.card[data-id="t:import_jobs"]')).toBeVisible();
  await expect(offline.locator('.link[data-from="a:web"][data-to="a:server"]')).toHaveAttribute('data-crosses', 'true');
  const html = await offline.content();
  for (const banned of ['https://', 'http://']) expect(html.includes(banned), banned).toBe(false);

  // Search finds an item by its label and shows it on its board.
  await offline.getByRole('searchbox', { name: 'Search the map', ...exact }).fill('import handlers');
  await offline.getByRole('region', { name: 'Search results', ...exact }).getByRole('button', { name: /^Import handlers/ }).click();
  await expect(offline.getByRole('complementary', { name: 'Details of Import handlers', ...exact })).toContainText('server/http/imports.go');
  await expect(offline.locator('.card[data-id="f:server/http/imports.go"]')).toHaveAttribute('data-selected', 'true');
  await expect(offline.getByRole('navigation', { name: 'Path from the system view', ...exact }).getByRole('button')).not.toHaveCount(1);

  // A flow steps across the boards with the buttons and the arrow keys, and crosses into the server.
  await offline.getByRole('group', { name: /^Flows/ }).getByRole('button', { name: /^Approve an import/ }).click();
  const flow = offline.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await expect(flow).toContainText('Step 1 of 10');
  await flow.getByRole('button', { name: 'Next', ...exact }).click();
  await expect(flow).toContainText('Step 2 of 10');
  await offline.locator('body').press('ArrowRight');
  await expect(flow).toContainText('Step 3 of 10');
  await expect(flow).toContainText('Crosses a process boundary');
  await expect(offline.locator('.card[data-mark="current"]')).toHaveCount(1);
  await offline.locator('body').press('Escape');
  await expect(flow).toBeHidden();
  // The tour starts from its button, and an area opens its own board.
  await offline.getByRole('button', { name: 'Start here', ...exact }).click();
  await expect(offline.getByRole('region', { name: 'Tour', ...exact })).toContainText('Step 1 of');
  await offline.getByRole('button', { name: 'Close', ...exact }).click();
  await offline.getByRole('navigation', { name: 'Path from the system view', ...exact }).getByRole('button', { name: 'Dockside', ...exact }).click();
  await offline.getByRole('button', { name: 'Open Website', ...exact }).click();
  await expect(offline.getByRole('group', { name: 'Inside Website', ...exact }).locator('.card').first()).toBeVisible();
  expect(requests.filter((url) => !url.startsWith('file:')), 'The page asks nothing of a network.').toEqual([]);
  expect(requests).toEqual(['file://' + whole]);

  // The page without flows and health has neither.
  await offline.goto('file://' + plain);
  await expect(offline.getByRole('group', { name: 'Inside Dockside', ...exact }).locator('.card')).toHaveCount(9);
  await expect(offline.getByRole('group', { name: /^Flows/ })).toHaveCount(0);
  await expect(offline.getByRole('group', { name: /^Health/ })).toHaveCount(0);
  const data = await offline.locator('#architecture-data').textContent();
  expect([data!.includes('"flows":[]'), data!.includes('"findings":[]')]).toEqual([true, true]);
  expect(requests.filter((url) => !url.startsWith('file:'))).toEqual([]);
  await offline.close();
});

test('an item names the screens that it stands behind, and each opens the board of that screen', async ({ page, site }) => {
  await page.goto(site.page(repository, query({ at: 'a:server.http', item: 'f:server/http/imports.go' })));
  const panel = details(page, 'Import handlers');
  const screens = panel.getByRole('list', { name: 'On these screens', ...exact });
  await expect(screens.getByRole('button')).toHaveText([/^Import list screen/, /^Upload screen/, /^Import review screen/]);
  await screens.getByRole('button', { name: /^Import review screen/ }).click();
  await expect(page.getByRole('region', { name: 'Flow: Behind Import review screen', ...exact })).toContainText('Step 1 of 6');
  expect(place(page).get('flow')).toBe('screen:f:web/src/screens/import-review.tsx');
  expect(place(page).get('one')).toBe('1');
  // The approval's handler is off the walkthrough's path and still names the screen.
  await card(page, 's:server/http/imports.go#handleApprove').locator('.archb-card-main').click();
  const handler = page.getByRole('complementary', { name: /^Details of / });
  await expect(handler.getByRole('list', { name: 'On these screens', ...exact }).getByRole('button')).toHaveText([/^Import review screen/]);
  // The state module of the page reaches no request and is still behind the screen.
  await page.goto(site.page(repository, query({ item: 's:web/src/state/imports.ts#setRows' })));
  await expect(page.getByRole('complementary', { name: /^Details of / }).getByRole('list', { name: 'On these screens', ...exact })
    .getByRole('button')).toHaveText([/^Import review screen/]);
});

test('a static screen without a request opens the board of its components, from the list and from a component', async ({ page, site }) => {
  await page.goto(site.page(repository));
  await expect(card(page, 'a:web')).toBeVisible();
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Screens/ }).click();
  const list = page.getByRole('complementary', { name: 'Screens', ...exact });
  const row = list.getByRole('button', { name: /^Help screen/ });
  await expect(row).toContainText('No request or data observed behind it · 2 items reached');
  // The file of the screen has its own button beside the row.
  await expect(list.getByRole('button', { name: 'Open web/src/screens/help.tsx in Files', ...exact })).toBeVisible();
  await row.click();

  // The board holds the screen and the two pieces of the kit that it draws, as Floorplan's board of a screen.
  // The strip names the screen alone: it has no steps to move between and nothing to save as a flow.
  const player = page.getByRole('region', { name: 'Flow: Behind Help screen', ...exact });
  await expect(player).toContainText('Help screen');
  await expect(player).not.toContainText('Step 1');
  await expect(player.getByRole('button', { name: 'Save as a flow', ...exact })).toHaveCount(0);
  expect(place(page).get('flow')).toBe('screen:f:web/src/screens/help.tsx');
  expect(place(page).get('one')).toBe('1');
  await expect(page.locator('.archb-card')).toHaveCount(3);
  await expect(card(page, 'f:web/src/screens/help.tsx')).toHaveAttribute('data-mark', 'current');
  for (const id of ['f:web/src/ui/layout/page.tsx', 'f:web/src/ui/layout/panel.tsx']) await expect(card(page, id)).toBeVisible();

  // From a piece of the kit back to the screen, and the same board again.
  await page.goto(site.page(repository, query({ item: 'f:web/src/ui/layout/panel.tsx' })));
  const screens = page.getByRole('complementary', { name: /^Details of / }).getByRole('list', { name: 'On these screens', ...exact });
  await expect(screens.getByRole('button')).toHaveText([/^Help screen/]);
  await screens.getByRole('button', { name: /^Help screen/ }).click();
  await expect(page.getByRole('region', { name: 'Flow: Behind Help screen', ...exact })).toBeVisible();
  await expect(page.locator('.archb-card')).toHaveCount(3);

  // The file button opens the source of the screen.
  await toolbar(page).getByRole('button', { name: 'Lists', ...exact }).click();
  await page.getByRole('menuitemradio', { name: /^Screens/ }).click();
  await page.getByRole('complementary', { name: 'Screens', ...exact }).getByRole('button', { name: 'Open web/src/screens/help.tsx in Files', ...exact }).click();
  await expect(page).toHaveURL(/#\/r\/dockside\/files\?/);
});

test('technical detail shows the sentence in developer terms on cards and in the details, and plain words otherwise', async ({ page, site }) => {
  await page.goto(site.page(repository));
  const server = card(page, 'a:server').locator('.archb-card-summary');
  await expect(server).toHaveText('Answers the requests of the website and owns the rules of an import.');
  await page.goto(site.page(repository, query({ at: 'a:server.http', item: 'f:server/http/imports.go' })));
  const panel = details(page, 'Import handlers');
  await expect(panel.locator('.archb-technical')).toHaveCount(0);

  await toolbar(page).getByRole('button', { name: 'Filters', ...exact }).click();
  await page.getByRole('checkbox', { name: 'Technical detail', ...exact }).check();
  await page.keyboard.press('Escape');
  // The panel keeps the plain sentence and adds the one in developer terms.
  await expect(panel.locator('.archb-summary').first()).toHaveText('Answers the requests about imports.');
  await expect(panel.locator('.archb-technical')).toHaveText(/^In developer terms: net\/http handlers that decode JSON/);
  // A card shows the sentence in developer terms in place of the plain one, and a card without one shows its path.
  await expect(card(page, 'f:server/http/imports.go').locator('.archb-card-summary')).toHaveText(/^net\/http handlers that decode JSON/);
  await page.goto(site.page(repository));
  await expect(server).toHaveText(/^A Go service with net\/http handlers/);
  await expect(card(page, 'a:server').locator('.archb-card-summary')).toHaveAttribute('data-technical', '');
});
