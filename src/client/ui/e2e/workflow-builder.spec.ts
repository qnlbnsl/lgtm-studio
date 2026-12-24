import { expect } from '@playwright/test';
import { workflowTest as test } from './support/workflow-server';
import { workflowSample } from './support/studio/workflows';

test('the sample uses the shipped screen gates and sizing instructions', () => {
  const steps = workflowSample().shipped.phases.find(p => p.id === 'design')!.steps;
  for (const line of [
    'Screens change? -> Mockups made: yes: record screens_change true with write_end_result, then make mockups from the agreed page',
    'Screens change? -> Tests on?: no: record screens_change false with write_end_result',
    'Mockups made -> Mockups read: Open and approve the design [OWNER]',
    'Tests on? -> User-flow tests written: yes: write from page, and from mockups when they exist',
    'Sized low, medium or high -> Teams decided',
    'When unsure, choose one level up.',
    'Before you rate a unit high, try to split it into medium units with their own checks.',
  ]) expect(steps).toContain(line);
  for (const size of ['Low', 'Medium', 'High']) expect(steps).toContain('  ' + size + ': ');
});

test('The list names what ships and opens the shipped workflow as read only', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  const list = page.getByRole('table', { name: 'Workflows', exact: true });
  await expect(list).toContainText('LGTM Studio');
  await expect(page.getByRole('table', { name: 'Agents', exact: true })).toContainText('Reviewer');
  await expect(list.getByRole('button', { name: 'Actions', exact: true }).first()).toBeVisible();
  await list.getByRole('link', { name: 'Build loop', exact: true }).click();
  await expect(page).toHaveURL(/workflows\/flow\/shipped\/build-loop/);
  await expect(page.getByText('Read only')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy to…', exact: true })).toBeVisible();
  await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toHaveCount(0);
  if (info.project.name === 'phone') await page.getByRole('button', { name: 'Workflow details', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Workflow details', exact: true })).toBeVisible();
});

test('The skip link reaches the workflow content and a closed drawer keeps focus outside', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await expect(page.locator('.wfb-table').first()).toBeVisible();
  await page.keyboard.press('Tab');
  await expect(page.getByRole('button', { name: 'Skip to content', exact: true })).toBeFocused();
  await page.keyboard.press('Enter');
  expect(await page.evaluate(() => !!document.activeElement?.closest('#main-content'))).toBe(true);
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

test('The editor explains the workflow and edits its phases, transitions and rules', async ({ page, site }, info) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  const phone = info.project.name === 'phone';
  if (phone) {
    await expect(page.getByRole('button', { name: 'Diagram', exact: true })).toBeHidden();
    await page.locator('.wfb-nav-row[data-select="build"]').click();
  } else {
    await expect(page.getByRole('region', { name: 'Workflow diagram', exact: true })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Workflow details', exact: true })).toBeVisible();
    await expect(page.locator('.wfb-map-key')).toContainText('The agent');
    await expect(page.locator('.wfb-map-band')).toHaveText(['Once per project', 'Every sprint']);
    await page.locator('.wfb-map-node[data-phase="build"]').click();
  }
  await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toHaveValue('Build');
  await expect(page.getByText("The lead gets this as a message when work enters this phase, with the phase's transitions and the loop settings added.", { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Edit text', exact: true }).click();
  await page.getByRole('textbox', { name: 'Contents of steps.md', exact: true }).fill('Build the agreed plan.');
  await page.getByRole('button', { name: 'Add transition', exact: true }).click();
  const popover = page.getByRole('dialog', { name: 'Add transition', exact: true });
  await popover.getByRole('combobox', { name: 'From phase', exact: true }).selectOption('build|');
  await popover.getByRole('combobox', { name: 'To phase', exact: true }).selectOption('done|');
  await popover.getByRole('button', { name: 'Add transition', exact: true }).click();
  await page.getByRole('textbox', { name: 'Transition label', exact: true }).fill('Ready to ship');
  await page.getByRole('button', { name: 'Add rule', exact: true }).click();
  const rule = page.getByRole('dialog', { name: 'Add rule', exact: true });
  await rule.getByRole('button', { name: /Who moves it/ }).click();
  await rule.getByRole('combobox', { name: 'Who moves it', exact: true }).selectOption('2');
  await rule.getByRole('button', { name: 'Apply rule', exact: true }).click();
  await page.getByRole('button', { name: 'Add rule', exact: true }).click();
  await rule.getByRole('button', { name: /Must pass first/ }).click();
  await rule.getByRole('combobox', { name: 'Must pass first', exact: true }).selectOption('tasks_done');
  await expect(rule).toContainText('Every task');
  await rule.getByRole('button', { name: 'Apply rule', exact: true }).click();
  await expect(page.locator('.wfb-rule-row').first()).toContainText('You');
  await expect(page.locator('.wfb-rule-row').last()).toContainText('Tasks done');
  const save = page.getByRole('button', { name: 'Save as version 2', exact: true }).filter({ visible: true });
  await expect(save).toBeEnabled();
  await save.click();
  await expect(page.locator('.wfb-state').filter({ visible: true })).toHaveText('Saved as version 2');
  const saved = site.server.callsOf('saveDefinition').at(-1)!.body.workflow as { phases: {id:string;steps:string}[]; moves: unknown[] };
  expect(saved.phases.find((p) => p.id === 'build')!.steps).toBe('Build the agreed plan.');
  expect(saved.moves.at(-1)).toMatchObject({ fromPhaseId: 'build', toPhaseId: 'done', label: 'Ready to ship', by: 2, gate: 'tasks_done' });
});

for (const stress of [false, true]) test(`The ${stress ? 'stress' : 'demo'} diagram keeps readable bands, clear labels, and keyboard order`, async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the Text view.');
  const workflow = [...workflowSample(stress).places.values()][0]!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  const nodes = page.locator('.wfb-map-node');
  await expect(nodes).toHaveCount(workflow.phases.length);
  await expect.poll(async () => parseInt(await page.getByLabel('Diagram zoom', { exact: true }).innerText())).toBeGreaterThanOrEqual(stress ? 70 : 85);
  for (const width of [1440, 1000]) {
    await page.setViewportSize({ width, height: 900 });
    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    await expect.poll(async () => parseInt(await page.getByLabel('Diagram zoom', { exact: true }).innerText())).toBeGreaterThanOrEqual(stress ? 70 : width === 1440 ? 85 : 70);
    const geometry = await page.locator('.wfb-map').evaluate((map) => {
      const rows = [...map.querySelectorAll<HTMLElement>('.wfb-map-node-wrap')].map((n) => ({ id: n.dataset.phase, x: n.offsetLeft, y: n.offsetTop, w: n.offsetWidth, h: n.offsetHeight }));
      const boxes = [...map.querySelectorAll<SVGRectElement>('.wfb-map-annotation > rect')].map((r) => ({ id: r.parentElement!.getAttribute('data-move'), x: r.x.baseVal.value, y: r.y.baseVal.value, w: r.width.baseVal.value, h: r.height.baseVal.value }));
      const overlaps = boxes.flatMap((a, i) => boxes.slice(i + 1).filter((b) => a.x < b.x + b.w && a.x + a.w > b.x && a.y < b.y + b.h && a.y + a.h > b.y));
      const crossings: string[] = [];
      for (const path of map.querySelectorAll<SVGPathElement>('.wfb-map-route')) for (let d = 0; d <= path.getTotalLength(); d += 2) {
        const p = path.getPointAtLength(d);
        const hit = boxes.find((b) => b.id !== path.getAttribute('data-move') && p.x > b.x + .5 && p.x < b.x + b.w - .5 && p.y > b.y + .5 && p.y < b.y + b.h - .5);
        if (hit) { crossings.push(`${path.getAttribute('data-move')} crosses ${hit.id}`); break; }
      }
      const ports = [...map.querySelectorAll<SVGPathElement>('.wfb-map-route[data-kind="arc"]')].flatMap((path) => [path.getPointAtLength(0), path.getPointAtLength(path.getTotalLength())].map((p) => `${p.x.toFixed(2)},${p.y.toFixed(2)}`));
      const nodeOverlaps = boxes.filter((b) => rows.some((n) => b.x < n.x + n.w && b.x + b.w > n.x && b.y < n.y + n.h && b.y + b.h > n.y));
      return { ports, rows, nodeOverlaps, overlaps: overlaps.length, crossings, clipped: [...map.querySelectorAll<HTMLElement>('.wfb-map-node')].filter((n) => n.scrollHeight > n.clientHeight).map((n) => n.dataset.phase), chartBottom: map.querySelector('.wfb-map-chart')!.getBoundingClientRect().bottom, viewport: innerHeight, scrollWidth: map.querySelector('.wfb-map-scroll')!.scrollWidth, paneWidth: map.querySelector('.wfb-map-scroll')!.clientWidth, scrollHeight: map.querySelector('.wfb-map-scroll')!.scrollHeight, paneHeight: map.querySelector('.wfb-map-scroll')!.clientHeight, pageWidth: document.documentElement.scrollWidth, viewportWidth: innerWidth };
    });
    for (const scope of [1, 2]) {
      const row = geometry.rows.filter((n) => workflow.phases.find((p) => p.id === n.id)!.scope === scope);
      expect(new Set(row.map((n) => n.x)).size).toBe(1);
      expect(row.every((n, i) => !i || n.y > row[i - 1]!.y)).toBe(true);
    }
    expect(new Set(geometry.ports).size).toBe(geometry.ports.length);
    expect(geometry.overlaps).toBe(0);
    expect(geometry.nodeOverlaps).toEqual([]);
    expect(geometry.crossings).toEqual([]);
    expect(geometry.clipped).toEqual([]);
    expect(geometry.pageWidth).toBe(geometry.viewportWidth);
    if (!stress) {
      expect(geometry.scrollWidth).toBeLessThanOrEqual(geometry.paneWidth + 1);
      if (width === 1440) {
        expect(geometry.scrollHeight).toBeLessThanOrEqual(geometry.paneHeight + 1);
        expect(geometry.chartBottom).toBeLessThanOrEqual(geometry.viewport);
      } else {
        await expect(page.getByLabel('Diagram zoom', { exact: true })).toHaveText('100%');
        const project = geometry.rows.filter((n) => workflow.phases.find((p) => p.id === n.id)!.scope === 1);
        const sprint = geometry.rows.filter((n) => workflow.phases.find((p) => p.id === n.id)!.scope === 2);
        expect(Math.min(...sprint.map((n) => n.y))).toBeGreaterThan(Math.max(...project.map((n) => n.y)));
        expect(geometry.scrollHeight).toBeGreaterThan(geometry.paneHeight);
      }
    }
  }
  await page.getByRole('checkbox', { name: 'Show transition labels', exact: true }).uncheck();
  await expect(page.locator('.wfb-map-annotation text')).toHaveCount(0);
  await expect(page.locator('.wfb-map-annotation svg').first()).toBeAttached();
  await page.getByRole('checkbox', { name: 'Show transition labels', exact: true }).check();
  await nodes.first().focus();
  for (const phase of workflow.phases) {
    const node = page.locator(`.wfb-map-node[data-phase="${phase.id}"]`);
    await expect(node).toBeFocused();
    const outgoing = await node.locator('xpath=../..').locator('[data-transition]').count();
    await page.keyboard.press('Tab');
    await expect(page.locator(`.wfb-connect-handle[data-after="${phase.id}"]`)).toBeFocused();
    await page.keyboard.press('Tab');
    for (let i = 0; i < outgoing; i++) {
      expect(await page.evaluate(() => document.activeElement?.hasAttribute('data-transition'))).toBe(true);
      await page.keyboard.press('Tab');
    }
    const inserts = await node.locator('xpath=../..').locator('.wfb-insert-handle').count();
    for (let i = 0; i < inserts; i++) await page.keyboard.press('Tab');
  }
  const source = workflow.phases.find((p) => workflow.moves.some((m) => m.fromPhaseId === p.id))!;
  const sourceNode = page.locator(`.wfb-map-node[data-phase="${source.id}"]`);
  await sourceNode.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(sourceNode).toBeFocused();
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  const arrow = page.locator('[data-transition]:focus');
  const index = await arrow.getAttribute('data-transition');
  if (index !== null) {
    await page.keyboard.press('Space');
    await expect(page.getByRole('textbox', { name: 'Transition label', exact: true })).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.locator(`[data-transition="${index}"]`)).toBeFocused();
  }
});

test('A check problem marks its transition and can be fixed from its panel', async ({ page, site }, info) => {
  const workflow = workflowSample().places.get('billing-api')!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  await page.getByRole('button', { name: '1 problem', exact: true }).click();
  const problems = page.getByRole('region', { name: 'Workflow problems', exact: true });
  await expect(problems).toContainText('Choose a sprint check or none.');
  await expect(problems.getByRole('button').first()).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(problems).toHaveCount(0);
  await expect(page.getByRole('button', { name: '1 problem', exact: true })).toBeFocused();
  await page.getByRole('button', { name: '1 problem', exact: true }).click();
  await problems.getByRole('button', { name: /The transition “Findings closed”/ }).click();
  await expect(page.getByRole('textbox', { name: 'Transition label', exact: true })).toHaveValue('Findings closed');
  await expect(page.locator('.wfb-detail-problem')).toContainText('Choose a sprint check or none.');
  if (info.project.name === 'desktop') await expect(page.locator('.wfb-map-edge.wfb-map-problem')).toHaveCount(1);
  await page.getByRole('button', { name: 'Edit what must pass first', exact: true }).click();
  await page.getByRole('combobox', { name: 'Must pass first', exact: true }).selectOption('review_closed');
  await page.getByRole('button', { name: 'Apply rule', exact: true }).click();
  await expect(page.getByRole('button', { name: '1 problem', exact: true })).toHaveCount(0);
});

test('Dragging a connection handle creates the same transition as the popover', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'The popover is the phone path.');
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('button', { name: 'Fit', exact: true }).click();
  const node = page.locator('.wfb-map-node[data-phase="build"]');
  await node.scrollIntoViewIfNeeded();
  await node.hover();
  const handle = page.locator('.wfb-map-node-wrap[data-phase="build"] .wfb-connect-handle');
  const a = (await handle.boundingBox())!;
  const b = (await page.locator('.wfb-map-node[data-phase="done"]').boundingBox())!;
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 8 });
  await page.mouse.up();
  await expect(page.getByRole('dialog', { name: 'Why it moves on', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Close picker', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Transition label', exact: true })).toHaveValue('Build done');
  await expect(page.getByRole('combobox', { name: 'From phase', exact: true })).toHaveValue('build|');
  await expect(page.getByRole('combobox', { name: 'To phase', exact: true })).toHaveValue('done|');
});


