// Moving the picture of an Architecture board: a drag of the mouse, a wheel, a pinch, a finger, Fit, a new size of the
// window and reduced motion.
//
// The board does not scroll. A camera moves and scales the picture, so a drag moves it at every zoom, also when the whole
// picture is smaller than the window, and also when the drag starts on a card or on an arrow. The specs measure the
// move from the transform of the picture, and check it against the place of a card on the screen.
//
// The website is the real build, and the server is the sample workspace of the test server (see
// support/architecture-site.ts). The repository `dockside` holds a saved graph, so nothing here starts an analysis.
import { expect, type CDPSession, type Page, type TestInfo } from '@playwright/test';
import { architectureSample as sample, architectureTest as test } from './support/architecture-site';

const exact = { exact: true };
const repository = sample.saved.id;
const card = (page: Page, id: string) => page.locator(`.archb-card[data-id="${id}"]`);
const main = (page: Page, id: string) => card(page, id).locator('.archb-card-main');
const crumbs = (page: Page) => page.getByRole('navigation', { name: 'Path from the system view', ...exact });
const percent = (page: Page) => page.locator('.archb-zoom .num');
const place = (page: Page) => new URL('http://page' + new URL(page.url()).hash.slice(1)).searchParams;
/** How far the measured move may be from the asked move, in pixels of the screen. */
const SLACK = 2;

type Point = { x: number; y: number };
type Camera = { x: number; y: number; k: number };

/** The room that the islands along the top and the left of the board keep, in pixels of the screen. */
async function room(page: Page): Promise<{ left: number; top: number }> {
  const scroll = page.locator('.archb-scroll');
  return { left: Number(await scroll.getAttribute('data-room-left')), top: Number(await scroll.getAttribute('data-room-top')) };
}
/** The camera of the board, read from the transform of the picture. The place is relative to the window of the board. */
async function camera(page: Page): Promise<Camera> {
  const at = await room(page);
  const m = await page.locator('.archb-world').evaluate((el) => {
    const t = new DOMMatrixReadOnly(getComputedStyle(el).transform);
    return { x: t.e, y: t.f, k: t.a };
  });
  return { x: m.x - at.left, y: m.y - at.top, k: m.k };
}
/** The window of the board on the page: the canvas without the room of the islands along its top and its left. */
async function windowBox(page: Page): Promise<{ x: number; y: number; width: number; height: number }> {
  const [box, at] = [(await page.locator('.archb-scroll').boundingBox())!, await room(page)];
  return { x: box.x + at.left, y: box.y + at.top, width: box.width - at.left, height: box.height - at.top };
}
/**
 * Waits until the camera stands still, and returns it. Two reads with several frames between them must agree, so a glide
 * that has not started yet or is still running is waited for.
 */
async function settled(page: Page): Promise<Camera> {
  let before = await camera(page);
  for (let i = 0; i < 40; i++) {
    await page.waitForTimeout(80);
    const now = await camera(page);
    if (now.x === before.x && now.y === before.y && now.k === before.k) return now;
    before = now;
  }
  throw new Error('The camera of the board did not stand still.');
}

async function open(page: Page, url: string): Promise<void> {
  await page.goto(url);
  await expect(card(page, 'a:web')).toBeVisible();
  await settled(page);
}
async function fit(page: Page): Promise<Camera> {
  await page.getByRole('button', { name: 'Fit', ...exact }).click();
  return settled(page);
}
/** Fit, and then `steps` steps of the zoom buttons: below zero out, above zero in. */
async function zoomFromFit(page: Page, steps: number): Promise<Camera> {
  await fit(page);
  const button = page.getByRole('button', { name: steps < 0 ? 'Zoom out' : 'Zoom in', ...exact });
  for (let i = 0; i < Math.abs(steps); i++) await button.click();
  return settled(page);
}
async function zoomTo200(page: Page): Promise<Camera> {
  await fit(page);
  for (let i = 0; i < 12 && (await percent(page).textContent()) !== '200%'; i++) await page.getByRole('button', { name: 'Zoom in', ...exact }).click();
  await expect(percent(page)).toHaveText('200%');
  return settled(page);
}

