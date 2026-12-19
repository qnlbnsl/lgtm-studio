// Several repositories viewed together: a person chooses another repository on the Architecture page, and the page
// draws the chosen repositories on the canvas of the board. The person pans and zooms it, reads the inferred arrow where
// a call of one repository meets what another answers, opens the group of a repository, and goes on into the board of a
// repository from there.
//
// The website is the real build, and the server is the sample workspace of the mock server (see
// support/architecture-site.ts). `dockside` and `notices` hold saved graphs from the start. Approval in Dockside sends
// POST /notices, which only the Notices service answers, and the website of Dockside calls the remote procedure
// /notices.v1.NoticeService/ListNotices, which only the Notices service handles. `fieldnotes` has no graph.
// Dockside and Notices both hold the file store/db.go, named Database connection. The search spec also saves the graph
// of `dockside-new`, which holds the same file, and never chooses it.
// The specs run in the desktop project and in the phone project.
import { expect, type CDPSession, type Page } from '@playwright/test';
import { architectureSample as sample, architectureTest as test, shot } from './support/architecture-site';

const exact = { exact: true };
const arch = (page: Page) => page.locator('section.arch');
const card = (page: Page, id: string) => page.locator(`.archb-card[data-id="${id}"]`);
const repository = (id: string) => `repository ${id}`;
const part = (repositoryId: string, cardId: string) => `${repositoryId} ${cardId}`;
const arrow = (page: Page, from: string, to: string) => page.locator(`.archb-link[data-from="${from}"][data-to="${to}"]`);
const place = (page: Page) => new URL('http://page' + new URL(page.url()).hash.slice(1)).searchParams;
const percent = (page: Page) => page.locator('.archb-zoom .num');

type Point = { x: number; y: number };
type Camera = { x: number; y: number; k: number };

/** The camera of the canvas, read from the transform of the picture. */
async function camera(page: Page): Promise<Camera> {
  return page.locator('.archb-world').evaluate((el) => {
    const m = new DOMMatrixReadOnly(getComputedStyle(el).transform);
    return { x: m.e, y: m.f, k: m.a };
  });
}
/** Waits until the camera stands still, and returns it. */
async function settled(page: Page): Promise<Camera> {
  let before = await camera(page);
  for (let i = 0; i < 40; i++) {
    await page.waitForTimeout(80);
    const now = await camera(page);
    if (now.x === before.x && now.y === before.y && now.k === before.k) return now;
    before = now;
  }
  throw new Error('The camera of the canvas did not stand still.');
}
/** A point of the window over no card and no arrow, from which a move by (dx, dy) stays inside the window. */
async function backgroundPoint(page: Page, dx: number, dy: number): Promise<Point> {
  const point = await page.evaluate(([dx, dy]) => {
    const view = document.querySelector('.archb-scroll')!.getBoundingClientRect();
    const inside = (x: number, y: number) => x > view.left + 8 && x < view.right - 8 && y > view.top + 8 && y < view.bottom - 8;
    const free = (x: number, y: number) => {
      const el = document.elementFromPoint(x, y);
      return !!el && !!el.closest('.archb-scroll') && !el.closest('button, a, .archb-link-hit, .archb-card, .archb-tip');
    };
    const cx = (view.left + view.right) / 2, cy = (view.top + view.bottom) / 2;
    for (let r = 0; r < Math.max(view.width, view.height); r += 12) {
      for (let a = 0; a < 16; a++) {
        const x = cx + r * Math.cos(a * Math.PI / 8), y = cy + r * Math.sin(a * Math.PI / 8);
        if (inside(x, y) && inside(x + dx, y + dy) && free(x, y)) return { x: Math.round(x), y: Math.round(y) };
      }
    }
    return null;
  }, [dx, dy] as const);
  expect(point, 'The window shows some background.').not.toBeNull();
  return point!;
}
/** A point of an arrow that no card covers. */
async function arrowPoint(page: Page, from: string, to: string): Promise<Point> {
  const point = await page.evaluate(([from, to]) => {
    const g = [...document.querySelectorAll<SVGGElement>('.archb-link')].find((one) => one.dataset.from === from && one.dataset.to === to);
    const path = g?.querySelector<SVGPathElement>('.archb-link-hit');
    const m = path?.getScreenCTM();
    if (!path || !m) return null;
    const length = path.getTotalLength();
    for (const f of [0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8]) {
      const p = path.getPointAtLength(length * f);
      const x = Math.round(m.a * p.x + m.c * p.y + m.e), y = Math.round(m.b * p.x + m.d * p.y + m.f);
      if (document.elementFromPoint(x, y) === path) return { x, y };
    }
    return null;
  }, [from, to] as const);
  expect(point, `The arrow from ${from} to ${to} can be pressed.`).not.toBeNull();
  return point!;
}
async function choose(page: Page, name: string): Promise<void> {
  await arch(page).getByRole('button', { name: 'View with…', ...exact }).click();
  await page.getByRole('menuitemradio', { name }).click();
}
async function fit(page: Page): Promise<Camera> {
  await page.getByRole('button', { name: 'Fit', ...exact }).click();
  return settled(page);
}

