// Several repositories viewed together: a person chooses another repository on the Architecture page, and the page
// draws the chosen repositories on the canvas of the board. The person pans and zooms it, reads the inferred arrow where
// a call of one repository meets what another answers, opens the group of a repository, and goes on into the board of a
// repository from there. The overview holds one card for each deployable part of a repository: Dockside's website,
// server and worker, and the two parts of the Notices service.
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

  // One card for each deployable part, named with its repository, on the canvas of the board. The website of Dockside
  // calls the remote procedure, and its server sends the web request, so two inferred arrows end on the Notices part
  // that answers both.
  const dockside = card(page, part(sample.saved.id, 'a:web')), notices = card(page, part(sample.notices.id, 'a:api'));
  await expect(dockside).toBeVisible();
  await expect(notices).toBeVisible();
  await expect(dockside).toContainText(`Website · ${sample.saved.name}`);
  await expect(notices).toContainText(`Notice requests · ${sample.notices.name}`);
  await expect(card(page, part(sample.notices.id, 'a:mail'))).toContainText(`Mail sender · ${sample.notices.name}`);
  await expect(card(page, repository(sample.saved.id))).toHaveCount(0);
  const procedure = arrow(page, part(sample.saved.id, 'a:web'), part(sample.notices.id, 'a:api'));
  const request = arrow(page, part(sample.saved.id, 'a:server'), part(sample.notices.id, 'a:api'));
  await expect(procedure).toHaveAttribute('data-basis', 'inferred');
  await expect(request).toHaveAttribute('data-basis', 'inferred');
  const named = page.locator(`.archb-linklist button[aria-label^="Link from Server · ${sample.saved.name} to Notice requests · ${sample.notices.name}"]`);
  await expect(named).toHaveCount(1);
  for (const words of ['1 connection', 'Web requests 1', 'Inferred']) await expect(named).toHaveAttribute('aria-label', new RegExp(words));
  await shot(page, info, 'architecture-system-canvas');

  // An arrow opens the calls that it gathers, each inferred, each with the place of the call in Dockside.
  const panel = page.locator('.archb-panel.archb-connection');
  let at = await arrowPoint(page, part(sample.saved.id, 'a:web'), part(sample.notices.id, 'a:api'));
  await page.mouse.click(at.x, at.y);
  await expect(panel).toContainText('/notices.v1.NoticeService/ListNotices');
  await expect(panel).toContainText('Both repositories name the procedure /notices.v1.NoticeService/ListNotices.');
  await expect(panel).toContainText('web/src/api/imports.ts');
  await expect(panel.locator('.archb-one')).toHaveCount(1);
  await panel.getByRole('button', { name: 'Close link', ...exact }).click();
  await expect(panel).toHaveCount(0);
  await expect(page.locator('.archb-link.selected')).toHaveCount(0);
  // The canvas takes back the width of the closed panel, so the arrow moves until the camera rests.
  await settled(page);
  at = await arrowPoint(page, part(sample.saved.id, 'a:server'), part(sample.notices.id, 'a:api'));
  await page.mouse.click(at.x, at.y);
  await expect(panel).toContainText('POST ${NOTICES_URL}/notices');
  await expect(panel).toContainText('server/imports/approve.go');
  await expect(panel.locator('.archb-one')).toHaveCount(1);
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

  // A part of Notices shows the group of its repository: its own cards in its frame, and the cards of Dockside that call it.
  await fit(page);
  await notices.locator('.archb-card-main').click();
  await page.locator('.archb-panel.arch-system-card').getByRole('button', { name: `Show ${sample.notices.name} with its neighbours`, ...exact }).click();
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
  expect(place(page).get('sel')).toBeNull();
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
  const notices = card(page, part(sample.notices.id, 'a:mail'));
  await notices.locator('.archb-card-main').click();
  expect(place(page).get('sel')).toBe(part(sample.notices.id, 'a:mail'));
  const details = page.locator('.archb-panel.arch-system-card');
  await expect(details).toBeVisible();
  await expect(details).toContainText('Sends each queued notice as an email.');
  await details.getByRole('button', { name: `Open the board of ${sample.notices.name}`, ...exact }).click();
  await expect(page).toHaveURL(new RegExp(`/r/${sample.notices.id}/design/architecture\\?at=a%3Amail&combined=${sample.saved.id}%2C${sample.notices.id}&csel=notices\\+a%3Amail$`));
  await expect(page.locator('.archb-crumbs').getByText('Mail sender')).toBeVisible();
  await expect(page.locator('[data-combined-back]')).toHaveText(`Back to ${sample.saved.name} + ${sample.notices.name}`);
});

