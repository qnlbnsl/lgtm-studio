// Agent profiles, the versions of definitions and the owner's decisions about them, and the run of a project.
import { create } from '@bufbuild/protobuf';
import { WorkflowSchema, type Workflow } from '@lgtm/api/work';
import { AgentProfileSchema, DefinitionCauseSchema, DefinitionDecision, DefinitionKind, DefinitionScope, DefinitionState, WorkflowLimitKind, WorkflowRunState, WorkflowStepState, type AgentProfile } from '@lgtm/api/workflows';
import { expect, type Page } from '@playwright/test';
import type { Kept } from './support/studio/workflows';
import { repository, workflowTest as test } from './support/workflow-server';

const exact = { exact: true };
const commit = 'abcdef0123456789abcdef0123456789abcdef01';
const profile = (prompt: string) => create(AgentProfileSchema, { id: 'writer', name: 'Writer', purpose: 'Writes one page', prompt, tools: ['return_result'], permissions: ['repository.read', 'result.return'] });

test('A person adds an agent, edits it and saves the next version', async ({ page, site }) => {
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('button', { name: 'New agent', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'Name', ...exact }).fill('Contract writer');
  await dialog.getByRole('button', { name: 'Create', ...exact }).click();
  await expect(page).toHaveURL(/#\/workflows\/agent\/global\/contract-writer$/);
  await page.getByRole('textbox', { name: 'Purpose', ...exact }).fill('Writes contracts');
  await page.getByRole('textbox', { name: 'Contents of prompt.md', ...exact }).fill('Write one contract.');
  await page.getByRole('checkbox', { name: /^run_tests/ }).check();
  await expect(page.getByText('run_tests is refused without tests.run.')).toBeVisible();
  await page.getByRole('checkbox', { name: /^tests\.run/ }).check();
  await expect(page.getByText('run_tests is refused without tests.run.')).toHaveCount(0);
  await page.getByRole('button', { name: 'Save as version 2', ...exact }).click();
  await expect(page.locator('.wfb-state')).toHaveText('Saved as version 2');
  const saves = site.server.callsOf('saveDefinition');
  expect(saves[0]!.body).toMatchObject({ ref: { kind: DefinitionKind.AGENT, scope: DefinitionScope.GLOBAL, id: 'contract-writer' }, baseVersion: 0 });
  expect(saves[1]!.body.baseVersion).toBe(1);
  expect(saves[1]!.body.profile as AgentProfile).toMatchObject({ name: 'Contract writer', purpose: 'Writes contracts', prompt: 'Write one contract.', tools: ['return_result', 'run_tests'] });
});

test('A changed file of a repository waits for the owner, who sees the change before approving it', async ({ page, site }) => {
  const ref = { kind: DefinitionKind.AGENT, id: 'writer' };
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') }]);
  site.server.state.proposals.set(repository.id, { ref, kept: { version: 2, savedAt: Date.now(), profile: profile('Write one long page.'), sourceCommit: commit } });
  await page.goto(`${site.origin}/#/workflows`);
  await page.getByRole('table', { name: 'Repositories', ...exact }).getByRole('button', { name: 'Read files', ...exact }).click();
  const waiting = page.getByRole('region', { name: 'Waiting for you', ...exact });
  await expect(waiting).toContainText(commit.slice(0, 9));
  await waiting.getByRole('link', { name: 'Writer', ...exact }).click();
  await expect(page.locator('.wfb-proposal')).toContainText('Active: Version 1');
  await expect(page.locator('.wfb-proposal .af-line.del')).toHaveText('- Write one page.');
  await expect(page.locator('.wfb-proposal .af-line.add')).toHaveText('+ Write one long page.');
  // The owner cannot decide over an edit that is not saved.
  await page.getByRole('textbox', { name: 'Purpose', ...exact }).fill('Writes');
  await expect(page.locator('.wfb-proposal').getByRole('button', { name: 'Approve version 2', ...exact })).toBeDisabled();
  await page.getByRole('button', { name: 'Discard changes', ...exact }).click();
  await page.locator('.wfb-proposal').getByRole('button', { name: 'Approve version 2', ...exact }).click();
  await expect.poll(() => site.server.callsOf('decideDefinition').length).toBe(1);
  expect(site.server.callsOf('decideDefinition')[0]!.body).toMatchObject({ ref: { ...ref, repositoryId: repository.id }, version: 2, decision: DefinitionDecision.APPROVE,
    replaces: [{ version: { version: 2 }, active: { ref: { scope: DefinitionScope.REPOSITORY }, version: 1 } }] });
  await expect(page.locator('.wfb-proposal')).toHaveCount(0);
  await expect(page.getByRole('textbox', { name: 'Purpose', ...exact })).toBeVisible();
});

test('A proposed change of a repository shows its files and is approved only from a commit', async ({ page, site }) => {
  const ref = { kind: DefinitionKind.AGENT, scope: DefinitionScope.REPOSITORY, repositoryId: repository.id, id: 'writer' };
  const cause = create(DefinitionCauseSchema, { cause: { case: 'suggestion', value: { id: 'lesson', text: 'Name the file first.' } } });
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') },
    { version: 2, savedAt: Date.now(), profile: profile('Write one page.\n\nName the file first.'), state: DefinitionState.PROPOSED, cause, before: profile('Write one page.') }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer?version=2`);
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal).toContainText('Not in a commit');
  await expect(proposal).toContainText('Suggestion: Name the file first.');
  await expect(proposal).toContainText('.lgtm/agents/writer/prompt.md');
  await expect(proposal.locator('.af-line.add')).toHaveText(['+ ', '+ Name the file first.']);
  const approve = proposal.getByRole('button', { name: 'Approve version 2', ...exact });
  await expect(approve).toHaveCount(0);
  await proposal.getByRole('button', { name: 'Write files', ...exact }).click();
  await expect.poll(() => site.server.callsOf('writeDefinitionFiles')).toMatchObject([{ body: { ref, version: 2 } }]);
  await proposal.getByRole('button', { name: 'Read files', ...exact }).click();
  await expect(proposal).toContainText('fedcba987');
  await approve.click();
  await expect(proposal).toHaveCount(0);
  expect(site.server.callsOf('decideDefinition')[0]!.body).toMatchObject({ ref, version: 2, decision: DefinitionDecision.APPROVE });
});

test('A save in a repository waits for its commit and the approval, and another tab cannot replace it', async ({ page, site }, info) => {
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') }]);
  const at = `${site.origin}/#/workflows/agent/repo:${repository.id}/writer`;
  await page.goto(at);
  const other = await page.context().newPage();
  await other.goto(at);
  const purpose = (p: Page) => p.getByRole('textbox', { name: 'Purpose', ...exact });
  await purpose(other).fill('Writes in another tab');
  await purpose(page).fill('Writes two pages');
  await page.getByRole('button', { name: 'Save as version 2', ...exact }).click();
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal).toContainText('Version 2 waits for you');
  await expect(proposal).toContainText('Not in a commit');
  await expect(proposal).toContainText('Active: Version 1');
  // The save wrote the files, so the page offers neither to write them again nor to approve them.
  await expect(proposal.getByRole('button')).toHaveText(['Read files', 'Changes', 'Reject']);
  await expect(page.getByRole('row').filter({ hasText: 'Version 1' })).toContainText('Active');
  for (const button of await proposal.getByRole('button').all()) await expect(button).toBeInViewport({ ratio: 1 });
  await other.getByRole('button', { name: 'Save as version 2', ...exact }).click();
  await expect(other.getByRole('alert')).toContainText('The definition changed since you opened it.');
  await expect(purpose(other)).toHaveValue('Writes in another tab');
  await other.close();
  // The next save replaces the proposal, and version 1 stays active.
  await purpose(page).fill('Writes three pages');
  await page.getByRole('button', { name: 'Save as version 3', ...exact }).click();
  await expect(proposal).toContainText('Version 3 waits for you');
  await expect(proposal).toContainText('Active: Version 1');
  expect(site.server.callsOf('saveDefinition').map((c) => c.body.baseVersion)).toEqual([1, 1, 2]);
  await proposal.getByRole('button', { name: 'Read files', ...exact }).click();
  await expect(proposal).toContainText('fedcba987');
  await expect(proposal.getByRole('button')).toHaveText(['Changes', 'Reject', 'Approve version 3']);
  await proposal.getByRole('button', { name: 'Approve version 3', ...exact }).click();
  await expect(proposal).toHaveCount(0);
  await expect(page.getByRole('row').filter({ hasText: 'Version 3' })).toContainText('Active');
});