test('a person views two repositories on one canvas, reads the arrow between them, and drills into a group and on into a board', async ({ page, site }, info) => {
  await page.goto(site.page(sample.saved.id));
  await expect(card(page, 'a:web')).toBeVisible();
  // Nothing is combined by default.
  expect(site.calls()).not.toContain('GetArchitectureSystem');

  await choose(page, sample.notices.name);
  expect(place(page).get('with')).toBe(sample.notices.id);

  // One card for each repository, on the canvas of the board, and one inferred arrow from Dockside to Notices.
  const dockside = card(page, repository(sample.saved.id)), notices = card(page, repository(sample.notices.id));
  await expect(dockside).toBeVisible();
  await expect(notices).toBeVisible();
  await expect(dockside).toContainText(sample.saved.name);
  await expect(notices).toContainText('Notice requests');
  const between = arrow(page, repository(sample.saved.id), repository(sample.notices.id));
  await expect(between).toHaveCount(1);
  await expect(between).toHaveAttribute('data-basis', 'inferred');
  await expect(page.locator('.archb-linklist button')).toHaveCount(1);
  const named = page.locator('.archb-linklist button');
  await expect(named).toHaveAttribute('aria-label', new RegExp(`^Link from ${sample.saved.name.replace(/[()]/g, '\\$&')} to ${sample.notices.name.replace(/[()]/g, '\\$&')}`));
  for (const words of ['2 connections', 'Web requests 1', 'Remote calls 1', 'Inferred']) await expect(named).toHaveAttribute('aria-label', new RegExp(words));
  await shot(page, info, 'architecture-system-canvas');

  // The arrow opens the calls that it gathers: the web request and the remote procedure call, each inferred, each with
  // the place of the call in Dockside.
  const at = await arrowPoint(page, repository(sample.saved.id), repository(sample.notices.id));
  await page.mouse.click(at.x, at.y);
  const panel = page.locator('.archb-panel.archb-connection');
  await expect(panel).toBeVisible();
  await expect(panel).toContainText('/notices.v1.NoticeService/ListNotices');
  await expect(panel).toContainText('Both repositories name the procedure /notices.v1.NoticeService/ListNotices.');
  await expect(panel).toContainText('POST ${NOTICES_URL}/notices');
  await expect(panel).toContainText('web/src/api/imports.ts');
  await expect(panel).toContainText('server/imports/approve.go');
  await expect(panel.locator('.archb-one')).toHaveCount(2);
  await expect(page.locator('.archb-link.selected')).toHaveCount(1);
  await shot(page, info, 'architecture-system-arrow');
  await panel.getByRole('button', { name: 'Close link', ...exact }).click();
  await expect(panel).toHaveCount(0);

  // The canvas zooms and pans like the board of one repository.
  const fitted = await fit(page);
  await page.getByRole('button', { name: 'Zoom in', ...exact }).click();
  const zoomed = await settled(page);
  expect(zoomed.k).toBeGreaterThan(fitted.k);
  await expect(percent(page)).toHaveText(`${Math.round(zoomed.k * 100)}%`);
  const from = await backgroundPoint(page, -60, -40);
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x - 30, from.y - 20, { steps: 4 });
  await page.mouse.move(from.x - 60, from.y - 40, { steps: 4 });
  await page.mouse.up();
  const panned = await settled(page);
  expect(Math.abs(panned.x - zoomed.x + 60)).toBeLessThanOrEqual(2);
  expect(Math.abs(panned.y - zoomed.y + 40)).toBeLessThanOrEqual(2);
  expect(panned.k).toBe(zoomed.k);
  await expect(page.locator('.archb-panel')).toHaveCount(0);

  // Opening the Notices repository shows its group: its own cards in its frame, and the cards of Dockside that call it.
  await fit(page);
  await notices.getByRole('button', { name: `Open ${sample.notices.name}`, ...exact }).click();
  expect(place(page).get('group')).toBe(sample.notices.id);
  await expect(page.locator('.archb-frame-title')).toHaveText(sample.notices.name);
  await expect(card(page, part(sample.notices.id, 'a:api'))).toHaveAttribute('data-group', 'inside');
  await expect(card(page, part(sample.notices.id, 'a:mail'))).toHaveAttribute('data-group', 'inside');
  await expect(card(page, part(sample.saved.id, 'a:server'))).toHaveAttribute('data-group', 'usedBy');
  await expect(card(page, part(sample.saved.id, 'a:web'))).toHaveAttribute('data-group', 'usedBy');
  await expect(card(page, part(sample.saved.id, 'a:server'))).toContainText(`Server · ${sample.saved.name}`);
  await expect(arrow(page, part(sample.saved.id, 'a:server'), part(sample.notices.id, 'a:api'))).toHaveAttribute('data-basis', 'inferred');
  await expect(arrow(page, part(sample.saved.id, 'a:web'), part(sample.notices.id, 'a:api'))).toHaveAttribute('data-basis', 'inferred');
  await shot(page, info, 'architecture-system-group');

  // Up returns to the overview.
  await arch(page).locator('.archb-up').click();
  await expect(dockside).toBeVisible();
  expect(place(page).get('group')).toBeNull();

  // A third repository without a graph is named as missing, and nothing is analysed for it.
  await choose(page, sample.small.name);
  await expect(card(page, repository(sample.small.id))).toContainText('No saved graph');
  await expect(card(page, repository(sample.small.id)).locator('.archb-card-open')).toHaveCount(0);
  expect(site.control.jobs()).toHaveLength(0);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');

  // Back to Dockside alone, its own board is as before: the request stays unanswered inside Dockside.
  await arch(page).getByRole('button', { name: `Show ${sample.saved.name} alone`, ...exact }).click();
  await expect(card(page, 'a:web')).toBeVisible();
  await expect(card(page, 'a:api')).toHaveCount(0);
  expect(place(page).get('with')).toBeNull();

  // From the group of Dockside, the card of Notices that Dockside calls opens the board of its own repository.
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}&group=${sample.saved.id}`));
  const called = card(page, part(sample.notices.id, 'a:api'));
  await expect(called).toHaveAttribute('data-group', 'uses');
  await called.locator('.archb-card-open').click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.notices.id}/design/architecture\\?at=a%3Aapi`));
  await expect(page.locator('.archb-crumbs').getByText('Notice requests')).toBeVisible();
  // The board keeps the combined view that it came from, with its group, and leads back to it.
  expect([place(page).get('combined'), place(page).get('cgroup')]).toEqual([`${sample.saved.id},${sample.notices.id}`, sample.saved.id]);
  await page.locator('[data-combined-back]').click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.saved.id}/design/architecture\\?with=${sample.notices.id}&group=${sample.saved.id}$`));
  await expect(card(page, part(sample.notices.id, 'a:api'))).toHaveAttribute('data-group', 'uses');
  expect(site.control.jobs()).toHaveLength(0);
});

test('a card of the combined view shows what it is and opens the board of its repository', async ({ page, site }) => {
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}`));
  const notices = card(page, repository(sample.notices.id));
  await notices.locator('.archb-card-main').click();
  const details = page.locator('.archb-panel.arch-system-card');
  await expect(details).toBeVisible();
  await expect(details).toContainText('Notice requests, Mail sender');
  await details.getByRole('button', { name: `Open the board of ${sample.notices.name}`, ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.notices.id}/design/architecture\\?combined=${sample.saved.id}%2C${sample.notices.id}$`));
  await expect(card(page, 'a:api')).toBeVisible();
  await expect(page.locator('[data-combined-back]')).toHaveText(`Back to ${sample.saved.name} + ${sample.notices.name}`);
});

test('a search of the combined view finds the same file in each chosen repository, opens each in its own board, and leads back', async ({ page, site }, info) => {
  // A third repository holds the same file in a saved graph of its own, and is not chosen.
  site.control.saveSample(sample.fresh.id);
  const combined = `${sample.saved.id},${sample.notices.id}`;
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}`));
  await expect(card(page, repository(sample.notices.id))).toBeVisible();
  const before = site.control.calls.length;

  const box = arch(page).locator('[data-archb-search]');
  // The hits of the file itself, whose title is its name. The symbols inside the file are hits of their own.
  const hits = page.locator('.archb-search-pop [role="option"]').filter({ has: page.locator('b').getByText('Database connection', exact) });
  const search = async () => {
    await box.fill('store/db.go');
    await expect(hits).toHaveCount(2);
  };
  await search();
  // Every hit names its repository. The repository that is not chosen never appears.
  await expect(hits.nth(0)).toContainText(sample.saved.name);
  await expect(hits.nth(1)).toContainText(sample.notices.name);
  await expect(page.locator('.archb-search-pop')).not.toContainText(sample.fresh.name);
  const searched = site.control.calls.slice(before).filter((call) => call.method === 'SearchArchitecture').map((call) => call.repositoryId);
  expect(searched.sort()).toEqual([sample.saved.id, sample.notices.id].sort());
  await shot(page, info, 'architecture-system-search');

  // The hit of Notices opens the board of Notices at the file, inside the combined context.
  await hits.filter({ hasText: sample.notices.name }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.notices.id}/design/architecture\\?`));
  expect([place(page).get('item'), place(page).get('combined')]).toEqual(['f:store/db.go', combined]);
  const back = page.locator('[data-combined-back]');
  await expect(back).toHaveText(`Back to ${sample.saved.name} + ${sample.notices.name}`);
  await expect(card(page, 'f:store/db.go')).toHaveClass(/selected/);
  await expect(card(page, 'f:store/db.go')).toContainText('Database connection');
  const atNotices = page.url();
  await shot(page, info, 'architecture-system-search-hit');

  // A reload and a copied address return to the same place, with the same repositories chosen.
  await page.reload();
  await expect(card(page, 'f:store/db.go')).toHaveClass(/selected/);
  await expect(back).toBeVisible();
  expect(page.url()).toBe(atNotices);

  // The browser's back returns to the combined view, and forward to the board of Notices again.
  await page.goBack();
  await expect(card(page, repository(sample.notices.id))).toBeVisible();
  expect(place(page).get('with')).toBe(sample.notices.id);
  await page.goForward();
  await expect(card(page, 'f:store/db.go')).toHaveClass(/selected/);
  expect(page.url()).toBe(atNotices);

  // The visible way back opens the combined overview, and the hit of Dockside opens the board of Dockside at its own file.
  await back.click();
  await expect(card(page, repository(sample.saved.id))).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.saved.id}/design/architecture\\?with=${sample.notices.id}$`));
  await search();
  await hits.filter({ hasText: sample.saved.name }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.saved.id}/design/architecture\\?`));
  expect([place(page).get('item'), place(page).get('combined'), place(page).get('with')]).toEqual(['f:store/db.go', combined, null]);
  await expect(card(page, 'f:store/db.go')).toHaveClass(/selected/);
  await expect(card(page, 'f:store/db.go')).toContainText('Database connection');

  // From an open group, the hit keeps the group, and the way back returns to it.
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}&group=${sample.notices.id}`));
  await expect(page.locator('.archb-frame-title')).toHaveText(sample.notices.name);
  await search();
  await hits.filter({ hasText: sample.notices.name }).click();
  expect([place(page).get('combined'), place(page).get('cgroup')]).toEqual([combined, sample.notices.id]);
  await back.click();
  await expect(page.locator('.archb-frame-title')).toHaveText(sample.notices.name);
  expect(place(page).get('group')).toBe(sample.notices.id);

  // The search only read: nothing was analysed, and no conversation was asked.
  expect(site.control.jobs()).toHaveLength(0);
  expect(site.calls()).not.toContain('StartArchitectureAnalysis');
  expect(site.calls()).not.toContain('AskArchitecture');
});

