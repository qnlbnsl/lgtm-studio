import { MoveActor, PhaseScope, type Workflow } from '@lgtm/api/work';
import { DefinitionDecision, DefinitionScope } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import { workflowTest, repository, type Fixture } from './support/workflow-server';
const exact = { exact: true };
const stall = { on: true, workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 };
const stallSaved = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => (c.body.settings as { stall: typeof stall }).stall);
const saves = (server: Fixture) => server.callsOf('saveDefinition');
const status = (page: Page) => page.locator('.wfb-state').filter({ visible: true });

workflowTest('Stall watch shows the mock\'s values from the server and saves each change on the revision that the page read', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=stall-watch`);
  const values: [string, number][] = [['Assigned, not started', 5], ['Worker, no output', 10], ['Lead, no output', 20], ['Replace the worker', 3],
    ['Wait after a usage limit', 5], ['Try again', 12], ['Restart after a crash', 1], ['Close an idle team', 60]];
  for (const [name, value] of values) await expect(page.getByRole('spinbutton', { name, ...exact })).toHaveValue(String(value));
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('switch', { name: 'Wake it once first', ...exact })).toHaveCount(0);

  // A number is saved when the field is left, with every other value as the server sent it.
  const worker = page.getByRole('spinbutton', { name: 'Worker, no output', ...exact });
  await worker.fill('15');
  await worker.press('Tab');
  await expect.poll(() => stallSaved(site.server).length).toBe(1);
  expect(stallSaved(site.server)[0]).toMatchObject({ ...stall, workerMinutes: 15 });
  expect(site.server.callsOf('setServiceSettings')[0]!.body.baseRevision).toBe(7n);
  expect(site.server.callsOf('setServiceSettings')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(worker).toHaveValue('15');

  // A value outside the contract's range is not sent, and the field shows the stored value again.
  const idle = page.getByRole('spinbutton', { name: 'Close an idle team', ...exact });
  await idle.fill('2');
  await idle.press('Tab');
  await expect(idle).toHaveValue('60');

  // Switches save at once, on the revision that the last save made.
  await page.getByRole('switch', { name: 'Stall watch', ...exact }).click();
  await expect.poll(() => stallSaved(site.server).length).toBe(2);
  expect(stallSaved(site.server)[1]).toMatchObject({ workerMinutes: 15, on: false, wakeOnce: true });
  expect(site.server.callsOf('setServiceSettings')[1]!.body.baseRevision).toBe(8n);
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'false');
});

workflowTest('Settings → Workflow sets the defaults of the owner\'s build loop, from the shipped one first', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=workflow`);
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('spinbutton', { name: 'Review rounds', ...exact })).toHaveValue('3');

  // The first change clones the shipped workflow as the service's override, with the change.
  await page.getByRole('switch', { name: 'Agent review', ...exact }).click();
  await expect.poll(() => saves(site.server).length).toBe(1);
  const first = saves(site.server)[0]!;
  expect(first.body).toMatchObject({ ref: { scope: DefinitionScope.GLOBAL, id: 'build-loop' }, baseVersion: 0 });
  expect(first.key).toMatch(/^[0-9a-f]{32}$/);
  const clone = first.body.workflow as Workflow;
  expect(clone.phases.map((p) => p.id)).toEqual(['define', 'plan', 'build', 'done']);
  expect(clone.settings).toMatchObject({ agentReview: false, testsFirst: true, fullRounds: 3 });
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'false');

  // The next change edits that override's latest version.
  const rounds = page.getByRole('spinbutton', { name: 'Review rounds', ...exact });
  await rounds.fill('5');
  await rounds.press('Tab');
  await expect.poll(() => saves(site.server).length).toBe(2);
  expect(saves(site.server)[1]!.body).toMatchObject({ ref: { scope: DefinitionScope.GLOBAL, id: 'build-loop' }, baseVersion: 1 });
  expect((saves(site.server)[1]!.body.workflow as Workflow).settings).toMatchObject({ agentReview: false, fullRounds: 5 });
});