test('a search of the combined view finds the same file in each chosen repository, opens each in its own board, and leads back', async ({ page, site }, info) => {
  // A third repository holds the same file in a saved graph of its own, and is not chosen.
  site.control.saveSample(sample.fresh.id);
  const combined = `${sample.saved.id},${sample.notices.id}`;
  await page.goto(site.page(sample.saved.id, `with=${sample.notices.id}`));
  await expect(card(page, part(sample.notices.id, 'a:api'))).toBeVisible();
  const before = site.control.calls.length;

  const box = arch(page).locator('[data-archb-search]');
  // The hits of the file itself, whose title is its name. The symbols inside the file are hits of their own.
  const hits = page.locator('.archb-search-pop [role="option"]').filter({ has: page.locator('b').getByText('Database connection', exact) });
  const search = async () => {
    // The search is a button of the rail that opens its field.
    if (!await box.isVisible()) await arch(page).locator('.archb-search.compact > button').click();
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
  await expect(card(page, part(sample.notices.id, 'a:api'))).toBeVisible();
  expect(place(page).get('with')).toBe(sample.notices.id);
  await page.goForward();
  await expect(card(page, 'f:store/db.go')).toHaveClass(/selected/);
  expect(page.url()).toBe(atNotices);

  // The visible way back opens the combined overview, and the hit of Dockside opens the board of Dockside at its own file.
  await back.click();
  await expect(card(page, part(sample.saved.id, 'a:web'))).toBeVisible();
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
    await expect(card(page, part(sample.notices.id, 'a:api'))).toBeVisible();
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

// Storefront is a website that sends POST /orders. Billing holds an interface for programs and a worker, and answers the
// request in its shared folder internal/orders, whose file runs in the interface. Ledger holds a worker named like the
// worker of Billing, and a flow named like the flow of Storefront that no call joins. Storefront and Billing call the
// same payment host under two labels. Ledger calls another host with the label Payments, and holds a table with the
// label of Billing's table. Fieldnotes is chosen and holds no saved graph, and Dockside is not chosen.
test.describe('with the repositories of deployable parts', () => {
  test.use({ sample: { combined: true } });
  const chosen = `with=${sample.billing.id},${sample.ledger.id},${sample.small.id}`;
  const web = part(sample.storefront.id, 'a:web'), api = part(sample.billing.id, 'a:api');
  const billingWorker = part(sample.billing.id, 'a:worker'), ledgerWorker = part(sample.ledger.id, 'a:worker');
  const near = (a: Camera, b: Camera) => {
    expect(Math.abs(a.x - b.x)).toBeLessThanOrEqual(2);
    expect(Math.abs(a.y - b.y)).toBeLessThanOrEqual(2);
    expect(a.k).toBeCloseTo(b.k, 2);
  };
  /** Pans the canvas by a drag over its background, and waits until the address keeps the new place. */
  async function pan(page: Page): Promise<Camera> {
    const from = await backgroundPoint(page, -40, -30);
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x - 20, from.y - 15, { steps: 4 });
    await page.mouse.move(from.x - 40, from.y - 30, { steps: 4 });
    await page.mouse.up();
    const moved = await settled(page);
    await expect.poll(() => place(page).get('view')).not.toBeNull();
    return moved;
  }

  test('the overview draws each deployable part named with its repository, and keeps its place in the address', async ({ page, site }, info) => {
    await page.goto(site.page(sample.storefront.id, chosen));
    // Every part names its repository, and the two workers of the same name are two cards.
    await expect(card(page, web)).toContainText(`Website · ${sample.storefront.name}`);
    await expect(card(page, api)).toContainText(`API · ${sample.billing.name}`);
    await expect(card(page, billingWorker)).toContainText(`Worker · ${sample.billing.name}`);
    await expect(card(page, ledgerWorker)).toContainText(`Worker · ${sample.ledger.name}`);
    await expect(card(page, repository(sample.small.id))).toContainText('No saved graph');
    await expect(page.locator(`.archb-card[data-id^="${sample.saved.id} "], .archb-card[data-id="${repository(sample.saved.id)}"]`)).toHaveCount(0);
    // The request of the website ends on the interface that answers it, not on the worker, and the interface's own
    // arrow to the worker of its repository is drawn too.
    await expect(arrow(page, web, api)).toHaveAttribute('data-basis', 'inferred');
    await expect(arrow(page, web, billingWorker)).toHaveCount(0);
    await expect(arrow(page, api, billingWorker)).toHaveCount(1);
    await shot(page, info, 'architecture-system-parts');

    // Fit frames every card.
    await fit(page);
    const frame = (await page.locator('.archb-scroll').boundingBox())!;
    for (const one of await page.locator('.archb-card').all()) {
      const box = (await one.boundingBox())!;
      expect(box.x).toBeGreaterThanOrEqual(frame.x - 1);
      expect(box.y).toBeGreaterThanOrEqual(frame.y - 1);
      expect(box.x + box.width).toBeLessThanOrEqual(frame.x + frame.width + 1);
      expect(box.y + box.height).toBeLessThanOrEqual(frame.y + frame.height + 1);
    }
    // A pan keeps the new place in the address, and a reload opens at it.
    const panned = await pan(page);
    await page.reload();
    await expect(card(page, api)).toBeVisible();
    near(await settled(page), panned);

    // Each worker of the same name opens the board of its own repository, and the browser's back returns to the same
    // place of the overview.
    for (const [id, repositoryId] of [[ledgerWorker, sample.ledger.id], [billingWorker, sample.billing.id]] as const) {
      await card(page, id).locator('.archb-card-open').click();
      await expect(page).toHaveURL(new RegExp(`/r/${repositoryId}/design/architecture\\?at=a%3Aworker&`));
      await expect(page.locator('.archb-crumbs').getByText('Worker', exact)).toBeVisible();
      expect(place(page).get('combined')).toBe(`${sample.storefront.id},${sample.billing.id},${sample.ledger.id},${sample.small.id}`);
      await page.goBack();
      await expect(card(page, id)).toBeVisible();
      near(await settled(page), panned);
    }
    await page.goForward();
    await expect(page).toHaveURL(new RegExp(`/r/${sample.billing.id}/design/architecture\\?at=a%3Aworker&`));

    // The selection travels too: the visible way back returns to the same place with the same card selected.
    await page.goBack();
    await expect(card(page, ledgerWorker)).toBeVisible();
    await card(page, ledgerWorker).locator('.archb-card-main').click();
    await expect.poll(() => place(page).get('sel')).toBe(ledgerWorker);
    const details = page.locator('.archb-panel.arch-system-card');
    const before = await settled(page);
    await details.getByRole('button', { name: `Open the board of ${sample.ledger.name}`, ...exact }).click();
    await expect(page).toHaveURL(new RegExp(`/r/${sample.ledger.id}/design/architecture\\?at=a%3Aworker&`));
    expect([place(page).get('csel'), place(page).get('cview')]).toEqual([ledgerWorker, expect.any(String)]);
    await page.locator('[data-combined-back]').click();
    await expect(card(page, ledgerWorker)).toHaveClass(/selected/);
    await expect(details).toBeVisible();
    near(await settled(page), before);
    expect(site.control.jobs()).toHaveLength(0);
    expect(site.calls()).not.toContain('StartArchitectureAnalysis');
  });

  test('the overview joins the host that two repositories call into one card, keeps apart what only shares a label, and drops a card with its last caller', async ({ page, site }, info) => {
    await page.goto(site.page(sample.ledger.id, `with=${sample.storefront.id},${sample.billing.id},${sample.small.id}`));
    const shared = card(page, 'service x:host:api.payments.example'), other = card(page, 'service x:host:payments.ledger.example');
    // Storefront and Billing call the same host under two labels, so it is one card that names both, with an arrow from each.
    await expect(shared).toContainText(`Payments · ${sample.storefront.name} + ${sample.billing.name}`);
    await expect(arrow(page, web, 'service x:host:api.payments.example')).toHaveCount(1);
    await expect(arrow(page, api, 'service x:host:api.payments.example')).toHaveCount(1);
    // Ledger calls another host with the same label, and holds a table with the label of Billing's table: four cards.
    await expect(other).toContainText(`Payments · ${sample.ledger.name}`);
    await expect(arrow(page, ledgerWorker, 'service x:host:payments.ledger.example')).toHaveCount(1);
    await expect(card(page, part(sample.billing.id, 't:orders'))).toContainText(`Orders · ${sample.billing.name}`);
    await expect(card(page, part(sample.ledger.id, 't:orders'))).toContainText(`Orders · ${sample.ledger.name}`);
    // The shared libraries of each repository, named with it, and the repository without a saved graph adds nothing.
    await expect(card(page, part(sample.storefront.id, 'a:ui'))).toContainText(`Shared components · ${sample.storefront.name}`);
    await expect(card(page, part(sample.billing.id, 'a:orders'))).toContainText(`Order rules · ${sample.billing.name}`);
    await expect(page.locator(`.archb-card[data-id^="${sample.small.id} "]`)).toHaveCount(0);
    await shot(page, info, 'architecture-system-outside');

    // Without Billing, the card stays for Storefront alone, and the arrow of Billing goes. A reload agrees.
    await choose(page, sample.billing.name);
    expect(place(page).get('with')).toBe(`${sample.storefront.id},${sample.small.id}`);
    await expect(shared).toContainText(`Payments · ${sample.storefront.name}`);
    await expect(shared).not.toContainText(sample.billing.name);
    await expect(arrow(page, api, 'service x:host:api.payments.example')).toHaveCount(0);
    await page.reload();
    await expect(shared).toContainText(`Payments · ${sample.storefront.name}`);
    await expect(card(page, part(sample.billing.id, 't:orders'))).toHaveCount(0);
    // Without Storefront too, no chosen repository calls the host, and its card goes. Ledger's own card stays.
    await choose(page, sample.storefront.name);
    expect(place(page).get('with')).toBe(sample.small.id);
    await expect(shared).toHaveCount(0);
    await expect(other).toContainText(`Payments · ${sample.ledger.name}`);
    await page.reload();
    await expect(other).toBeVisible();
    await expect(shared).toHaveCount(0);
    // Back brings Storefront and the card back.
    await page.goBack();
    await expect(shared).toContainText(`Payments · ${sample.storefront.name}`);
    expect(site.control.jobs()).toHaveLength(0);
  });

  test('the overview draws a package that the agent marked as an outside service, joins two marks only on the same package and name, and leaves unmarked packages out', async ({ page, site }, info) => {
    await page.goto(site.page(sample.ledger.id, `with=${sample.storefront.id},${sample.billing.id}`));
    const storefrontSms = card(page, 'service x:npm:@acme/sms · text messages'), sharedSms = card(page, 'service x:go:github.com/acme/sms-go · text messages');
    // Storefront's agent marked its text message package, so it is an outside service with an arrow from the website, and no host.
    await expect(storefrontSms).toContainText(`Text messages · ${sample.storefront.name}`);
    await expect(arrow(page, web, 'service x:npm:@acme/sms · text messages')).toHaveCount(1);
    // Ledger and Billing marked the same package with the same name: one card, with an arrow from each worker.
    await expect(sharedSms).toContainText(`Text messages · ${sample.ledger.name} + ${sample.billing.name}`);
    await expect(arrow(page, billingWorker, 'service x:go:github.com/acme/sms-go · text messages')).toHaveCount(1);
    await expect(arrow(page, ledgerWorker, 'service x:go:github.com/acme/sms-go · text messages')).toHaveCount(1);
    // The utility packages and the package named like a well-known payment library carry no mark, and stay out.
    for (const name of ['lodash', 'react', 'stripe']) {
      await expect(page.locator(`.archb-card[data-id*="x:npm:${name}"]`)).toHaveCount(0);
      await expect(page.locator(`.archb-link[data-to*="x:npm:${name}"]`)).toHaveCount(0);
    }
    await shot(page, info, 'architecture-system-packages');
    // Without Billing, the shared card names Ledger alone, and a reload agrees.
    await choose(page, sample.billing.name);
    await expect(sharedSms).toContainText(`Text messages · ${sample.ledger.name}`);
    await expect(sharedSms).not.toContainText(sample.billing.name);
    await page.reload();
    await expect(sharedSms).toContainText(`Text messages · ${sample.ledger.name}`);
    await expect(storefrontSms).toContainText(`Text messages · ${sample.storefront.name}`);
    expect(site.control.jobs()).toHaveLength(0);
  });

  test('the tour runs across the linked call into the other repository, names the repository of every step, and leaves with a deselected repository', async ({ page, site }, info) => {
    await page.goto(site.page(sample.storefront.id, chosen));
    await expect(card(page, api)).toBeVisible();
    const tour = arch(page).locator('[data-combined-tour]');
    await expect(tour).toBeEnabled();

    // The list of flows is grouped by repository, and the crossing flow has its own group. The flow of Ledger has the
    // name of the flow of Storefront, and no call joins them.
    await arch(page).getByRole('button', { name: 'Flows', ...exact }).click();
    const menu = page.locator('[role="menu"]');
    await expect(menu.locator('.menu-label')).toHaveText([sample.storefront.name, sample.billing.name, sample.ledger.name, 'Across repositories']);
    await expect(menu.getByRole('menuitem', { name: 'Place an order → Store an order', ...exact })).toHaveCount(1);
    await expect(menu.getByRole('menuitem', { name: /→/ })).toHaveCount(1);
    // A flow of one repository plays on the board of that repository, inside the combined view.
    await menu.getByRole('menuitem', { name: 'Place an order', ...exact }).first().click();
    await expect(page).toHaveURL(new RegExp(`/r/${sample.storefront.id}/design/architecture\\?flow=checkout&combined=`));
    await expect(page.getByRole('region', { name: 'Flow: Place an order', ...exact })).toContainText('Step 1 of 2');
    await page.goBack();
    await expect(tour).toBeEnabled();

    const strip = page.locator('.arch-system-tour');
    const repo = strip.locator('[data-step-repository]'), label = strip.locator('[data-step-label]');
    await tour.click();
    expect([place(page).get('xflow'), place(page).get('xstep')]).toEqual([`${sample.storefront.id}/checkout>${sample.billing.id}/store-order`, '1']);
    await expect(repo).toHaveText(sample.storefront.name);
    await expect(label).toHaveText('submitOrder');
    await expect(card(page, web)).toHaveAttribute('data-mark', 'current');
    await strip.getByRole('button', { name: 'Next step', ...exact }).click();
    await expect(label).toHaveText('placeOrder');
    await strip.getByRole('button', { name: 'Next step', ...exact }).click();
    // The crossing step: the endpoint of Billing that the call of the website reaches, on the interface.
    await expect(repo).toHaveText(sample.billing.name);
    await expect(label).toHaveText('POST /orders');
    await expect(strip.locator('[data-step-crossing]')).toHaveText(`Crosses into ${sample.billing.name}`);
    await expect(card(page, api)).toHaveAttribute('data-mark', 'current');
    await expect(card(page, web)).not.toHaveAttribute('data-mark', 'current');
    await shot(page, info, 'architecture-system-tour');

    // A reload, back and forward return to the same step.
    await page.reload();
    await expect(label).toHaveText('POST /orders');
    await page.goBack();
    await expect(label).toHaveText('placeOrder');
    await page.goForward();
    await expect(label).toHaveText('POST /orders');

    // The step opens in the board of its own repository, where the saved flow plays, and the way back returns to the step.
    await strip.locator('[data-step-open]').click();
    await expect(page).toHaveURL(new RegExp(`/r/${sample.billing.id}/design/architecture\\?flow=store-order&step=1&`));
    expect(place(page).get('cxstep')).toBe('3');
    await expect(page.getByRole('region', { name: 'Flow: Store an order', ...exact })).toContainText('Step 1 of 3');
    await page.locator('[data-combined-back]').click();
    await expect(label).toHaveText('POST /orders');

    // Without Billing, its steps and the crossing flow go at once, and a reload agrees. Back brings them back.
    await choose(page, sample.billing.name);
    expect([place(page).get('with'), place(page).get('xflow'), place(page).get('xstep')]).toEqual([`${sample.ledger.id},${sample.small.id}`, null, null]);
    await expect(strip).toHaveCount(0);
    await expect(tour).toBeDisabled();
    await expect(card(page, api)).toHaveCount(0);
    await page.reload();
    await expect(card(page, web)).toBeVisible();
    await expect(strip).toHaveCount(0);
    await arch(page).getByRole('button', { name: 'Flows', ...exact }).click();
    await expect(page.locator('.menu-label')).toHaveText([sample.storefront.name, sample.ledger.name]);
    await page.keyboard.press('Escape');
    await page.goBack();
    await expect(label).toHaveText('POST /orders');

    // The tour only read: nothing was analysed, and no agent was asked.
    expect(site.control.jobs()).toHaveLength(0);
    expect(site.calls()).not.toContain('StartArchitectureAnalysis');
    expect(site.calls()).not.toContain('AskArchitecture');
  });
});