test('A workflow and its agent of one commit are approved together', async ({ page, site }, info) => {
  const flow = create(WorkflowSchema, { version: 1, id: 'pages', name: 'Pages', agents: [{ id: 'main', profile: 'writer' }], steps: [{ id: 'do', name: 'Do', agent: 'main', instructions: 'Write.' }] });
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.'), state: DefinitionState.PROPOSED, sourceCommit: commit }]);
  site.server.state.overrides.set(`2/${repository.id}/pages`, [{ version: 1, savedAt: Date.now(), workflow: flow, state: DefinitionState.PROPOSED, sourceCommit: commit, starts: [{ ref: { kind: DefinitionKind.WORKFLOW, scope: DefinitionScope.GLOBAL, repositoryId: '', id: 'check' }, version: 4 }] }]);
  await page.goto(`${site.origin}/#/workflows`);
  const waiting = page.getByRole('region', { name: 'Waiting for you', ...exact });
  await expect(waiting.getByRole('button', { name: 'Approve 2 versions', ...exact })).toHaveCount(2);
  for (const button of await waiting.getByRole('button').all()) await expect(button).toBeInViewport({ ratio: 1 });
  await waiting.getByRole('link', { name: 'Pages', ...exact }).click();
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal).toContainText('Can start check v4');
  await expect(proposal).toContainText('None active');
  await expect(proposal.getByRole('link', { name: 'writer v1' })).toHaveAttribute('href', `#/workflows/agent/repo:${repository.id}/writer?version=1`);
  for (const button of await proposal.getByRole('button').all()) await expect(button).toBeInViewport({ ratio: 1 });
  await proposal.getByRole('button', { name: 'Approve 2 versions', ...exact }).click();
  await expect(proposal).toHaveCount(0);
  expect(site.server.callsOf('decideDefinition')[0]!.body.replaces).toMatchObject([{ version: { ref: { id: 'pages' }, version: 1 } }, { version: { ref: { id: 'writer' }, version: 1 } }]);
  await page.goto(`${site.origin}/#/workflows`);
  await expect(page.getByRole('table', { name: 'Agents', ...exact })).toBeVisible();
  await expect(waiting).toHaveCount(0);
});

