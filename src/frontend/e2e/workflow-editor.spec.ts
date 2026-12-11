import { AgentRole } from '@lgtm/api/agents';
import { MoveActor, PhaseScope, type Workflow } from '@lgtm/api/work';
import { WorkflowScope } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import { workflowTest, repository, type Fixture } from './support/workflow-server';
const exact = { exact: true };
const stall = { on: true, workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 };
const stallSaved = (server: Fixture) => server.callsOf('setServiceSettings').map((c) => (c.body.settings as { stall: typeof stall }).stall);
const saves = (server: Fixture) => server.callsOf('saveWorkflow');
const status = (page: Page) => page.locator('.wfb-state').filter({ visible: true });

workflowTest('Stall watch shows the mock\'s values from the server and saves each change on the revision that the page read', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=stall-watch`);
  const values: [string, number][] = [['Assigned, not started', 5], ['Worker, no output', 10], ['Lead, no output', 20], ['Replace the worker', 3],
    ['Wait after a usage limit', 5], ['Try again', 12], ['Restart after a crash', 1], ['Close an idle team', 60]];
  for (const [name, value] of values) await expect(page.getByRole('spinbutton', { name, ...exact })).toHaveValue(String(value));
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('switch', { name: 'Wake it once first', ...exact })).toHaveAttribute('aria-checked', 'true');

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
  await page.getByRole('switch', { name: 'Wake it once first', ...exact }).click();
  await expect.poll(() => stallSaved(site.server).length).toBe(2);
  expect(stallSaved(site.server)[1]).toMatchObject({ workerMinutes: 15, wakeOnce: false });
  expect(site.server.callsOf('setServiceSettings')[1]!.body.baseRevision).toBe(8n);
  await page.getByRole('switch', { name: 'Stall watch', ...exact }).click();
  await expect.poll(() => stallSaved(site.server).length).toBe(3);
  expect(stallSaved(site.server)[2]).toMatchObject({ on: false });
  await expect(page.getByRole('switch', { name: 'Stall watch', ...exact })).toHaveAttribute('aria-checked', 'false');
});

workflowTest('Settings → Workflow shows the order and sets the defaults of the service\'s override, cloning the shipped workflow first', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/settings?section=workflow`);
  const overrides = page.getByRole('list', { name: 'Your overrides', ...exact });
  await expect(overrides).toContainText('Not found. The default is used.');
  const repositories = page.getByRole('list', { name: 'One repository', ...exact });
  await expect(repositories.getByRole('link', { name: 'Workflow repository', ...exact })).toBeVisible();
  await expect(repositories).toContainText('No .lgtm folder');
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'true');
  await expect(page.getByRole('spinbutton', { name: 'Review rounds', ...exact })).toHaveValue('3');

  // The first change clones the shipped workflow as the service's override, with the change.
  await page.getByRole('switch', { name: 'Agent review', ...exact }).click();
  await expect.poll(() => saves(site.server).length).toBe(1);
  const first = saves(site.server)[0]!;
  expect(first.body).toMatchObject({ scope: WorkflowScope.SERVICE, baseVersion: 0 });
  expect(first.key).toMatch(/^[0-9a-f]{32}$/);
  const clone = first.body.workflow as Workflow;
  expect(clone.phases.map((p) => p.id)).toEqual(['define', 'plan', 'build', 'done']);
  expect(clone.settings).toMatchObject({ agentReview: false, testsFirst: true, fullRounds: 3 });
  await expect(overrides).toContainText('Version 1');
  await expect(page.getByRole('switch', { name: 'Agent review', ...exact })).toHaveAttribute('aria-checked', 'false');

  // The next change edits that override's latest version.
  const rounds = page.getByRole('spinbutton', { name: 'Review rounds', ...exact });
  await rounds.fill('5');
  await rounds.press('Tab');
  await expect.poll(() => saves(site.server).length).toBe(2);
  expect(saves(site.server)[1]!.body).toMatchObject({ scope: WorkflowScope.SERVICE, baseVersion: 1 });
  expect((saves(site.server)[1]!.body.workflow as Workflow).settings).toMatchObject({ agentReview: false, fullRounds: 5 });
  await expect(overrides).toContainText('Version 2');

  // A repository's own override shows after "Check again", which reads the files again.
  site.server.state.overrides.set(repository.id, [{ version: 1, savedAt: Date.now(), workflow: clone }]);
  const before = site.server.callsOf('listWorkflows').length;
  await page.getByRole('button', { name: 'Check again', ...exact }).click();
  await expect.poll(() => site.server.callsOf('listWorkflows').length).toBe(before + 1);
  await expect(repositories).toContainText('.lgtm/build-loop.json');
});

