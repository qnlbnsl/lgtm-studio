import { expect } from '@playwright/test';
import { workflowTest as test } from './support/workflow-server';
import { workflowSample } from '../../mock-server/src/workflows';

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
  await expect(page.locator('.wfb-moves tbody tr')).toHaveCount(3);
  await expect(page.locator('.wfb-moves')).toContainText('Plan wrong');
  await expect(page.locator('.wfb-moves')).toContainText('All teams merged');
  await expect(page.getByRole('group', { name: 'Add move', exact: true })).toHaveCount(0);
  await page.getByRole('textbox', { name: 'Label', exact: true }).first().fill('Ready to ship');
  await page.getByRole('textbox', { name: 'Label', exact: true }).first().press('Enter');
  await expect(page.getByRole('row').filter({ hasText: 'Ready to ship' })).toContainText('Owner');
  const name = page.getByRole('textbox', { name: 'Phase name', exact: true });
  await name.fill('');
  await page.getByRole('button', { name: '1 problem', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Workflow problems', exact: true })).toContainText('has a name that is missing or not valid');
  await expect(page.getByRole('button', { name: 'Close problems', exact: true })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('region', { name: 'Workflow problems', exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: '1 problem', exact: true })).toBeFocused();
  await expect(page.getByRole('button', { name: /Save as version 2|^Save$/ }).filter({ visible: true })).toBeDisabled();
  await name.fill('Build');
  await expect.poll(() => name.evaluate((el) => el.getBoundingClientRect().top - el.closest('.wfb-detail')!.getBoundingClientRect().top)).toBeGreaterThan(4);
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
    const group = [...svg.querySelectorAll('.wfb-map-annotation')].find((g) => g.querySelector('text')?.textContent?.startsWith('Agree again'))!;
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
  await expect(page.getByRole('img', { name: 'Build → Define: Agree again · Lead · Tasks done', exact: true })).toBeAttached();
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('Done');
});

test('The Map keeps two horizontal phase rows, compact tracks, and keyboard file order', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'The Map is hidden below 860 pixels.');
  const sample = workflowSample();
  const workflow = [...sample.places.values()][0]!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/server/map?phase=build`);
  const nodes = page.locator('.wfb-map-node');
  await expect(nodes).toHaveCount(workflow.phases.length);
  for (const width of [1440, 1000]) {
    await page.setViewportSize({ width, height: 900 });
    await expect.poll(() => page.locator('.wfb-map-band').count()).toBe(2);
    const geometry = await page.locator('.wfb-map').evaluate((map) => {
      const rows = [...map.querySelectorAll<HTMLElement>('.wfb-map-node')].map((n) => ({ id: n.dataset.phase, x: n.offsetLeft, y: n.offsetTop }));
      const tracks = [...map.querySelectorAll('.wfb-map-route[data-kind="arc"]')].map((p) => Number(p.getAttribute('data-track')));
      return { rows, tracks, viewport: innerHeight, bottom: map.querySelector('.wfb-map-chart')!.getBoundingClientRect().bottom,
        checks: map.querySelectorAll('.wfb-map-node svg').length, legendHeight: map.querySelector('.wfb-map-legend')!.getBoundingClientRect().height };
    });
    for (const scope of [1, 2]) {
      const row = geometry.rows.filter((n) => workflow.phases.find((p) => p.id === n.id)!.scope === scope);
      expect(new Set(row.map((n) => n.y)).size).toBe(1);
      expect(row.every((n, i) => !i || n.x > row[i - 1]!.x)).toBe(true);
    }
    expect(new Set(geometry.tracks).size).toBe(geometry.tracks.length);
    const ordered = geometry.tracks.sort((a, b) => a - b);
    expect(ordered.every((y, i) => !i || y - ordered[i - 1]! >= 20)).toBe(true);
    expect(ordered.some((y, i) => i && y - ordered[i - 1]! === 20)).toBe(true);
    expect(geometry.checks).toBe(0);
    expect(geometry.legendHeight).toBeLessThan(40);
    if (width === 1440) {
      expect(geometry.bottom).toBeLessThanOrEqual(geometry.viewport);
      await expect(page.locator('.wfb-map-chart')).toBeVisible();
    }
    const selected = nodes.filter({ hasText: '4 Build' });
    await expect(selected).toHaveCSS('border-top-width', '2px');
    await nodes.first().focus();
    for (const phase of workflow.phases) {
      await expect(page.locator(`.wfb-map-node[data-phase="${phase.id}"]`)).toBeFocused();
      await page.keyboard.press('Tab');
    }
  }
  await nodes.filter({ hasText: '4 Build' }).focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/phases\?phase=build/);
  await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue('4 Build');
});

test('The stress Map shows the focused phase moves and neighbour arrows with visible labels', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'The Map is hidden below 860 pixels.');
  const workflow = [...workflowSample(true).places.values()][0]!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/server/map?phase=build`);
  await expect(page.locator('.wfb-map-node')).toHaveCount(14);
  await expect(page.getByText(`Showing moves of ${workflow.phases.find((p) => p.id === 'build')!.name}. Select a phase to see its moves.`, { exact: true })).toBeVisible();
  await expect(page.locator('.wfb-map-route')).not.toHaveCount(40);
  for (const phase of ['build', 'plan']) {
    await page.locator(`.wfb-map-node[data-phase="${phase}"]`).focus();
    const routes = await page.locator('.wfb-map-route').evaluateAll((paths) => paths.map((p) => ({ from: p.getAttribute('data-from'), kind: p.getAttribute('data-kind') })));
    expect(routes.every((r) => r.from === phase || r.kind === 'direct')).toBe(true);
    await expect(page.locator('.wfb-map-annotation text')).toHaveCount(routes.length);
  }
  for (const width of [1440, 1000]) {
    await page.setViewportSize({ width, height: 900 });
    const geometry = await page.locator('.wfb-map-scroll').evaluate((pane) => {
      const boxes = [...pane.querySelectorAll<SVGRectElement>('.wfb-map-annotation > rect')].map((r) => ({
        id: r.parentElement!.getAttribute('data-move'), x: r.x.baseVal.value, y: r.y.baseVal.value, w: r.width.baseVal.value, h: r.height.baseVal.value,
      }));
      const overlaps = boxes.flatMap((a, i) => boxes.slice(i + 1).filter((b) => a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y));
      const crossings: string[] = [];
      for (const path of pane.querySelectorAll<SVGPathElement>('.wfb-map-route')) {
        for (let d = 0; d <= path.getTotalLength(); d += 2) {
          const p = path.getPointAtLength(d);
          const hit = boxes.find((b) => b.id !== path.getAttribute('data-move') && p.x > b.x + .5 && p.x < b.x + b.w - .5 && p.y > b.y + .5 && p.y < b.y + b.h - .5);
          if (hit) { crossings.push(`${path.getAttribute('data-move')} crosses ${hit.id}`); break; }
        }
      }
      return { overlaps: overlaps.length, crossings, internal: pane.scrollWidth > pane.clientWidth,
        page: document.documentElement.scrollWidth, viewport: innerWidth,
        clipped: [...pane.querySelectorAll<HTMLElement>('.wfb-map-node')].filter((n) => n.scrollHeight > n.clientHeight).map((n) => n.dataset.phase) };
    });
    expect(geometry.overlaps).toBe(0);
    expect(geometry.crossings).toEqual([]);
    expect(geometry.clipped).toEqual([]);
    expect(geometry.internal).toBe(true);
    expect(geometry.page).toBe(geometry.viewport);
    const pane = page.locator('.wfb-map-scroll');
    await pane.evaluate((p) => { p.scrollLeft = p.scrollWidth; });
    const sticky = await page.locator('.wfb-map-band h2').first().boundingBox();
    expect(Math.abs(sticky!.x - (await pane.boundingBox())!.x)).toBeLessThan(1);
    await pane.evaluate((p) => { p.scrollLeft = 0; });
  }
  await page.locator('.wfb-map-node').first().focus();
  for (const phase of workflow.phases) {
    await expect(page.locator(`.wfb-map-node[data-phase="${phase.id}"]`)).toBeFocused();
    await page.keyboard.press('Tab');
  }
});