test('A first version of a repository is compared with the global one, and a change of that one asks for a new review', async ({ page, site }) => {
  const global = profile('Write one page.');
  const first = create(AgentProfileSchema, { ...global, permissions: [...global.permissions, 'repository.write'] });
  const kept = [{ version: 1, savedAt: Date.now(), profile: global }];
  site.server.state.overrides.set('1//writer', kept);
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: first, state: DefinitionState.PROPOSED, sourceCommit: commit }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal).toContainText('Active: Version 1 · Every project');
  await expect(proposal.locator('.af-line.add')).toContainText(['repository.write']);
  kept.push({ version: 2, savedAt: Date.now(), profile: create(AgentProfileSchema, { ...global, purpose: 'Reads one page', permissions: ['repository.read'] }) });
  await proposal.getByRole('button', { name: 'Approve version 1', ...exact }).click();
  await expect(proposal).toContainText('Active: Version 2 · Every project');
  await expect(proposal.locator('.af-line.del')).toContainText(['Reads one page']);
  await proposal.getByRole('button', { name: 'Approve version 1', ...exact }).click();
  await expect(proposal).toHaveCount(0);
});

test('An approval of a commit that the page did not show is refused, and the page shows the new commit', async ({ page, site }) => {
  const other = 'c'.repeat(40), kept = [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') },
    { version: 2, savedAt: Date.now(), profile: profile('Write ten pages.'), state: DefinitionState.PROPOSED, sourceCommit: commit, form: '' }];
  site.server.state.overrides.set(`1/${repository.id}/writer`, kept);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal.locator('code').first()).toHaveText(commit.slice(0, 9));
  // Another reading moves the same version to a commit with the same content and other bytes.
  kept[1]!.sourceCommit = other; kept[1]!.form = '# A comment';
  await proposal.getByRole('button', { name: 'Approve version 2', ...exact }).click();
  await expect(page.getByText('The definition changed since you opened it. Open it again.')).toBeVisible();
  await expect(proposal.locator('code').first()).toHaveText(other.slice(0, 9));
  expect(kept[1]!.state).toBe(DefinitionState.PROPOSED);
  kept[1]!.sourceCommit = commit;
  await proposal.getByRole('button', { name: 'Reject', ...exact }).click();
  await expect(proposal.locator('code').first()).toHaveText(commit.slice(0, 9));
  expect(kept[1]!.state).toBe(DefinitionState.PROPOSED);
  await proposal.getByRole('button', { name: 'Approve version 2', ...exact }).click();
  await expect(proposal).toHaveCount(0);
  expect(kept[1]!.state).toBe(DefinitionState.APPROVED);
});