workflowTest('A repository workflow is copied, edited, validated, saved, restored, conflicted and deleted', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  const visibleSave = () => page.getByRole('button', { name: /Save as version \d+/, exact: false }).filter({ visible: true });
  const choose = async (name: string, id: string) => {
    if (phone) {
      const nav = page.getByRole('navigation', { name: 'Workflow phases', exact: true, includeHidden: true });
      await expect(nav).toBeAttached();
      if (!await nav.isVisible()) await page.getByRole('button', { name: 'Close details', exact: true }).click();
      await nav.locator(`[data-select="${id}"]`).first().click();
    } else await page.locator(`.wfb-map-node[data-phase="${id}"]`).click();
    await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toHaveValue(name);
  };
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('table', { name: 'Workflows', exact: true }).getByRole('link', { name: 'Build loop', exact: true }).click();
  await page.getByRole('button', { name: 'Copy to…', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Repository loop');
  await dialog.getByRole('combobox', { name: 'For', exact: true }).selectOption(repository.id);
  await expect(dialog.getByRole('region', { name: 'Files that change', exact: true }).locator('code').first()).toHaveText('.lgtm/workflows/repository-loop.json');
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page).toHaveURL(/workflows\/flow\/repo:wf-repo\/repository-loop/);
  expect(saves(site.server)[0]!.body).toMatchObject({ ref: { scope: DefinitionScope.REPOSITORY, repositoryId: repository.id, id: 'repository-loop' }, baseVersion: 0 });
  expect(saves(site.server)[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await choose('Build', 'build');
  await page.getByRole('button', { name: 'Edit text', exact: true }).click();
  await page.getByRole('textbox', { name: 'Contents of steps.md', exact: true }).fill('Build the agreed plan.');
  await page.getByRole('toolbar').getByRole('button', { name: 'Add phase', exact: true }).click();
  await page.getByRole('dialog', { name: 'What comes next', exact: true }).getByRole('combobox', { name: 'Column', exact: true }).selectOption('2');
  await page.getByRole('dialog', { name: 'What comes next', exact: true }).getByRole('option', { name: /^Blank phase/ }).click();
  const phaseName = page.getByRole('textbox', { name: 'Phase', exact: true });
  await expect(phaseName).toBeFocused();
  await phaseName.fill('Check');
  await page.getByRole('button', { name: 'Add block', exact: true }).click();
  await page.getByRole('textbox', { name: 'Block name', exact: true }).fill('Read the change');
  await page.getByRole('combobox', { name: 'Done by', exact: true }).selectOption('reviewer');
  await page.getByRole('button', { name: 'Edit text', exact: true }).click();
  await page.getByRole('textbox', { name: 'Contents of steps.md', exact: true }).fill('Read every changed file.');
  await choose('Build', 'build');
  await page.getByRole('button', { name: 'Add transition', exact: true }).click();
  const transition = page.getByRole('dialog', { name: 'Add transition', exact: true });
  await transition.getByRole('combobox', { name: 'To phase', exact: true }).selectOption({ label: 'Check › Read the change' });
  await transition.getByRole('button', { name: 'Add transition', exact: true }).click();
  await page.getByRole('textbox', { name: 'Transition label', exact: true }).fill('Built');
  await page.getByRole('button', { name: 'Add rule', exact: true }).click();
  const rule = page.getByRole('dialog', { name: 'Add rule', exact: true });
  await rule.getByRole('button', { name: /Must pass first/ }).click();
  await rule.getByRole('combobox', { name: 'Must pass first', exact: true }).selectOption('tasks_done');
  await rule.getByRole('button', { name: 'Apply rule', exact: true }).click();
  await page.getByRole('button', { name: 'Edit who moves it', exact: true }).click();
  await rule.getByRole('combobox', { name: 'Who moves it', exact: true }).selectOption('2');
  await rule.getByRole('button', { name: 'Apply rule', exact: true }).click();
  await page.getByRole('button', { name: 'Workflow details', exact: true }).click();
  await page.getByRole('switch', { name: 'Agent review', exact: true }).click();
  await page.getByRole('switch', { name: 'Owner approves mockups before planning', exact: true }).click();
  await page.getByRole('button', { name: '1 file changes', exact: true }).click();
  await expect(page.getByRole('region', { name: 'Files that change', exact: true })).toContainText('.lgtm/workflows/repository-loop.json');
  await expect(visibleSave()).toBeEnabled();
  await visibleSave().click();
  await expect(status(page)).toHaveText('Saved as version 2');
  const second = saves(site.server)[1]!;
  expect(second.body).toMatchObject({ baseVersion: 1 });
  const saved = second.body.workflow as Workflow;
  expect(saved.phases.map((p) => p.name)).toEqual(['Define', 'Plan', 'Build', 'Done', 'Check']);
  const check = saved.phases[4]!;
  expect(check.scope).toBe(PhaseScope.SPRINT);
  expect(check.blocks[0]).toMatchObject({ name: 'Read the change', agent: 'reviewer', steps: 'Read every changed file.' });
  expect(saved.phases.find((p) => p.id === 'build')!.steps).toBe('Build the agreed plan.');
  expect(saved.moves.at(-1)).toMatchObject({ fromPhaseId: 'build', fromBlockId: '', toPhaseId: check.id, toBlockId: check.blocks[0]!.id, label: 'Built', gate: 'tasks_done', by: MoveActor.OWNER });
  expect(saved.settings).toMatchObject({ agentReview: false, mockupApprovalBeforePlanning: false });

  site.server.saveElsewhere(`2/${repository.id}/repository-loop`, (w) => { w.name = 'Changed elsewhere'; });
  await page.getByRole('textbox', { name: 'Workflow name', exact: true }).fill('Repository loop, again');
  await expect(visibleSave()).toBeEnabled(); await visibleSave().click();
  await expect(page.getByRole('alert')).toContainText('Someone saved version 3 while you were editing.');
  await page.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Repository loop, again');
  await page.getByRole('button', { name: 'Discard changes', exact: true }).filter({ visible: true }).click();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Repository loop');
  await page.reload();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Changed elsewhere');
  await page.getByRole('row').filter({ hasText: 'Version 1' }).getByRole('button', { name: 'Open in editor', exact: true }).click();
  await expect(status(page)).toHaveText('Version 1 is in the editor');
  await expect(visibleSave()).toBeEnabled(); await visibleSave().click();
  await expect(status(page)).toHaveText('Saved as version 4');
  const restored = saves(site.server).at(-1)!;
  expect(restored.body).toMatchObject({ baseVersion: 3 });
  expect((restored.body.workflow as Workflow).phases).toHaveLength(4);
  await page.getByRole('button', { name: 'Actions', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Delete', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('New runs use the version before it');
  await page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page).toHaveURL(/#\/workflows$/);
  expect(site.server.callsOf('decideDefinition')[0]!.body).toMatchObject({ ref: { repositoryId: repository.id, id: 'repository-loop' }, version: 0, decision: DefinitionDecision.RETIRE });
  expect(site.server.callsOf('decideDefinition')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(page.getByRole('table', { name: 'Workflows', exact: true }).getByRole('link', { name: 'Build loop', exact: true })).toBeVisible();
});


workflowTest('The toolbar phase picker keeps its addition undoable until the next edit', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New workflow', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Create', exact: true }).click();
  await page.getByRole('toolbar').getByRole('button', { name: 'Add phase', exact: true }).click();
  const picker = page.getByRole('dialog', { name: 'What comes next', exact: true });
  await picker.getByRole('combobox', { name: 'Column', exact: true }).selectOption('1');
  await picker.getByRole('option', { name: /^Blank phase/ }).click();
  await expect(page.getByRole('textbox', { name: 'Phase', exact: true })).toBeFocused();
  await expect(page.locator('.wfb-added')).toContainText('Added New phase after Define');
  await page.getByRole('button', { name: 'Undo addition', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Save as version 2', exact: true, includeHidden: true }).first()).toBeDisabled();
  await page.getByRole('toolbar').getByRole('button', { name: 'Add phase', exact: true }).click();
  await picker.getByRole('option', { name: /^Blank phase/ }).click();
  await page.getByRole('textbox', { name: 'Phase', exact: true }).fill('A named phase');
  await expect(page.locator('.wfb-added')).toHaveCount(0);
});