/** A point of the window over no card and no arrow, from which a drag by (dx, dy) stays inside the window. */
async function backgroundPoint(page: Page, dx: number, dy: number): Promise<Point> {
  const point = await page.evaluate(([dx, dy]) => {
    const view = document.querySelector('.archb-scroll')!.getBoundingClientRect();
    const inside = (x: number, y: number) => x > view.left + 8 && x < view.right - 8 && y > view.top + 8 && y < view.bottom - 8;
    const free = (x: number, y: number) => {
      const el = document.elementFromPoint(x, y);
      return !!el && !!el.closest('.archb-scroll') && !el.closest('button, a, .archb-link-hit, .archb-card, .archb-tip');
    };
    // From the middle of the window outwards, so the point is not at an edge where a drag could leave the window.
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
/** A point on an arrow that no card covers, from which a drag by (dx, dy) stays inside the window. */
async function arrowPoint(page: Page, dx: number, dy: number): Promise<{ point: Point; from: string; to: string }> {
  const found = await page.evaluate(([dx, dy]) => {
    const view = document.querySelector('.archb-scroll')!.getBoundingClientRect();
    for (const path of document.querySelectorAll<SVGPathElement>('.archb-link-hit')) {
      const length = path.getTotalLength(), m = path.getScreenCTM();
      if (!m || !length) continue;
      for (const f of [0.5, 0.4, 0.6, 0.3, 0.7, 0.2, 0.8]) {
        const p = path.getPointAtLength(length * f);
        const x = Math.round(m.a * p.x + m.c * p.y + m.e), y = Math.round(m.b * p.x + m.d * p.y + m.f);
        const inside = (px: number, py: number) => px > view.left + 8 && px < view.right - 8 && py > view.top + 8 && py < view.bottom - 8;
        if (!inside(x, y) || !inside(x + dx, y + dy)) continue;
        if (document.elementFromPoint(x, y) === path) {
          const g = path.closest('.archb-link') as SVGGElement;
          return { point: { x, y }, from: g.dataset.from!, to: g.dataset.to! };
        }
      }
    }
    return null;
  }, [dx, dy] as const);
  expect(found, 'An arrow can be pressed somewhere in the window.').not.toBeNull();
  return found!;
}
/** The middle of a card on the screen. */
async function middle(page: Page, id: string): Promise<Point> {
  const box = (await main(page, id).boundingBox())!;
  return { x: Math.round(box.x + box.width / 2), y: Math.round(box.y + box.height / 2) };
}
/** A drag of the mouse with the left button, in a few steps as a hand moves. */
async function drag(page: Page, from: Point, dx: number, dy: number): Promise<void> {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x + dx / 2, from.y + dy / 2, { steps: 4 });
  await page.mouse.move(from.x + dx, from.y + dy, { steps: 4 });
  await page.mouse.up();
}
/** The move of the camera and of a card, measured around an action. */
async function measure(page: Page, id: string, action: () => Promise<void>): Promise<{ camera: Point; card: Point }> {
  const [cam, box] = [await camera(page), (await card(page, id).boundingBox())!];
  await action();
  const [after, moved] = [await settled(page), (await card(page, id).boundingBox())!];
  return { camera: { x: after.x - cam.x, y: after.y - cam.y }, card: { x: moved.x - box.x, y: moved.y - box.y } };
}
function expectMove(moved: { camera: Point; card: Point }, dx: number, dy: number, what: string): void {
  for (const [name, at] of Object.entries(moved)) {
    expect(Math.abs(at.x - dx), `${what}: the ${name} moved ${at.x} across, asked ${dx}.`).toBeLessThanOrEqual(SLACK);
    expect(Math.abs(at.y - dy), `${what}: the ${name} moved ${at.y} down, asked ${dy}.`).toBeLessThanOrEqual(SLACK);
  }
}
/** Nothing is chosen: no card is pressed, no arrow is selected, and no details are open. */
async function expectNothingChosen(page: Page): Promise<void> {
  await expect(page.locator('.archb-card-main[aria-pressed="true"]')).toHaveCount(0);
  await expect(page.locator('.archb-link.selected')).toHaveCount(0);
  await expect(page.locator('.archb-panel')).toHaveCount(0);
  expect(place(page).get('item')).toBeNull();
  expect(place(page).get('from')).toBeNull();
}
/** Records a measured move in the report of the test. */
async function note(info: TestInfo, name: string, moved: { camera: Point; card: Point }, cam: Camera): Promise<void> {
  info.annotations.push({ type: 'pan', description: `${info.project.name} ${name} at ${Math.round(cam.k * 100)}%: camera ${moved.camera.x},${moved.camera.y}; card ${moved.card.x},${moved.card.y}` });
}

const DX = -80, DY = -60;

test('a drag of the background moves the picture by the drag at Fit, zoomed out and zoomed in', async ({ page, site }, info) => {
  await open(page, site.page(repository));
  const levels: [string, () => Promise<Camera>][] = [['fit', () => fit(page)], ['zoomed out', () => zoomFromFit(page, -3)], ['zoomed in', () => zoomTo200(page)]];
  for (const [name, set] of levels) {
    const cam = await set();
    // At Fit the whole picture is in the window, and the drag still moves it.
    if (name === 'fit') await expect(page.locator('.archb-scroll')).not.toHaveClass(/dragging/);
    const from = await backgroundPoint(page, DX, DY);
    const moved = await measure(page, 'a:server', () => drag(page, from, DX, DY));
    await note(info, name, moved, cam);
    expectMove(moved, DX, DY, name);
    // The zoom does not change, and the drag chose nothing.
    expect((await camera(page)).k).toBe(cam.k);
    await expectNothingChosen(page);
  }
  expect(site.control.jobs()).toEqual([]);
});

test('a drag that starts on a card or on an arrow pans and chooses nothing', async ({ page, site }, info) => {
  await open(page, site.page(repository));
  for (const [name, set] of [['fit', () => fit(page)], ['zoomed in', () => zoomTo200(page)]] as const) {
    const cam = await set();
    // On a card. The drag ends with the pointer over another place, and the card is not chosen.
    const press = await page.evaluate(([dx, dy]) => {
      const view = document.querySelector('.archb-scroll')!.getBoundingClientRect();
      const inside = (x: number, y: number) => x > view.left + 8 && x < view.right - 8 && y > view.top + 8 && y < view.bottom - 8;
      // A point of the window over a card, from which the drag stays in the window.
      for (let y = Math.round(view.bottom) - 12; y > view.top; y -= 10) {
        for (let x = Math.round(view.right) - 12; x > view.left; x -= 10) {
          const el = document.elementFromPoint(x, y)?.closest<HTMLElement>('.archb-card-main');
          if (el && inside(x, y) && inside(x + dx, y + dy)) return { id: el.dataset.card!, point: { x, y } };
        }
      }
      return null;
    }, [DX, DY] as const);
    expect(press, 'A card can be pressed somewhere in the window.').not.toBeNull();
    const target = press!.id;
    const moved = await measure(page, target, () => drag(page, press!.point, DX, DY));
    await note(info, `${name} from a card`, moved, cam);
    expectMove(moved, DX, DY, `${name}, from the card ${target}`);
    await expect(main(page, target)).toHaveAttribute('aria-pressed', 'false');
    await expectNothingChosen(page);

    // On an arrow.
    const arrow = await arrowPoint(page, DX, DY);
    const along = await measure(page, arrow.from, () => drag(page, arrow.point, DX, DY));
    await note(info, `${name} from an arrow`, along, cam);
    expectMove(along, DX, DY, `${name}, from the arrow ${arrow.from} to ${arrow.to}`);
    await expectNothingChosen(page);
  }
});

test('a click without a move still chooses a card, the choice stays through a pan, and a double click still opens a card', async ({ page, site }) => {
  await open(page, site.page(repository));
  await fit(page);
  // A press that moves two pixels is a click.
  const at = await middle(page, 'a:server');
  await page.mouse.move(at.x, at.y);
  await page.mouse.down();
  await page.mouse.move(at.x + 2, at.y + 1);
  await page.mouse.up();
  await expect(main(page, 'a:server')).toHaveAttribute('aria-pressed', 'true');
  await expect(page.locator('.archb-panel[data-item="a:server"]')).toBeVisible();
  expect(place(page).get('item')).toBe('a:server');

  // A pan keeps the choice, also a pan that starts on another card.
  const other = await middle(page, 'a:worker');
  await drag(page, other, 50, 40);
  await settled(page);
  await expect(main(page, 'a:server')).toHaveAttribute('aria-pressed', 'true');
  await expect(main(page, 'a:worker')).toHaveAttribute('aria-pressed', 'false');
  expect(place(page).get('item')).toBe('a:server');
  // A plain click on the background closes the details.
  const empty = await backgroundPoint(page, 0, 0);
  await page.mouse.click(empty.x, empty.y);
  await expect(page.locator('.archb-panel')).toHaveCount(0);

  // A double click opens a card that holds other cards.
  await main(page, 'a:web').dblclick();
  await expect(crumbs(page).getByRole('listitem')).toHaveText(['Dockside', 'Website']);
});

test('a press released outside the board before a drag leaves no drag behind', async ({ page, site }) => {
  await open(page, site.page(repository));
  const before = await fit(page);
  // The press moves less than a drag inside the board, and the pointer leaves the board at once and lets go there.
  const empty = await backgroundPoint(page, 0, 0);
  await page.mouse.move(empty.x, empty.y);
  await page.mouse.down();
  await page.mouse.move(empty.x + 1, empty.y + 1);
  await page.mouse.move(empty.x, 2);
  await page.mouse.up();
  // A hover over the board without a button does not pan.
  const box = await windowBox(page);
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 8 });
  await page.mouse.move(box.x + box.width / 2 - 60, box.y + box.height / 2 - 40, { steps: 8 });
  const after = await settled(page);
  expect(Math.abs(after.x - before.x)).toBeLessThanOrEqual(SLACK);
  expect(Math.abs(after.y - before.y)).toBeLessThanOrEqual(SLACK);
  // The next click still chooses a card.
  await main(page, 'a:server').click();
  await expect(main(page, 'a:server')).toHaveAttribute('aria-pressed', 'true');
});