test('A save names every file that it writes, and a checkout that changed since asks for another look', async ({ page, site }) => {
  const manifest = '.lgtm/agents/writer/agent.yaml', prompt = '.lgtm/agents/writer/prompt.md';
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  const editor = page.getByRole('textbox', { name: 'Contents of prompt.md', ...exact });
  await editor.fill('Write ten pages.');
  const writes = page.getByRole('region', { name: 'Files that change', ...exact });
  await expect(writes.locator('summary code')).toHaveText([prompt]);
  // Another program deletes the manifest, which the page showed as unchanged.
  site.server.state.checkout.set(`${repository.id}:${manifest}`, undefined);
  const save = page.getByRole('button', { name: 'Save as version 2', ...exact });
  await save.click();
  await expect(page.getByRole('alert')).toContainText('Studio wrote nothing.');
  expect(site.server.state.checkout.has(`${repository.id}:${prompt}`)).toBe(false);
  await expect(writes.locator('summary code')).toHaveText([manifest, prompt]);
  await expect(writes.locator('.af-line.add').first()).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  await expect(editor).toHaveText('Write ten pages.');
  await save.click();
  await expect(page.locator('.wfb-proposal')).toContainText('Version 2 waits for you');
  expect(site.server.state.checkout.get(`${repository.id}:${prompt}`)).toBe('Write ten pages.');
  await expect(writes).toHaveCount(0);
});

test('No decision discards unsaved text, neither above the comparison nor in the history', async ({ page, site }) => {
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') },
    { version: 2, savedAt: Date.now(), profile: profile('Write ten pages.'), state: DefinitionState.PROPOSED, sourceCommit: commit }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  const purpose = page.getByRole('textbox', { name: 'Purpose', ...exact }), before = await purpose.inputValue();
  const decisions = page.getByRole('button', { name: /^(Approve version|Reject|Retire|Revoke)/ });
  await expect(decisions).toHaveCount(6);
  for (const button of await decisions.all()) await expect(button).toBeEnabled();
  await purpose.fill('An unsaved sentence');
  for (const button of await decisions.all()) await expect(button).toBeDisabled();
  // Another version opens only after a question.
  await page.getByRole('row').filter({ hasText: 'Version 1' }).getByRole('button', { name: 'Open in editor', ...exact }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel', ...exact }).click();
  await expect(purpose).toHaveValue('An unsaved sentence');
  // Text that is typed while a decision is on its way stays.
  await purpose.fill(before);
  const held = Promise.withResolvers<void>();
  await page.route('**/DecideDefinition', async (route) => { await held.promise; await route.fallback(); });
  await page.getByRole('row').filter({ hasText: 'Version 2' }).getByRole('button', { name: 'Approve version 2', ...exact }).click();
  await purpose.fill('A later sentence');
  held.resolve();
  await expect(page.locator('.wfb-proposal')).toHaveCount(0);
  await expect(page.getByRole('row').filter({ hasText: 'Version 2' })).toContainText('Active');
  await expect(purpose).toHaveValue('A later sentence');
});

test('A workflow that is only half of its commit names the other half and cannot be approved', async ({ page, site }) => {
  const flow = create(WorkflowSchema, { version: 1, id: 'pages', name: 'Pages', agents: [{ id: 'main', profile: 'writer' }], steps: [{ id: 'do', name: 'Do', agent: 'main', instructions: 'Write.' }] });
  const writer = { kind: 1, scope: 3, repositoryId: repository.id, id: 'writer' };
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') }]);
  const one: Kept = { version: 1, savedAt: Date.now(), workflow: flow, state: DefinitionState.PROPOSED, sourceCommit: commit, blockers: [{ version: { ref: writer, version: 2 }, state: DefinitionState.REJECTED }] };
  site.server.state.overrides.set(`2/${repository.id}/pages`, [one]);
  await page.goto(`${site.origin}/#/workflows`);
  const waiting = page.getByRole('region', { name: 'Waiting for you', ...exact });
  await expect(waiting).toContainText('Blocked by writer v2 Rejected');
  await expect(waiting.getByRole('button', { name: 'Approve version 1', ...exact })).toBeDisabled();
  await waiting.getByRole('link', { name: 'Pages', ...exact }).click();
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal.getByRole('link', { name: 'writer v2' })).toHaveAttribute('href', `#/workflows/agent/repo:${repository.id}/writer?version=2`);
  await expect(proposal.getByRole('button', { name: 'Approve version 1', ...exact })).toBeDisabled();
  one.blockers = [{ version: { ref: writer, version: 0 }, problem: '.lgtm/agents/writer: The field "unknown" is not known.' }];
  await page.reload();
  await expect(proposal).toContainText('The field "unknown" is not known.');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  // The next commit has no file of the profile, so the workflow goes on with the active version.
  one.blockers = []; one.uses = [{ ref: writer, version: 1 }];
  await page.reload();
  await expect(proposal).toContainText('Goes on with writer v1');
  await proposal.getByRole('button', { name: 'Approve version 1', ...exact }).click();
  await expect(proposal).toHaveCount(0);
});