workflowTest('A repository workflow is copied, edited, validated, saved, restored, conflicted and deleted', async ({ page, site }, info) => {
  const phone = info.project.name === 'phone';
  const visibleSave = () => page.getByRole('button', { name: /Save as version \d+|^Save$/, exact: false }).filter({ visible: true });
  const nav = page.getByRole('navigation', { name: 'Workflow phases', exact: true, includeHidden: true });
  const choose = async (name: string) => {
    await expect(nav).toBeAttached();
    if (phone && !await nav.isVisible()) await page.getByRole('button', { name: 'Phases', exact: true }).click();
    await nav.getByRole('button', { name: new RegExp('^' + name + ' ') }).click();
    await expect(page.getByRole('textbox', { name: 'Phase name', exact: true })).toHaveValue(name);
  };
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('table', { name: 'Workflows', exact: true }).getByRole('link', { name: 'Build loop', exact: true }).click();
  await page.getByRole('button', { name: 'Make a copy for this server', exact: true }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Name', exact: true }).fill('Repository loop');
  await dialog.getByRole('button', { name: 'A repository', exact: true }).click();
  await dialog.getByRole('combobox', { name: 'A repository', exact: true }).selectOption(repository.id);
  await dialog.getByRole('button', { name: 'Create', exact: true }).click();
  await expect(page).toHaveURL(/workflows\/repo\/wf-repo\/phases/);
  expect(saves(site.server)[0]!.body).toMatchObject({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id, baseVersion: 0 });
  expect(saves(site.server)[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await choose('Build');
  if (phone) await page.getByRole('button', { name: 'Phases', exact: true }).click();
  await nav.getByRole('button', { name: 'Add phase', exact: true }).last().click();
  await page.getByRole('textbox', { name: 'Phase name', exact: true }).fill('Check');
  await page.getByRole('button', { name: 'New block', exact: true }).click();
  await page.getByRole('textbox', { name: 'Block name', exact: true }).fill('Read the change');
  await page.getByRole('combobox', { name: 'Role', exact: true }).selectOption({ label: 'Reviewer' });
  await page.getByRole('textbox', { name: 'Contents of steps.md', exact: true }).fill('Read every changed file.');
  await choose('Build');
  const add = page.getByRole('group', { name: 'Add move', exact: true });
  await add.getByRole('combobox', { name: 'To', exact: true }).selectOption({ label: 'Check › Read the change' });
  await add.getByRole('textbox', { name: 'Label', exact: true }).fill('Built');
  await add.getByRole('combobox', { name: 'Gate', exact: true }).selectOption('tasks_done');
  await add.getByRole('combobox', { name: 'Made by', exact: true }).selectOption('2');
  await add.getByRole('button', { name: 'Add move', exact: true }).click();
  await page.getByRole('link', { name: 'Loop settings', exact: true }).click();
  await page.getByRole('switch', { name: 'Agent review', exact: true }).click();
  await page.getByRole('switch', { name: 'Owner approves mockups before planning', exact: true }).click();
  await expect(visibleSave()).toBeEnabled();
  await visibleSave().click();
  await expect(status(page)).toHaveText('Saved as version 2');
  const second = saves(site.server)[1]!;
  expect(second.body).toMatchObject({ baseVersion: 1 });
  const saved = second.body.workflow as Workflow;
  expect(saved.phases.map((p) => p.name)).toEqual(['Define', 'Plan', 'Build', 'Check', 'Done']);
  const check = saved.phases[3]!;
  expect(check.scope).toBe(PhaseScope.SPRINT);
  expect(check.blocks[0]).toMatchObject({ name: 'Read the change', role: AgentRole.REVIEWER, steps: 'Read every changed file.' });
  expect(saved.moves.at(-1)).toMatchObject({ fromPhaseId: 'build', fromBlockId: '', toPhaseId: check.id, toBlockId: check.blocks[0]!.id, label: 'Built', gate: 'tasks_done', by: MoveActor.OWNER });
  expect(saved.settings).toMatchObject({ agentReview: false, mockupApprovalBeforePlanning: false });

  // A refused save preserves the draft and offers the competing version.
  site.server.saveElsewhere(repository.id, (w) => { w.name = 'Changed elsewhere'; });
  await page.getByRole('textbox', { name: 'Workflow name', exact: true }).fill('Repository loop, again');
  await expect(visibleSave()).toBeEnabled(); await visibleSave().click();
  await expect(page.getByRole('alert')).toContainText('Someone saved version 3 while you were editing.');
  await page.getByRole('button', { name: 'Keep editing', exact: true }).click();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Repository loop, again');
  await page.getByRole('button', { name: 'Discard', exact: true }).filter({ visible: true }).click();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Repository loop');
  await page.reload();
  await expect(page.getByRole('textbox', { name: 'Workflow name', exact: true })).toHaveValue('Changed elsewhere');

  await page.getByRole('link', { name: /^History/ }).click();
  await page.getByRole('row').filter({ hasText: 'Version 1' }).getByRole('button', { name: 'Open in editor', exact: true }).click();
  await expect(status(page)).toHaveText('Version 1 is in the editor');
  await expect(visibleSave()).toBeEnabled(); await visibleSave().click();
  await expect(status(page)).toHaveText('Saved as version 4');
  const restored = saves(site.server).at(-1)!;
  expect(restored.body).toMatchObject({ baseVersion: 3 });
  expect((restored.body.workflow as Workflow).phases).toHaveLength(4);
  await page.getByRole('button', { name: 'Workflow actions', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Delete workflow', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText("LGTM Studio's workflow from their next sprint");
  await page.getByRole('dialog').getByRole('button', { name: 'Delete workflow', exact: true }).click();
  await expect(page).toHaveURL(/#\/workflows$/);
  expect(site.server.callsOf('deleteWorkflow')[0]!.body).toMatchObject({ scope: WorkflowScope.REPOSITORY, repositoryId: repository.id });
  expect(site.server.callsOf('deleteWorkflow')[0]!.key).toMatch(/^[0-9a-f]{32}$/);
  await expect(page.getByRole('table', { name: 'Workflows', exact: true }).getByRole('link', { name: 'Build loop', exact: true })).toBeVisible();
});