test.describe('with a touch screen', () => {
  test.use({ hasTouch: true });

  const touch = async (cdp: CDPSession, type: 'touchStart' | 'touchMove' | 'touchEnd', points: Point[]) =>
    cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points.map((p, id) => ({ x: p.x, y: p.y, id })) });

  test('one finger pans the combined view and two fingers zoom it', async ({ page, site }) => {
    await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}`));
    await expect(card(page, repository(sample.notices.id))).toBeVisible();
    const before = await fit(page);
    const cdp = await page.context().newCDPSession(page);

    const from = await backgroundPoint(page, -50, -30);
    await touch(cdp, 'touchStart', [from]);
    for (let i = 1; i <= 6; i++) await touch(cdp, 'touchMove', [{ x: from.x - 50 * i / 6, y: from.y - 30 * i / 6 }]);
    await touch(cdp, 'touchEnd', []);
    const panned = await settled(page);
    expect(Math.abs(panned.x - before.x + 50)).toBeLessThanOrEqual(2);
    expect(Math.abs(panned.y - before.y + 30)).toBeLessThanOrEqual(2);

    const mid = await backgroundPoint(page, 0, 0);
    const pair = (spread: number) => [{ x: mid.x - spread, y: mid.y }, { x: mid.x + spread, y: mid.y }];
    await touch(cdp, 'touchStart', pair(30));
    for (let i = 1; i <= 5; i++) await touch(cdp, 'touchMove', pair(30 + i * 6));
    await touch(cdp, 'touchEnd', []);
    const pinched = await settled(page);
    expect(pinched.k).toBeCloseTo(panned.k * 60 / 30, 1);
    await expect(page.locator('.archb-panel')).toHaveCount(0);
    expect(site.control.jobs()).toHaveLength(0);
  });
});
