// The arrows of the page for any browser have their own lanes, opened from the disk with the network blocked.
//
// The page is written by the mock server with the shell, the style and the viewer of the Go server
// (src/server/internal/architecture/graph/offline), from a small graph made for this test. Hub and Ledger use each
// other, so the map holds the reciprocal pair Hub → Ledger and Ledger → Hub, and Hub has three departures. On the
// system view the pair stands between two columns. On the Recent work board both cards stand in one column, so the
// pair bends out on the right. Each click point is taken from the drawn line of the arrow, never chosen by hand.
import { mkdirSync, writeFileSync } from 'node:fs';
import { dirname } from 'node:path';
import { expect, test, type Page } from '@playwright/test';
import { renderPage } from '../../../mock-server/src/architecture-page';
import type { PageData } from '../../../mock-server/src/architecture-page-data';

const exact = { exact: true };

const data: PageData = {
  v: 2, title: 'Harbour', revision: 'abc123', contents: { flows: false, notes: false, recent: true, health: false },
  items: [
    { id: 's:harbour', k: 'system', p: -1, l: 'Harbour' },
    { id: 'a:hub', k: 'area', p: 0, l: 'Hub', s: 'Takes the orders.' },
    { id: 'a:ledger', k: 'area', p: 0, l: 'Ledger', s: 'Keeps the books.' },
    { id: 'a:mail', k: 'area', p: 0, l: 'Mail', s: 'Sends the receipts.' },
    { id: 'a:search', k: 'area', p: 0, l: 'Search', s: 'Finds old orders.' },
  ],
  links: [
    [1, 2, 'call', 2, 0, 0],
    [2, 1, 'message', 1, 1, 0],
    [1, 3, 'http', 1, 0, 0],
    [1, 4, 'import', 3, 0, 0],
  ],
  tour: [], flows: [], screens: [],
  changes: [{ i: 1, f: 'hub/orders.go', c: 'modified', w: 1 }, { i: 2, f: 'ledger/books.go', c: 'modified', w: 1 }],
  work: [{ id: 't1', l: '1', t: 'Book each order' }],
  findings: [],
};

/** One arrow: its ends as the cards name them, and the kinds that its details list. */
interface Arrow { from: string; to: string; title: string; kinds: string }
const HUB_LEDGER: Arrow = { from: 'a:hub', to: 'a:ledger', title: 'Hub → Ledger', kinds: 'Calls 2' };
const LEDGER_HUB: Arrow = { from: 'a:ledger', to: 'a:hub', title: 'Ledger → Hub', kinds: 'Messages 1' };
const HUB_MAIL: Arrow = { from: 'a:hub', to: 'a:mail', title: 'Hub → Mail', kinds: 'Web requests 1' };

const hit = (page: Page, a: Arrow) => page.locator(`.link-hit[data-from="${a.from}"][data-to="${a.to}"]`);

/** The point on the screen at the middle of the line of an arrow, and what lies on top there. */
async function middle(page: Page, a: Arrow): Promise<{ x: number; y: number; top: string; hits: number }> {
  await expect(hit(page, a)).toHaveCount(1);
  return hit(page, a).evaluate((path) => {
    const line = path as SVGPathElement, m = line.getScreenCTM()!, p = line.getPointAtLength(line.getTotalLength() / 2);
    const x = m.a * p.x + m.c * p.y + m.e, y = m.b * p.x + m.d * p.y + m.f;
    const under = document.elementsFromPoint(x, y), top = under[0];
    const name = top instanceof SVGPathElement && top.classList.contains('link-hit') ? `${top.dataset.from}>${top.dataset.to}` : (top?.className.toString() ?? '');
    return { x, y, top: name, hits: under.filter((e) => e.classList.contains('link-hit')).length };
  });
}

/**
 * The smallest distance on the screen between the lines of two arrows, over the points of both that stand further
 * than `margin` pixels of the map from every card, and the width of a hit stroke on the screen.
 */
async function laneGap(page: Page, a: Arrow, b: Arrow, margin: number): Promise<{ gap: number; stroke: number }> {
  return page.evaluate(({ a, b, margin }) => {
    const pick = (x: Arrow) => document.querySelector(`.link-hit[data-from="${x.from}"][data-to="${x.to}"]`) as SVGPathElement;
    const first = pick(a), second = pick(b), m = first.getScreenCTM()!;
    const cards = [...document.querySelectorAll('.card')].map((c) => c.getBoundingClientRect());
    const far = (x: number, y: number) => cards.every((r) => {
      const dx = Math.max(r.left - x, 0, x - r.right), dy = Math.max(r.top - y, 0, y - r.bottom);
      return dx * dx + dy * dy >= (margin * m.a) ** 2;
    });
    const points = (line: SVGPathElement) => {
      const out: [number, number][] = [], length = line.getTotalLength();
      for (let at = 0; at <= length; at += 1) {
        const p = line.getPointAtLength(at), x = m.a * p.x + m.c * p.y + m.e, y = m.b * p.x + m.d * p.y + m.f;
        if (far(x, y)) out.push([x, y]);
      }
      return out;
    };
    const one = points(first), two = points(second);
    let gap = Infinity;
    for (const p of one) for (const q of two) gap = Math.min(gap, Math.hypot(p[0] - q[0], p[1] - q[1]));
    return { gap, stroke: parseFloat(getComputedStyle(first).strokeWidth) * m.a };
  }, { a, b, margin });
}