test('A rejected first version opens again and is saved as a new proposal', async ({ page, site }) => {
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.'), state: DefinitionState.PROPOSED, sourceCommit: commit }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  const proposal = page.locator('.wfb-proposal');
  await proposal.getByRole('button', { name: 'Reject', ...exact }).click();
  await expect(proposal).toHaveCount(0);
  await page.getByRole('textbox', { name: 'Purpose', ...exact }).fill('Writes better pages');
  await page.getByRole('button', { name: 'Save as version 2', ...exact }).click();
  await expect(proposal).toContainText('Version 2 waits for you');
});

test('A return to an earlier version shows its difference and is saved as a new version', async ({ page, site }) => {
  site.server.state.overrides.set('1//writer', [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') }, { version: 2, savedAt: Date.now(), profile: profile('Write ten pages.') }]);
  await page.goto(`${site.origin}/#/workflows/agent/global/writer`);
  await page.getByRole('row').filter({ hasText: 'Version 1' }).getByRole('button', { name: 'Open in editor', ...exact }).click();
  const changes = page.getByRole('region', { name: 'Changes', ...exact });
  await expect(changes).toContainText('Based on Every project · Version 2');
  await expect(changes.locator('.af-line.add')).toHaveText('+ Write one page.');
  await page.getByRole('button', { name: 'Save as version 3', ...exact }).click();
  await expect(page.locator('.wfb-state')).toHaveText('Saved as version 3');
  expect(site.server.callsOf('saveDefinition')[0]!.body).toMatchObject({ baseVersion: 2, cause: { case: 'revertsTo', value: 1 } });
  await expect(page.getByRole('row').filter({ hasText: 'Version 3' })).toContainText('Returns to version 1');
});

test('An edited return to a rejected version of a repository is only proposed', async ({ page, site }) => {
  site.server.state.overrides.set(`1/${repository.id}/writer`, [{ version: 1, savedAt: Date.now(), profile: profile('Write one page.') },
    { version: 2, savedAt: Date.now(), profile: profile('Write ten pages.'), state: DefinitionState.REJECTED, sourceCommit: commit }]);
  await page.goto(`${site.origin}/#/workflows/agent/repo:${repository.id}/writer`);
  await page.getByRole('row').filter({ hasText: 'Version 2' }).getByRole('button', { name: 'Open in editor', ...exact }).click();
  await expect(page.getByRole('region', { name: 'Changes', ...exact }).locator('.af-line.add')).toHaveText('+ Write ten pages.');
  await page.getByRole('textbox', { name: 'Purpose', ...exact }).fill('Writes one page.');
  await page.getByRole('button', { name: 'Save as version 3', ...exact }).click();
  const proposal = page.locator('.wfb-proposal');
  await expect(proposal).toContainText('Version 3 waits for you');
  await expect(proposal).toContainText('Active: Version 1');
  await expect(proposal.locator('.af-line.add')).toHaveText(['+ purpose: Writes one page.', '+ Write ten pages.']);
  await expect(proposal.getByRole('button', { name: /^Approve/ })).toHaveCount(0);
  expect(site.server.callsOf('saveDefinition')[0]!.body.cause).toBeUndefined();
});

test('A revocation says how many agents stop before the owner confirms it', async ({ page, site }) => {
  site.server.state.overrides.set('1//writer', [{ version: 1, savedAt: Date.now(), profile: profile('Write.') , runningAgents: 2 }]);
  await page.goto(`${site.origin}/#/workflows/agent/global/writer`);
  await page.getByRole('row').filter({ hasText: 'Version 1' }).getByRole('button', { name: 'Revoke', ...exact }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('2 agents work under this version and stop, at once or when their machines connect.');
  expect(site.server.callsOf('decideDefinition')).toHaveLength(0);
  await dialog.getByRole('button', { name: 'Revoke and stop 2 agents', ...exact }).click();
  await expect.poll(() => site.server.callsOf('decideDefinition').length).toBe(1);
  expect(site.server.callsOf('decideDefinition')[0]!.body).toMatchObject({ version: 1, decision: DefinitionDecision.REVOKE });
  expect(site.server.state.overrides.get('1//writer')![0]!.state).toBe(DefinitionState.REVOKED);
});

test('The agents and steps of a workflow are edited, and a step that its agent cannot do is named', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'A phone shows the text of a workflow only.');
  const sentence = 'The step "Review" needs run_tests, and the profile Reviewer does not have it. The owner can change the profile.';
  await page.goto(`${site.origin}/#/workflows/flow/shipped/build-loop/agents`);
  await expect(page.getByRole('region', { name: 'reviewer', ...exact })).toContainText('The lead\'s checkout, read-only');
  site.server.state.overrides.set('service', [{ version: 1, savedAt: Date.now(), workflow: create(WorkflowSchema, { version: 1, id: 'build-loop', name: 'Two steps', agents: [{ id: 'lead', profile: 'lead', folder: 1, work: 1, workArea: 3 }],
    steps: [{ id: 'write', name: 'Write', agent: 'lead', maxAttempts: 3 }] }) }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/build-loop`);
  await expect(page.getByRole('heading', { name: 'Steps', ...exact })).toBeVisible();
  await page.getByRole('button', { name: 'Agents', ...exact }).click();
  await page.getByRole('button', { name: 'Add an agent', ...exact }).click();
  const added = page.getByRole('region', { name: 'builder', ...exact });
  await added.getByRole('combobox', { name: 'Agent profile', ...exact }).selectOption('reviewer');
  await added.getByRole('textbox', { name: 'Identifier', ...exact }).fill('checker');
  await added.getByRole('textbox', { name: 'Identifier', ...exact }).press('Tab');
  await page.getByRole('region', { name: 'lead', ...exact }).getByRole('group', { name: 'Starts', ...exact }).getByRole('checkbox', { name: 'checker', ...exact }).check();
  site.server.state.diagnostics = [{ stepId: 'review', stepName: 'Review', sentence }];
  await page.getByRole('button', { name: 'Steps', ...exact }).click();
  await page.getByRole('button', { name: 'Add a step', ...exact }).click();
  const step = page.locator('.wfb-agent').nth(1);
  await step.getByRole('textbox', { name: 'Name of the step', ...exact }).fill('Review');
  await step.getByRole('combobox', { name: 'Done by', ...exact }).selectOption('checker');
  await step.getByRole('button', { name: 'Require an action', ...exact }).click();
  await step.getByRole('combobox', { name: 'Action', ...exact }).selectOption('run_tests');
  await page.getByRole('button', { name: '1 problem', ...exact }).click();
  await expect(page.getByRole('region', { name: 'Workflow problems', ...exact })).toContainText(sentence);
  // The missing action blocks its own step, and not the save.
  await page.getByRole('button', { name: 'Save as version 2', ...exact }).filter({ visible: true }).click();
  await expect.poll(() => site.server.callsOf('saveDefinition').length).toBe(1);
  const saved = site.server.callsOf('saveDefinition')[0]!.body.workflow as Workflow;
  expect(saved.agents).toMatchObject([{ id: 'lead', starts: ['checker'] }, { id: 'checker', profile: 'reviewer' }]);
  expect(saved.steps[1]).toMatchObject({ name: 'Review', agent: 'checker', after: ['write'], requires: [{ action: 'run_tests' }] });
});

test('The run of a project shows its steps and its queue, and takes the owner\'s decision', async ({ page, site }) => {
  site.server.state.run = { id: 'run-1', number: 1, workflowName: 'Write and check', workflow: { kind: DefinitionKind.WORKFLOW, scope: DefinitionScope.GLOBAL, repositoryId: '', id: 'check' }, workflowVersion: 3, state: WorkflowRunState.OPEN, agentLimit: 2, agentsNow: 2,
    agents: [{ id: 'writer', profile: { kind: DefinitionKind.AGENT, scope: DefinitionScope.GLOBAL, repositoryId: '', id: 'writer' }, profileVersion: 1, profileName: 'Writer', limit: 1, now: 1, revoked: false }],
    steps: [{ id: 'write', name: 'Write', state: WorkflowStepState.DONE, attempt: 1, agentId: '', result: 'The page is written.', ownerDecides: false }, { id: 'accept', name: 'Accept the page', state: WorkflowStepState.DECISION, attempt: 1, agentId: '', result: '', ownerDecides: true },
      { id: 'send', name: 'Send', state: WorkflowStepState.BLOCKED, attempt: 1, agentId: '', result: '', ownerDecides: false, canStartAgain: true },
      { id: 'file', name: 'File', state: WorkflowStepState.BLOCKED, attempt: 1, agentId: '', result: 'The owner revoked the profile.', ownerDecides: false }],
    diagnostics: [{ stepId: 'send', stepName: 'Send', agent: 'writer', profileId: 'writer', action: 'send_mail', target: '', resolver: '', sentence: 'The step "Send" needs send_mail.' }],
    queue: [{ id: 'queued-1', agent: 'writer', profileName: 'Writer', work: 'Send', reason: 'The run has 2 of its 2 agents.' }] } as never;
  await page.goto(`${site.origin}/#/p/wf-project/status`);
  const run = page.getByRole('region', { name: 'Workflow run', ...exact });
  await expect(run).toContainText('2 of 2 agents');
  await expect(run.getByRole('alert')).toContainText('The step "Send" needs send_mail.');
  await expect(run.getByRole('list', { name: 'Waiting starts', ...exact })).toContainText('The run has 2 of its 2 agents.');
  await run.getByRole('button', { name: 'Refuse', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'Refuse Accept the page', ...exact });
  await expect(dialog.getByRole('button', { name: 'Refuse', ...exact })).toBeDisabled();
  await dialog.getByRole('textbox', { name: 'Reason', ...exact }).fill('The title is wrong.');
  await dialog.getByRole('button', { name: 'Refuse', ...exact }).click();
  await expect.poll(() => site.server.callsOf('decideStep').length).toBe(1);
  expect(site.server.callsOf('decideStep')[0]!.body).toEqual({ runId: 'run-1', stepId: 'accept', attempt: 1, approved: false, reason: 'The title is wrong.' });
  // Only the step that the server lets begin again has the button, although two are blocked.
  await expect(run.getByRole('button', { name: 'Start again', ...exact })).toHaveCount(1);
  await run.getByRole('listitem').filter({ hasText: 'Send' }).getByRole('button', { name: 'Start again', ...exact }).click();
  await expect.poll(() => site.server.callsOf('retryStep').length).toBe(1);
  await run.getByRole('button', { name: 'Cancel start', ...exact }).click();
  await expect.poll(() => site.server.callsOf('cancelQueuedStart')[0]?.body).toEqual({ id: 'queued-1' });
  // The link of an agent opens the text that this run uses, which nobody edits.
  await run.getByRole('link', { name: 'Writer', ...exact }).click();
  await expect(page.locator('main')).toContainText('The text of run-1 for writer.');
  expect(site.server.callsOf('getRunProfile')[0]?.body).toEqual({ runId: 'run-1', agent: 'writer' });
  await expect(page.getByRole('button', { name: 'Save', ...exact })).toHaveCount(0);
});

test('A step starts another workflow, and the limits of a run are set', async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'A phone shows the text of a workflow only.');
  const flow = (id: string, name: string, more: object) => create(WorkflowSchema, { version: 1, id, name, agents: [{ id: 'main', profile: 'writer', folder: 1, work: 1, workArea: 3 }], ...more });
  const { overrides } = site.server.state;
  overrides.set('2//release', [{ version: 1, savedAt: Date.now(), workflow: flow('release', 'Release', { steps: [{ id: 'write', name: 'Write', agent: 'main', maxAttempts: 3 }, { id: 'check', name: 'Check', agent: 'main', maxAttempts: 3, after: ['write'], requires: [{ action: 'run_tests' }] }] }) }]);
  overrides.set('2//check', [{ version: 1, savedAt: Date.now(), workflow: flow('check', 'Check the page', { steps: [{ id: 'read', name: 'Read', agent: 'main', maxAttempts: 3 }] }) }]);
  overrides.set('2//phased', [{ version: 1, savedAt: Date.now(), workflow: flow('phased', 'With phases', { phases: [{ id: 'one', name: 'One' }] }) }]);
  await page.goto(`${site.origin}/#/workflows/flow/global/release/steps`);
  const step = page.getByRole('region', { name: 'Check', ...exact }), by = step.getByRole('combobox', { name: 'Done by', ...exact });
  // Neither the workflow itself nor one with phases can be started by a step.
  await expect(by.locator('optgroup option')).toHaveText(['Check the page']);
  await by.selectOption({ label: 'Check the page' });
  await expect(step.getByRole('button', { name: 'Require an action', ...exact })).toHaveCount(0);
  await expect(step.getByRole('switch', { name: 'Needs a decision', ...exact })).toHaveCount(0);
  await page.getByRole('button', { name: 'Agents', ...exact }).click();
  await page.getByRole('spinbutton', { name: 'Test runs at one time', ...exact }).fill('2');
  await page.getByRole('spinbutton', { name: 'Agents and jobs on other machines at one time', ...exact }).fill('1');
  for (const width of [1000, 1440]) {
    await page.setViewportSize({ width, height: 900 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  }
  await page.getByRole('button', { name: 'Save as version 2', ...exact }).filter({ visible: true }).click();
  await expect.poll(() => site.server.callsOf('saveDefinition').length).toBe(1);
  const saved = site.server.callsOf('saveDefinition')[0]!.body.workflow as Workflow;
  expect(saved.steps[1]).toMatchObject({ id: 'check', agent: '', workflow: 'check', after: ['write'], requires: [] });
  expect(saved).toMatchObject({ testLimit: 2, actionLimit: 0, runnerRequestLimit: 1 });
});

test('The run of a project shows the workflows that its steps started, and what each step waits for', async ({ page, site }) => {
  const workflow = (id: string) => ({ kind: DefinitionKind.WORKFLOW, scope: DefinitionScope.GLOBAL, repositoryId: '', id });
  const agent = (id: string, now: number) => ({ id, profile: { kind: DefinitionKind.AGENT, scope: DefinitionScope.GLOBAL, repositoryId: '', id }, profileVersion: 1, profileName: id, limit: 1, now, revoked: false });
  site.server.state.run = { id: 'run-1', number: 1, workflowName: 'Release', workflow: workflow('release'), workflowVersion: 3, state: WorkflowRunState.OPEN, agentLimit: 2, agentsNow: 1, agents: [agent('writer', 0)],
    limits: [{ kind: WorkflowLimitKind.TEST, limit: 2, now: 1 }, { kind: WorkflowLimitKind.RUNNER_REQUEST, limit: 1, now: 0 }],
    steps: [{ id: 'check', name: 'Check', state: WorkflowStepState.WORKING, attempt: 1, workflowName: 'Check the page', waitsFor: 'The step Accept of the workflow Check the page. The owner\'s decision.', resolver: 'the owner',
      run: { id: 'run-2', workflowName: 'Check the page', workflow: workflow('check'), workflowVersion: 7, state: WorkflowRunState.OPEN, agentLimit: 1, agentsNow: 1, agents: [agent('reader', 1)],
        steps: [{ id: 'accept', name: 'Accept', state: WorkflowStepState.DECISION, attempt: 2, ownerDecides: true, waitsFor: 'The owner\'s decision.', resolver: 'the owner' }] } },
      { id: 'send', name: 'Send', state: WorkflowStepState.WAITING, workflowName: 'Send the page', waitsFor: 'The step Check.' }] } as never;
  await page.goto(`${site.origin}/#/p/wf-project/status`);
  const run = page.getByRole('region', { name: 'Workflow run', ...exact }), below = run.getByRole('region', { name: 'Check the page', ...exact });
  await expect(run.locator('header').first()).toContainText('1 of 2 agents · 1 of 2 test runs · 0 of 1 agents and jobs on other machines');
  await expect(run).toContainText('Waits for: The step Accept of the workflow Check the page. The owner\'s decision.Needs the owner');
  await expect(run.getByRole('listitem', { name: 'Send', ...exact })).toContainText('Send the page');
  await expect(run.getByRole('listitem', { name: 'Send', ...exact })).toContainText('Waits for: The step Check.');
  await expect(below.locator('header')).toContainText('v7');
  await expect(below.locator('header')).toContainText('1 of 1 agents');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  expect(await run.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  // The decision goes to the run that asks for it.
  await below.getByRole('button', { name: 'Accept', ...exact }).click();
  await expect.poll(() => site.server.callsOf('decideStep')[0]?.body).toEqual({ runId: 'run-2', stepId: 'accept', attempt: 2, approved: true, reason: '' });
});

for (const [name, run, stage, status] of [
  ['a finished run', { state: WorkflowRunState.FINISHED }, 'Finished', 'Finished'],
  ['a step whose agent ended', { state: WorkflowRunState.OPEN, stepName: 'Write the page', stepState: WorkflowStepState.BLOCKED }, 'Write the page', 'Blocked'],
] as const) test(`The list of projects shows ${name} of a workflow without phases`, async ({ page, site }, info) => {
  test.skip(info.project.name === 'phone', 'This check reads the columns of the desktop table.');
  site.server.state.projectRun = run;
  await page.goto(`${site.origin}/#/projects`);
  const row = page.getByRole('row').filter({ hasText: 'Workflow project' });
  await expect(row.getByRole('cell').nth(2)).toHaveText(stage);
  await expect(row.getByRole('cell').nth(3)).toHaveText(status);
});