test('The phase message opens as steps and editing preserves its exact text', async ({ page, site }, info) => {
  const workflow = [...workflowSample().places.values()][0]!.at(-1)!.workflow;
  const original = 'Plans agreed -> Tests on?\nTests on? -> All teams merged: no: build without tests\nKeep the exact text.';
  workflow.phases.find((p) => p.id === 'build')!.steps = original;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/${info.project.name === 'phone' ? 'text' : 'diagram'}?phase=build`);
  const rows = page.locator('.wfb-step-list > li');
  await expect(rows).toHaveCount(3);
  await expect(rows.nth(0)).toContainText('Plans agreed → Tests on?');
  await expect(rows.nth(0).getByLabel('Question', { exact: true })).toBeVisible();
  await expect(rows.nth(1)).toContainText('Tests on? → All teams merged');
  await expect(rows.nth(1).locator('.muted')).toHaveText('no: build without tests');
  await expect(rows.nth(2)).toHaveText('Keep the exact text.');
  await expect(page.locator('.cm-editor')).toHaveCount(0);
  await page.getByRole('button', { name: 'Edit text', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Contents of steps.md', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Done', exact: true }).click();
  await expect(rows).toHaveCount(3);
  await expect(page.locator('.cm-editor')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Save as version 2', exact: true, includeHidden: true }).first()).toBeDisabled();
  expect(site.server.callsOf('saveDefinition')).toHaveLength(0);
  await page.getByRole('textbox', { name: 'Phase', exact: true }).fill('Build carefully');
  await page.getByRole('button', { name: 'Save as version 2', exact: true }).filter({ visible: true }).click();
  await expect(page.locator('.wfb-state').filter({ visible: true })).toHaveText('Saved as version 2');
  const saved = site.server.callsOf('saveDefinition').at(-1)!.body.workflow as { phases: { id: string; steps: string }[] };
  expect(saved.phases.find((p) => p.id === 'build')!.steps).toBe(original);
});


test('A transition between columns stays horizontal at its source height', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the Text view.');
  const workflow = [...workflowSample().places.values()][0]!.at(-1)!.workflow;
  workflow.moves.push({ ...workflow.moves[0]!, fromPhaseId: 'define', toPhaseId: 'plan', gate: '', label: 'Begin sprint' });
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  for (const width of [1440, 1000]) {
    await page.setViewportSize({ width, height: 900 });
    await page.getByRole('button', { name: 'Fit', exact: true }).click();
    const connector = page.locator('.wfb-map-route[data-kind="cross"]');
    await expect(connector).toHaveCount(1);
    const geometry = await connector.evaluate((path: SVGPathElement) => {
      const source = document.querySelector<HTMLElement>('.wfb-map-node-wrap[data-phase="define"]')!;
      const start = path.getPointAtLength(0), end = path.getPointAtLength(path.getTotalLength());
      return { startX: start.x, endX: end.x, startY: start.y, endY: end.y, sourceRight: source.offsetLeft + source.offsetWidth, sourceTop: source.offsetTop, sourceBottom: source.offsetTop + source.offsetHeight };
    });
    expect(geometry.startX).toBe(geometry.sourceRight);
    expect(geometry.endX).toBeGreaterThan(geometry.startX);
    expect(geometry.startY).toBe(geometry.endY);
    expect(geometry.startY).toBeGreaterThan(geometry.sourceTop);
    expect(geometry.startY).toBeLessThan(geometry.sourceBottom);
    await expect(page.getByRole('button', { name: /1 Define → 3 Plan: Begin sprint/ })).toHaveCount(1);
  }
});


function nextDraft(server: import('./support/workflow-server').Fixture) {
  const workflow = workflowSample().shipped;
  workflow.phases = workflow.phases.filter((p) => ['define', 'plan', 'build', 'done'].includes(p.id));
  workflow.phases.forEach((p) => { p.name = p.name.replace(/^\d+\s+/, ''); });
  const ids = new Set(workflow.phases.map((p) => p.id));
  workflow.moves = workflow.moves.filter((m) => ids.has(m.fromPhaseId) && ids.has(m.toPhaseId));
  workflow.moves.push({ ...workflow.moves[0]!, fromPhaseId: 'build', toPhaseId: 'done', label: 'All teams merged', gate: 'tasks_done' });
  server.state.templates = workflowSample().shipped;
  server.state.overrides.set('service', [{ version: 1, workflow, savedAt: Date.now() }]);
}

test('The next-step picker adds a template and its move, and Undo restores the draft', async ({ page, site }, info) => {
  nextDraft(site.server);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  const phone = info.project.name === 'phone';
  if (phone) await page.locator('.wfb-after-phase[data-after="build"]').click();
  else {
    await page.locator('.wfb-map-node[data-phase="build"]').focus();
    await page.keyboard.press('Tab');
    await expect(page.locator('.wfb-connect-handle[data-after="build"]')).toBeFocused();
    await page.keyboard.press('Enter');
  }
  const picker = page.getByRole('dialog', { name: 'What comes next', exact: true });
  await expect(picker.getByRole('combobox', { name: 'Search phases and workers', exact: true })).toBeFocused();
  if (!phone) {
    // Chromium can include the scrolling list itself in sequential focus.
    for (let i = 0; i < 3 && await picker.count(); i++) await page.keyboard.press('Tab');
    await expect(picker).toHaveCount(0);
    await expect(page.locator('.wfb-connect-handle[data-after="build"]')).not.toBeFocused();
    await page.locator('.wfb-connect-handle[data-after="build"]').focus();
    await page.keyboard.press('Enter');
  }
  await expect(picker.getByRole('group', { name: 'Suggested next', exact: true }).getByRole('option').first()).toContainText('Verify');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toHaveValue('Verify');
  await expect(page.locator('.wfb-added')).toContainText('Added Verify after Build');
  expect(site.server.callsOf('saveDefinition')).toHaveLength(0);
  const changed = site.server.callsOf('checkDefinition').at(-1)!.body.workflow as import('@lgtm/api/work').Workflow;
  const verify = changed.phases.find((p) => p.name === 'Verify')!;
  expect(verify.steps.length).toBeGreaterThan(100);
  expect(changed.phases.map((p) => p.name)).toEqual(['Define', 'Plan', 'Build', 'Verify', 'Done']);
  expect(changed.moves.at(-1)).toMatchObject({ fromPhaseId: 'build', toPhaseId: verify.id, label: 'All teams merged', by: 1, gate: 'tasks_done' });
  await page.getByRole('button', { name: 'Undo addition', exact: true }).click();
  await expect(page.locator('.wfb-added')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Save as version 2', exact: true, includeHidden: true }).first()).toBeDisabled();
});

test('The picker adds a worker and focuses its empty steps', async ({ page, site }, info) => {
  nextDraft(site.server);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  if (info.project.name === 'phone') await page.locator('.wfb-after-phase[data-after="build"]').click();
  else await page.locator('.wfb-connect-handle[data-after="build"]').click({ force: true });
  await page.getByRole('combobox', { name: 'Search phases and workers', exact: true }).fill('writes tests');
  await page.getByRole('option', { name: /test-writer/ }).click();
  await expect(page.getByRole('combobox', { name: 'Done by', exact: true })).toHaveValue('test-writer');
  await expect(page.getByRole('textbox', { name: 'Contents of steps.md', exact: true })).toBeFocused();
  await expect(page.getByRole('textbox', { name: 'Contents of steps.md', exact: true })).toHaveText('');
  await expect(page.locator('.wfb-added')).toContainText('test-writer');
});

test('Empty-canvas drops stay provisional, and target drops open the move rules', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'The sheet is the phone path.');
  nextDraft(site.server);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  const handle = page.locator('.wfb-connect-handle[data-after="build"]');
  await handle.focus();
  let a = (await handle.boundingBox())!;
  const pane = (await page.locator('.wfb-map-scroll').boundingBox())!;
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(a.x + a.width / 2 + 5, a.y + a.height / 2);
  await page.mouse.up();
  await expect(page.getByRole('combobox', { name: 'Search phases and workers', exact: true })).toBeFocused();
  await expect(page.locator('.wfb-ghost-node')).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(pane.x + pane.width - 30, pane.y + pane.height - 60, { steps: 8 });
  await expect(page.locator('.wfb-map-drag')).toBeVisible();
  await page.mouse.up();
  await expect(page.locator('.wfb-ghost-node')).toBeVisible();
  await expect(page.getByRole('combobox', { name: 'Search phases and workers', exact: true })).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(page.locator('.wfb-ghost-node')).toHaveCount(0);
  await expect(handle).toBeFocused();
  await expect(page.locator('.wfb-map-node')).toHaveCount(4);
  await expect(page.locator('.wfb-map-route')).toHaveCount(3);
  a = (await handle.boundingBox())!;
  const b = (await page.locator('.wfb-map-node[data-phase="done"]').boundingBox())!;
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 8 });
  await expect(page.locator('.wfb-map-drop-target')).toHaveAttribute('data-phase', 'done');
  await page.mouse.up();
  await expect(page.getByRole('dialog', { name: 'Why it moves on', exact: true })).toBeVisible();
  await expect(page.locator('.wfb-transition-detail').getByRole('textbox', { name: 'Transition label', exact: true })).toHaveValue('Build done');
  await expect(page.locator('.wfb-map-route')).toHaveCount(4);
});

test('A connector plus inserts one phase and rewires only that transition', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the Text view.');
  nextDraft(site.server);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  await page.locator('.wfb-insert-handle[data-insert="2"]').click();
  const picker = page.getByRole('dialog', { name: 'What comes next', exact: true });
  await expect(picker.getByRole('group', { name: 'Add a worker to this phase', exact: true })).toHaveCount(0);
  await picker.getByRole('option', { name: /^Verify/ }).click();
  await expect(page.locator('.wfb-map-node')).toHaveCount(5);
  await expect(page.locator('.wfb-map-route')).toHaveCount(4);
  const changed = site.server.callsOf('checkDefinition').at(-1)!.body.workflow as import('@lgtm/api/work').Workflow;
  const id = changed.phases.find((p) => p.name === 'Verify')!.id;
  expect(changed.moves.some((m) => m.fromPhaseId === 'build' && m.toPhaseId === 'done')).toBe(false);
  expect(changed.moves.slice(-2)).toMatchObject([
    { fromPhaseId: 'build', toPhaseId: id, label: 'All teams merged', by: 1, gate: 'tasks_done' },
    { fromPhaseId: id, toPhaseId: 'done', label: 'Verify done', by: 1, gate: '' },
  ]);
  await page.getByRole('button', { name: 'Undo addition', exact: true }).click();
  await expect(page.locator('.wfb-map-node')).toHaveCount(4);
  await expect(page.locator('.wfb-map-route')).toHaveCount(3);
});

test('Adding a phase preserves the side-by-side demo and keeps insertion buttons clear', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the Text view.');
  const workflow = [...workflowSample().places.values()][0]!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  await expect(page.locator('.wfb-map-chart')).toHaveAttribute('data-stacked', 'false');
  const checkButtons = async () => {
    const collisions = await page.locator('.wfb-map').evaluate((map) => {
      const labels = [...map.querySelectorAll('.wfb-map-annotation > rect')].map((el) => el.getBoundingClientRect());
      const buttons = [...map.querySelectorAll('.wfb-insert-handle')].map((el) => el.getBoundingClientRect());
      const nodeButtons = [...map.querySelectorAll('.wfb-connect-handle')].map((el) => el.getBoundingClientRect());
      const overlaps = (a: DOMRect, b: DOMRect) => a.left < b.right && a.right > b.left && a.top < b.bottom && a.bottom > b.top;
      const collisions = buttons.flatMap((a, i) => [...labels, ...nodeButtons, ...buttons.slice(i + 1)].filter((b) => overlaps(a, b)).map(() => i));
      const chart = map.querySelector('.wfb-map-chart')!.getBoundingClientRect();
      buttons.forEach((b, i) => { if (b.left < chart.left || b.right > chart.right) collisions.push(i); });
      for (const path of map.querySelectorAll<SVGPathElement>('.wfb-map-route')) {
        const matrix = path.getScreenCTM()!;
        for (let d = 0; d <= path.getTotalLength(); d += 2) {
          const p = path.getPointAtLength(d).matrixTransform(matrix);
          buttons.forEach((b, i) => { if (p.x >= b.left && p.x <= b.right && p.y >= b.top && p.y <= b.bottom) collisions.push(i); });
        }
      }
      return collisions;
    });
    expect(collisions).toEqual([]);
  };
  await checkButtons();
  const zoom = await page.getByLabel('Diagram zoom', { exact: true }).textContent();
  await page.locator('.wfb-connect-handle[data-after="build"]').focus();
  await page.keyboard.press('Enter');
  await page.getByRole('option', { name: /^Blank phase/ }).click();
  await expect(page.locator('.wfb-map-chart')).toHaveAttribute('data-stacked', 'false');
  await expect(page.getByLabel('Diagram zoom', { exact: true })).toHaveText(zoom!);
  await checkButtons();
  await expect(page.locator('.wfb-added')).toContainText('Added New phase after Build');
  await expect(page.locator('.wfb-added')).toContainText('when Build done');
  const changed = site.server.callsOf('checkDefinition').at(-1)!.body.workflow as import('@lgtm/api/work').Workflow;
  expect(changed.moves.at(-1)!.label).toBe('Build done');
  expect(changed.phases.find((p) => p.id === 'build')!.name).toBe('4 Build');
  await page.getByRole('button', { name: 'Fit', exact: true }).click();
  await expect(page.locator('.wfb-map-chart')).toHaveAttribute('data-stacked', 'false');
  expect(parseInt((await page.getByLabel('Diagram zoom', { exact: true }).textContent())!)).toBeGreaterThanOrEqual(70);
  await checkButtons();
  await page.setViewportSize({ width: 1000, height: 900 });
  await page.getByRole('button', { name: 'Fit', exact: true }).click();
  await expect(page.locator('.wfb-map-chart')).toHaveAttribute('data-stacked', 'true');
  await checkButtons();
});

test('Node, transition and ghost pickers fit inside the canvas beside their anchor', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the sheet.');
  const workflow = [...workflowSample().places.values()][0]!.at(-1)!.workflow;
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  for (const width of [1440, 1000]) {
    await page.setViewportSize({ width, height: 900 });
    for (const selector of ['.wfb-connect-handle[data-after="build"]', '.wfb-insert-handle']) {
      const button = page.locator(selector).first();
      await button.focus(); await page.keyboard.press('Enter');
      const picker = page.locator('.wfb-next-popover');
      await expect(picker).toBeVisible();
      await expect(picker.getByRole('combobox')).toHaveAttribute('placeholder', 'Search phases and workers');
      await expect.poll(async () => {
        const box = (await picker.boundingBox())!, canvas = (await page.locator('.wfb-map-scroll').boundingBox())!;
        const anchor = (await button.boundingBox())!;
        const room = Math.max(anchor.x - canvas.x, canvas.x + canvas.width - anchor.x - anchor.width);
        const gap = Math.min(Math.abs(box.x - anchor.x - anchor.width), Math.abs(box.x + box.width - anchor.x));
        return {
          inside: box.x >= canvas.x && box.y >= canvas.y && box.x + box.width <= canvas.x + canvas.width && box.y + box.height <= canvas.y + canvas.height,
          size: box.width <= 320 && box.height <= 360,
          beside: room < box.width + 8 || gap <= 9,
        };
      }).toEqual({ inside: true, size: true, beside: true });
      await page.keyboard.press('Escape');
    }
    const button = page.locator('.wfb-connect-handle[data-after="build"]');
    await button.focus();
    const anchor = (await button.boundingBox())!, canvas = (await page.locator('.wfb-map-scroll').boundingBox())!;
    await page.mouse.move(anchor.x + anchor.width / 2, anchor.y + anchor.height / 2); await page.mouse.down();
    await page.mouse.move(canvas.x + canvas.width - 35, canvas.y + canvas.height - 60, { steps: 8 }); await page.mouse.up();
    await expect(page.locator('.wfb-ghost-node')).toBeVisible();
    const box = (await page.locator('.wfb-next-popover').boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(canvas.x);
    expect(box.y).toBeGreaterThanOrEqual(canvas.y);
    expect(box.x + box.width).toBeLessThanOrEqual(canvas.x + canvas.width);
    expect(box.y + box.height).toBeLessThanOrEqual(canvas.y + canvas.height);
    await page.keyboard.press('Escape');
  }
});

test('An added worst-case phase is revealed after the narrow header resizes', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'Phones use the Text view.');
  const workflow = [...workflowSample(true).places.values()][0]!.at(-1)!.workflow;
  workflow.phases.find((p) => p.id === 'review')!.name = ''; // Keep a problem badge visible, as in the worst-case sample.
  site.server.state.overrides.set('service', [{ workflow, version: 1, savedAt: Date.now() }]);
  await page.setViewportSize({ width: 1000, height: 900 });
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop/diagram`);
  await page.locator('.wfb-connect-handle[data-after="build"]').focus(); await page.keyboard.press('Enter');
  await page.getByRole('option', { name: /^Blank phase/ }).click();
  await expect.poll(async () => {
    const node = (await page.locator('.wfb-map-node[aria-current="true"]').boundingBox())!;
    const pane = (await page.locator('.wfb-map-scroll').boundingBox())!;
    return node.y >= pane.y && node.y + node.height <= pane.y + pane.height;
  }).toBe(true);
});