test('a wheel pans, and a wheel with the Control key zooms around the pointer', async ({ page, site }, info) => {
  await open(page, site.page(repository));
  await fit(page);
  const at = await middle(page, 'a:server');
  await page.mouse.move(at.x, at.y);
  const moved = await measure(page, 'a:server', () => page.mouse.wheel(30, 50));
  await note(info, 'wheel', moved, await camera(page));
  expectMove(moved, -30, -50, 'a wheel');

  // The point of the picture under the pointer stays under the pointer while the zoom changes.
  const view = await windowBox(page);
  const pointer = await middle(page, 'a:server');
  await page.mouse.move(pointer.x, pointer.y);
  for (const delta of [-240, 180]) {
    const before = await camera(page);
    const world = { x: (pointer.x - view.x - before.x) / before.k, y: (pointer.y - view.y - before.y) / before.k };
    await page.keyboard.down('Control');
    await page.mouse.wheel(0, delta);
    await page.keyboard.up('Control');
    const after = await settled(page);
    expect(after.k, `A wheel of ${delta} with the Control key zooms.`).not.toBe(before.k);
    const screen = { x: view.x + after.x + world.x * after.k, y: view.y + after.y + world.y * after.k };
    info.annotations.push({ type: 'zoom', description: `${info.project.name} ${Math.round(before.k * 100)}% to ${Math.round(after.k * 100)}%: the point under the pointer moved ${(screen.x - pointer.x).toFixed(2)},${(screen.y - pointer.y).toFixed(2)}` });
    expect(Math.abs(screen.x - pointer.x)).toBeLessThanOrEqual(SLACK);
    expect(Math.abs(screen.y - pointer.y)).toBeLessThanOrEqual(SLACK);
  }
});