test('Gate scope problems follow the move identifier and stay out of unrelated blocks', async ({ page, site }, info) => {
  const workflow = workflowSample().places.get('billing-api')!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/server/phases?phase=security&block=threat-model`);
  await expect(page.getByRole('textbox', { name: 'Block name', exact: true })).toHaveValue('Threat model');
  await expect(page.locator('.wfb-detail-problem')).toHaveCount(0);
  await page.getByRole('button', { name: '1 problem', exact: true }).click();
  const panel = page.getByRole('region', { name: 'Workflow problems', exact: true });
  await expect(panel).toContainText('Choose a sprint gate or no gate.');
  const close = panel.getByRole('button', { name: 'Close problems', exact: true });
  await expect(close).toBeVisible();
  if (info.project.name === 'phone') {
    const geometry = await panel.evaluate((el) => ({ top: el.getBoundingClientRect().top, tabs: document.querySelector('.wfb-tabs')!.getBoundingClientRect().bottom, width: el.getBoundingClientRect().width, viewport: innerWidth }));
    expect(geometry.top).toBeGreaterThanOrEqual(geometry.tabs);
    expect(geometry.width).toBe(geometry.viewport);
  }
  await panel.getByRole('button', { name: /The move “Findings closed”/ }).click();
  const row = page.locator('.wfb-moves tr[data-problem="true"]');
  await expect(row).toContainText('Findings closed');
  await expect(row).toContainText('Choose a sprint gate or no gate.');
  await row.getByRole('button', { name: 'Move actions', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click();
  await page.getByRole('group', { name: 'Edit', exact: true }).getByRole('combobox', { name: 'Gate', exact: true }).selectOption('review_closed');
  await page.getByRole('button', { name: 'Apply move', exact: true }).click();
  await expect(page.getByRole('button', { name: '1 problem', exact: true })).toHaveCount(0);
});

test('An empty phase editor explains the block total and clean Save has a reason', async ({ page, site }) => {
  const workflow = workflowSample(true).places.values().next().value!.at(-1)!.workflow;
  // Keep this case saveable while preserving the empty phase and its 32 blocks.
  workflow.phases.find((p) => p.id === 'review')!.steps = 'Review the work.';
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/server/phases?phase=build`);
  await expect(page.locator('.wfb-meter')).toContainText('including blocks');
  await expect(page.locator('.wfb-empty-instructions')).toContainText('This phase has no instructions. Its 32 blocks have their own instructions.');
  const save = page.locator('.wfb-desktop-save .wfb-save-reason');
  await expect(save).toHaveAttribute('title', 'No changes to save');
});
