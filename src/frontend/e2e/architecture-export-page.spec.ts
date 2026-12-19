// The page for any browser, opened from the disk with the network blocked: the board's own navigation and map
// controls without the actions that need the server. Pan, zoom, every filter, technical detail, the definitions of a
// file, and the place kept in the address, so that a reload and a copy of the address open the same place.
//
// The page is exported from the sample workspace of the mock server, which writes it with the shell, the style and
// the viewer of the Go server (src/server/internal/architecture/graph/offline).
import { expect, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test } from './support/architecture-site';

const exact = { exact: true };

/** Exports the page with every part, and returns the path of the downloaded file. */
async function exportPage(page: Page, path: string): Promise<string> {
  await page.locator('.archb-tools').getByRole('button', { name: 'Export', ...exact }).click();
  await page.getByRole('menuitem', { name: /^Page for any browser/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Export a page for any browser', ...exact });
  const [download] = await Promise.all([page.waitForEvent('download'), dialog.getByRole('button', { name: 'Export page', ...exact }).click()]);
  await expect(dialog).toBeHidden();
  await download.saveAs(path);
  return path;
}

/** The camera of the map: the move and the zoom of the picture. */
async function camera(page: Page): Promise<{ x: number; y: number; k: number }> {
  const transform = await page.locator('.world').evaluate((el) => (el as HTMLElement).style.transform);
  const m = /translate\((-?[\d.]+)px, (-?[\d.]+)px\) scale\(([\d.]+)\)/.exec(transform);
  expect(m, transform).not.toBeNull();
  return { x: Number(m![1]), y: Number(m![2]), k: Number(m![3]) };
}

test('the exported page pans, zooms, filters, switches to technical detail, shows definitions and keeps its place offline', async ({ page, site, browser }, info) => {
  await page.goto(site.page(sample.saved.id));
  await expect(page.locator('.archb-card[data-id="a:web"]')).toBeVisible();
  const file = await exportPage(page, info.outputPath('dockside.html'));
  const address = 'file://' + file;

  // A browser without a network opens the file. Every request that the page makes is counted.
  const context = await browser.newContext({ viewport: page.viewportSize()!, offline: true });
  const requests: string[] = [];
  context.on('request', (request) => requests.push(request.url()));
  const offline = await context.newPage();
  const errors: string[] = [];
  offline.on('pageerror', (error) => errors.push(error.message));
  await offline.goto(address);
  const map = offline.getByRole('region', { name: 'Map', ...exact });
  const inside = offline.getByRole('group', { name: 'Inside Dockside', ...exact });
  await expect(inside.locator('.card')).toHaveCount(9);
  await expect(offline.getByRole('group', { name: 'Outside, used by Dockside', ...exact }).locator('.card[data-id="t:import_jobs"]')).toBeAttached();
  await expect(offline.locator('.link[data-from="a:web"][data-to="a:server"]')).toHaveAttribute('data-crosses', 'true');

  // Zoom: the buttons step the zoom, a wheel with the Control key zooms around the pointer, and Fit shows the whole picture.
  const zoom = offline.getByRole('group', { name: 'Zoom', ...exact });
  const percent = zoom.locator('.num');
  const opened = await camera(offline);
  await zoom.getByRole('button', { name: 'Zoom in', ...exact }).click();
  const zoomedIn = await camera(offline);
  expect(zoomedIn.k).toBeGreaterThan(opened.k);
  await expect(percent).toHaveText(Math.round(zoomedIn.k * 100) + '%');
  await zoom.getByRole('button', { name: 'Zoom out', ...exact }).click();
  await zoom.getByRole('button', { name: 'Zoom out', ...exact }).click();
  expect((await camera(offline)).k).toBeLessThan(zoomedIn.k);
  await map.scrollIntoViewIfNeeded();
  const box = (await map.boundingBox())!;
  await offline.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  const beforeWheel = await camera(offline);
  await offline.keyboard.down('Control');
  await offline.mouse.wheel(0, -300);
  await offline.keyboard.up('Control');
  await expect.poll(async () => (await camera(offline)).k).toBeGreaterThan(beforeWheel.k);
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  const fitted = await camera(offline);
  await expect(percent).toHaveText(Math.round(fitted.k * 100) + '%');

  // Pan: a drag moves the picture with the pointer, and a wheel without a key moves it too.
  await offline.mouse.move(box.x + 12, box.y + 12);
  await offline.mouse.down();
  await offline.mouse.move(box.x + 52, box.y + 42, { steps: 5 });
  await offline.mouse.up();
  const dragged = await camera(offline);
  expect([Math.round(dragged.x - fitted.x), Math.round(dragged.y - fitted.y), dragged.k]).toEqual([40, 30, fitted.k]);
  await offline.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await offline.mouse.wheel(0, 20);
  await expect.poll(async () => Math.round((await camera(offline)).y)).toBe(Math.round(dragged.y) - 20);
  // A drag that starts on a card moves the picture and does not choose the card.
  const card = inside.locator('.card[data-id="a:web"]');
  const at = (await card.boundingBox())!;
  const before = await camera(offline);
  await offline.mouse.move(at.x + at.width / 2, at.y + at.height / 2);
  await offline.mouse.down();
  await offline.mouse.move(at.x + at.width / 2 + 30, at.y + at.height / 2, { steps: 4 });
  await offline.mouse.up();
  expect(Math.round((await camera(offline)).x - before.x)).toBe(30);
  await expect(card).not.toHaveAttribute('data-selected', 'true');

  // Each filter: a kind of link hides its arrows, a status hides its cards, and Show everything brings them back.
  await offline.getByRole('button', { name: /^Filters/ }).click();
  const filters = offline.getByRole('group', { name: 'Filters of the map', ...exact });
  const kinds = filters.getByRole('group', { name: 'Kinds of link', ...exact }).getByRole('checkbox');
  const kindWords = await kinds.evaluateAll((boxes) => boxes.map((b) => (b as HTMLInputElement).value));
  expect(kindWords).toEqual(expect.arrayContaining(['import', 'call', 'http', 'store_read', 'store_write', 'queue']));
  let seen = 0;
  for (const word of kindWords) {
    const arrows = offline.locator(`.link[data-kinds~="${word}"]`);
    seen += await arrows.count();
    await filters.locator(`input[value="${word}"]`).uncheck();
    await expect(arrows).toHaveCount(0);
    await expect(offline.getByRole('button', { name: /^Filters/ })).toContainText('1');
    await filters.locator(`input[value="${word}"]`).check();
  }
  expect(seen, 'The system view draws arrows of the kinds that the filters offer.').toBeGreaterThan(0);
  await expect(offline.locator('.link[data-kinds~="http"]')).not.toHaveCount(0);
  const statuses = filters.getByRole('group', { name: 'Cards by status', ...exact }).getByRole('checkbox');
  const statusWords = await statuses.evaluateAll((boxes) => boxes.map((b) => (b as HTMLInputElement).value));
  expect(statusWords).toEqual(expect.arrayContaining(['shipped', 'legacy', 'test', 'tooling']));
  for (const word of statusWords) {
    await filters.locator(`input[value="${word}"]`).uncheck();
    await expect(offline.locator(`.card[data-status="${word}"]`)).toHaveCount(0);
    await filters.locator(`input[value="${word}"]`).check();
  }
  await expect(inside.locator('.card[data-status="legacy"]')).toHaveCount(1);
  await filters.locator('input[value="legacy"]').uncheck();
  await filters.locator('input[value="queue"]').uncheck();
  await expect(inside.locator('.card')).toHaveCount(8);
  await filters.getByRole('button', { name: 'Show everything', ...exact }).click();
  await expect(inside.locator('.card')).toHaveCount(9);
  await expect(offline.locator('.link[data-kinds~="queue"]')).not.toHaveCount(0);

  // Technical detail: the cards show the sentence in developer terms, the details say it, and the links get developer names.
  const website = inside.locator('.card[data-id="a:web"] .card-summary');
  await expect(website).toHaveText('The screens that the shop team uses in a browser.');
  await expect(offline.getByRole('list', { name: 'Connections on this board', ...exact })).toContainText('Web requests');
  await filters.getByRole('checkbox', { name: 'Technical detail', ...exact }).check();
  await expect(website).toHaveText(/^A Preact single-page application built with Vite/);
  await expect(website).toHaveAttribute('data-technical', 'true');
  await expect(offline.getByRole('list', { name: 'Connections on this board', ...exact })).toContainText('HTTP requests');
  await expect(filters.getByRole('checkbox', { name: 'HTTP requests', ...exact })).toBeChecked();
  await offline.keyboard.press('Escape');
  await expect(filters).toBeHidden();
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  await inside.locator('.card[data-id="a:web"] .card-main').click();
  await expect(offline.getByRole('complementary', { name: 'Details of Website', ...exact })).toContainText('In developer terms: A Preact single-page application');

  // Definitions: a file lists its definitions, and one opens the board of the file with the definition chosen.
  await offline.getByRole('searchbox', { name: 'Search the map', ...exact }).fill('import handlers');
  await offline.getByRole('region', { name: 'Search results', ...exact }).getByRole('button', { name: /^Import handlers/ }).click();
  const handlers = offline.getByRole('complementary', { name: 'Details of Import handlers', ...exact });
  const definitions = handlers.getByRole('list', { name: 'Definitions', ...exact });
  await expect(definitions.getByRole('button', { name: /^handleApprove/ })).toContainText('function · line');
  await definitions.getByRole('button', { name: /^handleApprove/ }).click();
  const crumbs = offline.getByRole('navigation', { name: 'Path from the system view', ...exact });
  await expect(crumbs.getByRole('button').last()).toHaveText('Import handlers');
  const approve = offline.locator('.card[data-id="s:server/http/imports.go#handleApprove"]');
  await expect(approve).toHaveAttribute('data-selected', 'true');
  await expect(approve).toHaveAttribute('data-kind', 'symbol');
  await expect(offline.getByRole('group', { name: 'Inside Import handlers', ...exact }).locator('.card[data-kind="symbol"]')).not.toHaveCount(0);
  const definition = offline.getByRole('complementary', { name: 'Details of handleApprove', ...exact });
  await expect(definition).toContainText('Definition: function');
  await expect(definition).toContainText(/server\/http\/imports\.go:\d+/);

  // The kept place: the board, the chosen definition, a hidden kind of link, technical detail, and a moved and zoomed camera.
  await offline.getByRole('button', { name: /^Filters/ }).click();
  await filters.locator('input[value="import"]').uncheck();
  await offline.keyboard.press('Escape');
  await zoom.getByRole('button', { name: 'Zoom in', ...exact }).click();
  await map.scrollIntoViewIfNeeded();
  const mapBox = (await map.boundingBox())!;
  await offline.mouse.move(mapBox.x + 12, mapBox.y + 12);
  await offline.mouse.down();
  await offline.mouse.move(mapBox.x + 40, mapBox.y + 30, { steps: 4 });
  await offline.mouse.up();
  await expect.poll(() => new URL(offline.url()).hash).toContain('v=');
  const kept = await camera(offline);
  const hash = new URL(offline.url()).hash;
  const place = new URLSearchParams(hash.slice(1));
  expect([place.get('at'), place.get('item'), place.get('hk'), place.get('tech')]).toEqual(['f:server/http/imports.go', 's:server/http/imports.go#handleApprove', 'import', '1']);
  const reopened = async (target: Page) => {
    await expect(target.getByRole('navigation', { name: 'Path from the system view', ...exact }).getByRole('button').last()).toHaveText('Import handlers');
    await expect(target.locator('.card[data-id="s:server/http/imports.go#handleApprove"]')).toHaveAttribute('data-selected', 'true');
    await expect(target.getByRole('complementary', { name: 'Details of handleApprove', ...exact })).toBeVisible();
    await expect(target.getByRole('button', { name: /^Filters/ })).toContainText('1');
    expect(await camera(target)).toEqual(kept);
    await target.getByRole('button', { name: /^Filters/ }).click();
    await expect(target.getByRole('checkbox', { name: 'Technical detail', ...exact })).toBeChecked();
    await expect(target.locator('input[value="import"]')).not.toBeChecked();
    await target.keyboard.press('Escape');
  };
  await offline.reload();
  expect(new URL(offline.url()).hash).toBe(hash);
  await reopened(offline);
  // A copy of the address in another tab opens the same place.
  const copy = await context.newPage();
  await copy.goto(address + hash);
  await reopened(copy);
  await copy.close();

  // A playing flow keeps its step through a reload.
  await offline.getByRole('group', { name: /^Flows/ }).getByRole('button', { name: /^Approve an import/ }).click();
  const flow = offline.getByRole('region', { name: 'Flow: Approve an import', ...exact });
  await flow.getByRole('button', { name: 'Next', ...exact }).click();
  await flow.getByRole('button', { name: 'Next', ...exact }).click();
  await expect(flow).toContainText('Step 3 of 10');
  await expect.poll(() => new URLSearchParams(new URL(offline.url()).hash.slice(1)).get('step')).toBe('3');
  await offline.reload();
  await expect(offline.getByRole('region', { name: 'Flow: Approve an import', ...exact })).toContainText('Step 3 of 10');
  await expect(offline.locator('.card[data-mark="current"]')).toHaveCount(1);

  // Nothing left the page, and nothing on it links to a file of the computer or to a source file.
  expect(errors).toEqual([]);
  expect(requests.length).toBeGreaterThan(0);
  expect(requests.filter((url) => url.split('#')[0] !== address), 'The page asks nothing of a network or of another file.').toEqual([]);
  expect(await offline.locator('a, link, img, iframe, object, embed, script[src], [href], [src]').count()).toBe(0);
  const named = await offline.evaluate(() => [...document.querySelectorAll('*')].flatMap((el) => [...el.attributes].map((a) => a.value)).filter((v) => /file:|https?:/.test(v)));
  expect(named).toEqual([]);
  expect(await offline.locator('body').innerText()).not.toMatch(/file:|https?:\/\//);
  await context.close();
});