test('Fit after a pan puts the whole picture back in the middle of the window', async ({ page, site }) => {
  await open(page, site.page(repository));
  const fitted = await fit(page);
  await drag(page, await backgroundPoint(page, -150, -100), -150, -100);
  await settled(page);
  expect((await camera(page)).x).not.toBe(fitted.x);
  expect(await fit(page)).toEqual(fitted);
  const [view, world] = [await windowBox(page), (await page.locator('.archb-world').boundingBox())!];
  expect(Math.abs(world.x + world.width / 2 - (view.x + view.width / 2))).toBeLessThanOrEqual(SLACK);
  expect(Math.abs(world.y + world.height / 2 - (view.y + view.height / 2))).toBeLessThanOrEqual(SLACK);
  for (const box of await page.locator('.archb-card').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().toJSON() as DOMRect))) {
    expect(box.left).toBeGreaterThanOrEqual(view.x);
    expect(box.right).toBeLessThanOrEqual(view.x + view.width);
    expect(box.top).toBeGreaterThanOrEqual(view.y);
    expect(box.bottom).toBeLessThanOrEqual(view.y + view.height);
  }
});

test('a drag cannot lose the picture: a part of it stays in the window', async ({ page, site }) => {
  await open(page, site.page(repository));
  await fit(page);
  const view = await windowBox(page);
  for (const [dx, dy] of [[-3000, -3000], [3000, 3000]] as const) {
    const from = await backgroundPoint(page, 0, 0);
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(from.x + dx, from.y + dy, { steps: 6 });
    await page.mouse.up();
    await settled(page);
    const world = (await page.locator('.archb-world').boundingBox())!;
    const across = Math.min(world.x + world.width, view.x + view.width) - Math.max(world.x, view.x);
    const down = Math.min(world.y + world.height, view.y + view.height) - Math.max(world.y, view.y);
    expect(across).toBeGreaterThanOrEqual(Math.min(64, world.width) - 1);
    expect(down).toBeGreaterThanOrEqual(Math.min(64, world.height) - 1);
  }
});