/** Clicks the middle of the arrow's own lane, and reads its details and the menu of a right click there. */
async function chooseOnItsLane(page: Page, a: Arrow): Promise<void> {
  const at = await middle(page, a);
  expect(at.top, `The middle of ${a.title} lies on its own lane.`).toBe(`${a.from}>${a.to}`);
  expect(at.hits, `No other arrow lies under the middle of ${a.title}.`).toBe(1);
  await page.mouse.click(at.x, at.y);
  const details = page.getByRole('complementary', { name: `Connection ${a.title}`, ...exact });
  await expect(details).toBeVisible();
  const ends = details.getByRole('list', { name: 'Ends', ...exact }).getByRole('listitem');
  await expect(ends).toHaveText([new RegExp('^' + a.title.split(' → ')[0] + 'From'), new RegExp('^' + a.title.split(' → ')[1] + 'To')]);
  await expect(details.locator('dt', { hasText: 'Kinds' }).locator('xpath=following-sibling::dd[1]')).toHaveText(a.kinds);
  await expect(page.locator(`.link[data-from="${a.from}"][data-to="${a.to}"]`)).toHaveAttribute('data-selected', 'true');
  await page.mouse.click(at.x, at.y, { button: 'right' });
  const menu = page.getByRole('menu', { name: `Actions of ${a.title}`, ...exact });
  await expect(menu).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(menu).toBeHidden();
}

test('reciprocal arrows of the exported page have their own lanes and the departures of a card fan out, offline', async ({ browser, page }, info) => {
  const file = info.outputPath('harbour.html');
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, renderPage(data));
  const address = 'file://' + file;

  const context = await browser.newContext({ viewport: page.viewportSize()!, offline: true });
  const requests: string[] = [];
  context.on('request', (request) => requests.push(request.url()));
  const offline = await context.newPage();
  const errors: string[] = [];
  offline.on('pageerror', (error) => errors.push(error.message));
  await offline.goto(address);
  await expect(offline.locator('.card[data-id="a:hub"]')).toBeVisible();
  await offline.getByRole('region', { name: 'Map', ...exact }).scrollIntoViewIfNeeded();
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();

  // ---- The system view: Hub and Ledger stand in two columns, and the pair runs between them.
  // Away from the cards, the hit strokes of the two directions do not overlap.
  const flat = await laneGap(offline, HUB_LEDGER, LEDGER_HUB, 4);
  expect(flat.gap, 'The two lanes stay apart by more than a hit stroke.').toBeGreaterThan(flat.stroke);
  await chooseOnItsLane(offline, HUB_LEDGER);
  await chooseOnItsLane(offline, LEDGER_HUB);

  // The three departures of Hub and the arrival from Ledger leave and reach Hub at four points of its side.
  const ends = await offline.evaluate(() => {
    const out: number[] = [];
    for (const line of document.querySelectorAll<SVGPathElement>('.link')) {
      if (line.dataset.from === 'a:hub') out.push(line.getPointAtLength(0).y);
      if (line.dataset.to === 'a:hub') out.push(line.getPointAtLength(line.getTotalLength()).y);
    }
    return out.sort((a, b) => a - b);
  });
  expect(ends).toHaveLength(4);
  for (let n = 1; n < ends.length; n++) expect(ends[n]! - ends[n - 1]!, 'The ends on the side of Hub stand apart.').toBeGreaterThanOrEqual(14);
  await chooseOnItsLane(offline, HUB_MAIL);

  // The list of connections still chooses either direction.
  const list = offline.getByRole('list', { name: 'Connections on this board', ...exact });
  await list.locator('li[data-from="a:ledger"][data-to="a:hub"]').getByRole('button').click();
  await expect(offline.getByRole('complementary', { name: `Connection ${LEDGER_HUB.title}`, ...exact })).toBeVisible();

  // ---- The Recent work board: Hub and Ledger stand in one column, and the pair bends out on the right.
  await offline.goto(address + '#rw=1');
  await expect(offline.getByRole('region', { name: 'Recent work board', ...exact })).toBeVisible();
  await offline.getByRole('region', { name: 'Map', ...exact }).scrollIntoViewIfNeeded();
  await offline.getByRole('button', { name: 'Fit', ...exact }).click();
  const hub = await offline.locator('.card[data-id="a:hub"]').boundingBox(), ledger = await offline.locator('.card[data-id="a:ledger"]').boundingBox();
  expect(Math.abs(hub!.x - ledger!.x), 'Hub and Ledger stand in one column.').toBeLessThan(1);
  const bent = await laneGap(offline, HUB_LEDGER, LEDGER_HUB, 4);
  expect(bent.gap, 'The two bends stay apart by more than a hit stroke.').toBeGreaterThan(bent.stroke);
  await chooseOnItsLane(offline, HUB_LEDGER);
  await chooseOnItsLane(offline, LEDGER_HUB);

  expect(errors).toEqual([]);
  expect(requests.filter((url) => url !== address && url !== address + '#rw=1')).toEqual([]);
  await context.close();
});