test('a new size of the window keeps a fitted picture fitted, and keeps the middle of a moved one', async ({ page, site }) => {
  await open(page, site.page(repository));
  await fit(page);
  const size = page.viewportSize()!;
  await page.setViewportSize({ width: Math.round(size.width * 0.8), height: Math.round(size.height * 0.8) });
  await settled(page);
  let view = await windowBox(page);
  for (const box of await page.locator('.archb-card').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().toJSON() as DOMRect))) {
    expect(box.left).toBeGreaterThanOrEqual(view.x);
    expect(box.right).toBeLessThanOrEqual(view.x + view.width);
    expect(box.top).toBeGreaterThanOrEqual(view.y);
    expect(box.bottom).toBeLessThanOrEqual(view.y + view.height);
  }

  // After a pan, the point of the picture in the middle of the window stays in the middle.
  await drag(page, await backgroundPoint(page, -40, -30), -40, -30);
  const before = await settled(page);
  const centre = { x: (view.width / 2 - before.x) / before.k, y: (view.height / 2 - before.y) / before.k };
  await page.setViewportSize(size);
  const after = await settled(page);
  view = await windowBox(page);
  expect(after.k).toBe(before.k);
  expect(Math.abs(after.x + centre.x * after.k - view.width / 2)).toBeLessThanOrEqual(SLACK);
  expect(Math.abs(after.y + centre.y * after.k - view.height / 2)).toBeLessThanOrEqual(SLACK);
});

test.describe('with a touch screen', () => {
  test.use({ hasTouch: true });

  const touch = async (cdp: CDPSession, type: 'touchStart' | 'touchMove' | 'touchEnd' | 'touchCancel', points: Point[]) =>
    cdp.send('Input.dispatchTouchEvent', { type, touchPoints: points.map((p, id) => ({ x: p.x, y: p.y, id })) });

  test('one finger pans, also from a card, and chooses nothing', async ({ page, site }, info) => {
    await open(page, site.page(repository));
    await fit(page);
    const cdp = await page.context().newCDPSession(page);
    const from = await middle(page, 'a:server');
    const moved = await measure(page, 'a:server', async () => {
      await touch(cdp, 'touchStart', [from]);
      for (let i = 1; i <= 6; i++) await touch(cdp, 'touchMove', [{ x: from.x + DX * i / 6, y: from.y + DY * i / 6 }]);
      await touch(cdp, 'touchEnd', []);
    });
    await note(info, 'touch from a card', moved, await camera(page));
    expectMove(moved, DX, DY, 'one finger');
    await page.waitForTimeout(100);
    await expectNothingChosen(page);
  });

  test('two fingers zoom around their middle', async ({ page, site }) => {
    await open(page, site.page(repository));
    const before = await fit(page);
    const cdp = await page.context().newCDPSession(page);
    const view = await windowBox(page);
    const mid = await backgroundPoint(page, 0, 0);
    const world = { x: (mid.x - view.x - before.x) / before.k, y: (mid.y - view.y - before.y) / before.k };
    const pair = (spread: number) => [{ x: mid.x - spread, y: mid.y }, { x: mid.x + spread, y: mid.y }];
    await touch(cdp, 'touchStart', pair(40));
    for (let i = 1; i <= 5; i++) await touch(cdp, 'touchMove', pair(40 + i * 8));
    await touch(cdp, 'touchEnd', []);
    const after = await settled(page);
    expect(after.k).toBeCloseTo(before.k * 80 / 40, 1);
    expect(Math.abs(view.x + after.x + world.x * after.k - mid.x)).toBeLessThanOrEqual(SLACK);
    expect(Math.abs(view.y + after.y + world.y * after.k - mid.y)).toBeLessThanOrEqual(SLACK);
    await expectNothingChosen(page);
  });

  test('a cancelled touch ends the gesture and chooses nothing, and the next tap still chooses', async ({ page, site }) => {
    await open(page, site.page(repository));
    await fit(page);
    const cdp = await page.context().newCDPSession(page);
    const from = await middle(page, 'a:server');
    await touch(cdp, 'touchStart', [from]);
    await touch(cdp, 'touchMove', [{ x: from.x - 30, y: from.y - 20 }]);
    await touch(cdp, 'touchCancel', []);
    await expect(page.locator('.archb-scroll')).not.toHaveClass(/dragging/);
    await page.waitForTimeout(100);
    await expectNothingChosen(page);
    // A cancel without a move chooses nothing either.
    const still = await middle(page, 'a:server');
    await touch(cdp, 'touchStart', [still]);
    await touch(cdp, 'touchCancel', []);
    await page.waitForTimeout(100);
    await expectNothingChosen(page);
    // A pointer event made by a script, as a stand-in for a browser that cancels a touch on its own.
    await main(page, 'a:server').evaluate((el) => {
      const send = (type: string, x: number, y: number) => el.dispatchEvent(new PointerEvent(type, { bubbles: true, cancelable: true, pointerId: 41, pointerType: 'touch', isPrimary: true, clientX: x, clientY: y }));
      const r = el.getBoundingClientRect(), x = r.left + r.width / 2, y = r.top + r.height / 2;
      send('pointerdown', x, y); send('pointermove', x - 20, y - 20); send('pointercancel', x - 20, y - 20);
    });
    await expect(page.locator('.archb-scroll')).not.toHaveClass(/dragging/);
    await expectNothingChosen(page);
    // The next tap is a choice again. The move of the scripted pointer panned the picture, so the card is found again.
    const now = await middle(page, 'a:server');
    await page.touchscreen.tap(now.x, now.y);
    await expect(main(page, 'a:server')).toHaveAttribute('aria-pressed', 'true');
  });
});

/**
 * Moves the focus to the last card with the End key at 200 percent, and returns that card and the transforms of the
 * picture in every frame of the next half second.
 */
async function revealLast(page: Page): Promise<{ last: string; frames: string[] }> {
  await zoomTo200(page);
  await page.getByRole('button', { name: 'Fit', ...exact }).focus();
  await page.keyboard.press('Tab');
  await settled(page);
  const frames = page.locator('.archb-world').evaluate((world) => new Promise<string[]>((done) => {
    const seen: string[] = [], start = performance.now();
    const frame = () => { seen.push(world.style.transform); if (performance.now() - start < 500) requestAnimationFrame(frame); else done(seen); };
    requestAnimationFrame(frame);
  }));
  await page.keyboard.press('End');
  const last = await page.evaluate(() => (document.activeElement as HTMLElement | null)?.dataset.card ?? '');
  expect(last).not.toBe('');
  return { last, frames: await frames };
}
async function expectInWindow(page: Page, id: string): Promise<void> {
  const [view, box] = [await windowBox(page), (await main(page, id).boundingBox())!];
  expect(box.x).toBeGreaterThanOrEqual(view.x);
  expect(box.x + box.width).toBeLessThanOrEqual(view.x + view.width);
  expect(box.y).toBeGreaterThanOrEqual(view.y);
  expect(box.y + box.height).toBeLessThanOrEqual(view.y + view.height);
}

test('with reduced motion, Fit and a reveal land at once', async ({ page, site }, info) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await open(page, site.page(repository));
  const fitted = await fit(page);
  const { last, frames } = await revealLast(page);
  // The picture jumps from where it was to where the card is in sight, with no frame in between.
  const places = new Set(frames);
  info.annotations.push({ type: 'reveal', description: `${info.project.name} reduced motion: ${places.size} places in ${frames.length} frames` });
  expect(places.size).toBeLessThanOrEqual(2);
  await expectInWindow(page, last);
  // Fit lands at once, on the same picture as before.
  await page.getByRole('button', { name: 'Fit', ...exact }).click();
  expect(await camera(page)).toEqual(fitted);
});

test('without reduced motion, a reveal glides to the card and ends with it in the window', async ({ page, site }, info) => {
  await open(page, site.page(repository));
  const { last, frames } = await revealLast(page);
  const places = new Set(frames);
  info.annotations.push({ type: 'reveal', description: `${info.project.name} glide: ${places.size} places in ${frames.length} frames` });
  expect(places.size).toBeGreaterThan(2);
  await settled(page);
  await expectInWindow(page, last);
});
