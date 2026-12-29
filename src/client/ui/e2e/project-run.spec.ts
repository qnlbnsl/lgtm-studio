// The run of a project: stalled work, the pause, the progress of an import, the approvals, the reviewers and the
// failures that a task kept. LGTM_PICTURES names a folder for pictures; without it only the assertions run.
import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind } from '@lgtm/api/agents';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ImportStatus, ProjectService, StalledWorkAction as Action, StalledWorkCause as Cause, StalledWorkKind as Kind, type StalledWorkSchema } from '@lgtm/api/projects';
import { ActionService } from '@lgtm/api/actions';
import { RequestService } from '@lgtm/api/requests';
import { TestRunState, TestScope, TestService } from '@lgtm/api/tests';
import { ImportProgressPart_TestingStage as TestingStage, ImportProgressPartSchema, SprintLane, TaskKind, TaskOutcome, TaskEventKind, TaskState, WorkService,
  type GetImportProgressResponseSchema } from '@lgtm/api/work';
import { expect, type Locator, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';
import { workspace } from './support/studio/workspace';

const folder = process.env.LGTM_PICTURES;
// A call without an answer is not registered at all, so the calls of the notices start with an empty one.
const test = studioTest(() => importWorkspace().answer(ProjectService.method.actOnStalledWork, () => ({}))
  .answer(ProjectService.method.pauseProject, () => ({})).answer(ProjectService.method.resumeProject, () => ({})));
test.use({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 }, timezoneId: 'UTC' });
test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The layouts are drawn for the desktop.'); });

const minute = 60_000, now = Date.now(), at = (n: number) => timestampFromMs(now - n * minute);
const CONSOLE = 'console', IMPORT = 'importlgtm';
const exact = { exact: true };

const expand = (page: Page, ...keys: string[]) => page.evaluate((keys) => { for (const key of keys) window.lgtm.act.toggleExpanded(key, true); }, ['repo:lgtm', ...keys]);
/** Pictures in both themes. Every picture also checks that no text of the drawn parts leaves its box. */
async function shoot(page: Page, name: string) {
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  expect(await page.locator('.ic-body, .mc-doc-body, .view-body, .pn').evaluateAll((all) => all.filter((el) => el.scrollWidth - el.clientWidth > 1).map((el) => el.className))).toEqual([]);
  if (!folder) return;
  await page.mouse.move(700, 899);
  for (const theme of ['dark', 'light'] as const) {
    await page.evaluate((theme) => { window.lgtm.act.setPref('theme', theme); }, theme);
    await page.evaluate(() => document.fonts.ready);
    // The sample server closes its streams now and then, so a picture counts only between two live moments.
    const live = () => expect(page.getByText('Reconnecting', exact)).toHaveCount(0);
    await expect(async () => {
      await live(); await page.waitForTimeout(250);
      await page.screenshot({ path: `${folder}/${name}-${theme}.png`, animations: 'disabled' });
      await live();
    }).toPass();
  }
}
const say = (studio: StudioSite, ...lines: [string, string][]) => studio.server.set(AgentService.method.watchThread, lines.map(([who, text], i) => ({
  number: BigInt(i + 1), turn: 1n, threadRevision: 1n, kind: who === 'owner' ? ThreadItemKind.USER : ThreadItemKind.AGENT, beganAt: at(60 - i * 5), content: { case: 'text', value: text } })));
const agent = (studio: StudioSite, id: string, projectId: string, role: AgentRole, name: string, state: AgentState, fields: object = {}) => studio.server.save(AgentService.method.watchAgents, {
  id, projectId, role, name, runnerId: 'studio', harness: 'claude', modelId: 'opus', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state,
  threadRevision: 1n, startedAt: at(180), startedByAgentId: projectId + '-lead', ...fields } as { id: string });
const change = (studio: StudioSite, project: string, fields: object) => studio.server.change(ProjectService.method.watchProjects, project, fields);
const tree = (page: Page, text: string | RegExp) => page.locator('.tree-row').filter({ hasText: text });

// ---- the ordinary project ------------------------------------------------------------------------
function consoleTeams(studio: StudioSite, paused = false) {
  const run = (state: AgentState) => paused ? { state: AgentState.STOPPED, paused: true } : { state };
  say(studio, ['owner', 'Keep the thread view small. The Git views can follow.'],
    ['agent', 'The thread view is split into five tasks. Two builders work on it, and the Git views start when the phone layout is merged.']);
  agent(studio, 'git-lead', CONSOLE, AgentRole.TEAM_LEAD, 'Build lead', AgentState.IDLE, { teamId: 'console-git', ...run(AgentState.IDLE) });
  agent(studio, 'nav-lead', CONSOLE, AgentRole.TEAM_LEAD, 'Build lead', AgentState.STOPPED, { teamId: 'console-nav', finished: true });
  agent(studio, 'threads-b2', CONSOLE, AgentRole.BUILDER, 'Builder 2', AgentState.STOPPED, { teamId: 'console-threads', startedByAgentId: 'threads-lead' });
  for (const id of ['threads-lead', 'threads-b1', 'threads-tw']) studio.server.change(AgentService.method.watchAgents, id, run(AgentState.WORKING));
  studio.server.change(AgentService.method.watchAgents, 'console-lead', run(AgentState.IDLE));
  const team = (id: string, name: string, leadAgentId: string, sprintIds: string[], fields = {}) => studio.server.save(WorkService.method.watchTeams,
    { id, projectId: CONSOLE, name, leadAgentId, branch: 'feature/' + id, sprintIds, createdAt: at(900), ...fields });
  team('console-nav', 'Navigation', 'nav-lead', ['sp1'], { finished: true });
  team('console-git', 'Git views', 'git-lead', ['sp7']);
  studio.server.change(WorkService.method.watchTasks, 't22', { state: TaskState.CLAIMED, holderAgentId: 'threads-b2' });
  change(studio, CONSOLE, { waits: [{ sprintId: 'sp7', forSprintId: 'sp2', reason: 'Both change the layout of the pane.', byAgentId: 'git-lead', since: at(95) }],
    ...(paused && { pause: { pausedAt: at(12), agents: 5, stopped: 5 } }) });
}
const stalled = (id: string, title: string, cause: Cause, action: Action, since: number, fields: Partial<MessageInitShape<typeof StalledWorkSchema>> = {}) =>
  ({ id, kind: Kind.TASK, title, cause, action, since: at(since), text: `${title} makes no progress. Studio told the lead twice.`, ...fields });
const five = [
  stalled('w1', 'Group tool calls under one disclosure', Cause.NO_REVIEWER, Action.START_REVIEWER, 74, { taskId: 't21', sprintId: 'sp2' }),
  stalled('w2', 'Large items load on request', Cause.AGENT_STOPPED, Action.START_AGENT, 61, { taskId: 't22', sprintId: 'sp2', agentId: 'threads-b2' }),
  stalled('w3', 'Phone layout pass', Cause.LEAD_IDLE, Action.WAKE_LEAD, 52, { kind: Kind.SPRINT, sprintId: 'sp7', agentId: 'git-lead', actionAgentId: 'git-lead' }),
  stalled('w4', 'Thread opens at the latest message', Cause.AGENT_HOLDS_FOLDER, Action.NONE, 47, { taskId: 't18', sprintId: 'sp2', agentId: 'threads-b1' }),
  stalled('w5', 'Laptop', Cause.MACHINE_OFFLINE, Action.OPEN_MACHINES, 38, { kind: Kind.MACHINE, runnerId: 'laptop' }),
];
const stall = (work: object[], id = 's1') => ({ stall: { id, announcedAt: at(30), work } });
async function openConsole(page: Page, studio: StudioSite, path: string) {
  await openStudio(page, studio);
  await goTo(page, `/p/${CONSOLE}${path}`);
  await expand(page, 'project:' + CONSOLE);
}

test('A stalled work is one notice with one action for each piece', async ({ page, studio }) => {
  consoleTeams(studio);
  change(studio, CONSOLE, stall([five[1]!]));
  await openConsole(page, studio, '/board');
  await expect(page.locator('.pn.one')).toContainText('Builder 2 stopped without a result');
  await shoot(page, 'A1-one-stall');
  change(studio, CONSOLE, stall(five));
  const rows = page.locator('.pn-list li');
  await expect(rows).toHaveCount(5);
  // One notice for the project. It takes no answer, and nothing in it puts the work off.
  await expect(page.locator('.pn')).toHaveCount(1);
  await expect(page.locator('.pn :is(input, textarea)')).toHaveCount(0);
  await expect(page.locator('.pn').getByRole('button')).toHaveText(['', 'Start reviewer', 'Start new agent', 'Wake Build lead']);
  await expect(page.getByText(/wait$/)).toHaveCount(0);
  await expect(rows.nth(3)).toContainText('Builder 1 errored and holds its folder');
  await expect(rows.nth(4).getByRole('link')).toHaveText(['Laptop is offline', 'Open Machines']);
  // The questions of the project keep a count of their own beside the sign of the stall.
  const mark = tree(page, 'Agent console').locator('.tree-stall');
  await expect(mark.getByRole('img', { name: 'Stalled' })).toBeVisible();
  await expect(mark.getByTitle('2 open requests')).toHaveText('2');
  await shoot(page, 'A2-five-stalls');
  await page.getByRole('button', { name: 'Hide the stalled work' }).click();
  await expect(rows).toHaveCount(0);
  await expect(page.locator('.pn-head')).toHaveText(/^5 stalled since \d\d:\d\d$/);
  await page.getByRole('button', { name: 'Show the stalled work' }).click();
  const long = 'Keep the scroll position of every thread when the conversation is resized, reloaded or opened from a link in a message';
  change(studio, CONSOLE, stall(Array.from({ length: 9 }, (_, i) => ({ ...five[i % 5]!, id: 'long' + i, ...(i % 5 !== 4 && { title: long }) }))));
  await expect(rows).toHaveCount(9);
  await shoot(page, 'A3-nine-stalls-long-names');
  // The bell names the project once.
  await page.locator('.bell').click();
  await expect(page.getByRole('menuitem', { name: 'Agent console · 9 stalled' })).toHaveCount(1);
});

test('A an action is in flight, is refused and succeeds', async ({ page, studio }) => {
  consoleTeams(studio);
  change(studio, CONSOLE, stall(five));
  const answers: ((x: object | Error) => void)[] = [];
  studio.server.answer(ProjectService.method.actOnStalledWork, () => new Promise((resolve, reject) => { answers.push((x) => x instanceof Error ? reject(x) : resolve(x)); }));
  await openConsole(page, studio, '/board');
  const button = page.getByRole('button', { name: 'Start new agent' });
  await button.click();
  await expect(button).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Start reviewer' })).toBeEnabled();
  await expect.poll(() => answers.length).toBe(1);
  answers[0]!(new ConnectError('Builder 3 already works on this task.', Code.FailedPrecondition));
  await expect(page.getByText('Builder 3 already works on this task.')).toBeVisible();
  await expect(button).toBeEnabled();
  await button.click();
  await expect.poll(() => answers.length).toBe(2);
  answers[1]!({ waitsBecause: 'All 16 places of Workstation are in use.' });
  await expect(page.getByText('All 16 places of Workstation are in use.')).toBeVisible();
  const calls = studio.server.callsOf(ProjectService.method.actOnStalledWork);
  expect(calls[1]!.request).toMatchObject({ projectId: CONSOLE, stallId: 's1', workId: 'w2', action: Action.START_AGENT });
  // The refused call is settled, so the second press is a call of its own.
  expect(new Set(calls.map((call) => call.key)).size).toBe(2);
  change(studio, CONSOLE, { stall: undefined });
  await expect(page.locator('.pn')).toHaveCount(0);
});

/** The middle of a control, for a press that the test begins and ends itself. */
async function middle(button: Locator) {
  const box = (await button.boundingBox())!;
  return [box.x + box.width / 2, box.y + box.height / 2] as const;
}

test('A a double click acts on one piece of stalled work', async ({ page, studio }) => {
  consoleTeams(studio);
  change(studio, CONSOLE, stall([five[0]!, five[1]!, five[2]!]));
  await openConsole(page, studio, '/board');
  const [x, y] = await middle(page.getByRole('button', { name: 'Start reviewer' }));
  await page.mouse.click(x, y);
  // The first work is gone before the second click of the pair, and the next work stands in its place.
  change(studio, CONSOLE, stall([five[1]!, five[2]!]));
  await expect(page.locator('.pn-list li')).toHaveCount(2);
  expect((await middle(page.getByRole('button', { name: 'Start new agent' })))[1]).toBeCloseTo(y, 0);
  await page.mouse.down({ clickCount: 2 });
  await page.mouse.up({ clickCount: 2 });
  // A later single click acts again.
  await page.getByRole('button', { name: 'Wake Build lead' }).click();
  await expect.poll(() => studio.server.callsOf(ProjectService.method.actOnStalledWork).map((call) => (call.request as { workId: string }).workId)).toEqual(['w1', 'w3']);
});

test('A a press does nothing to the work that replaced its own', async ({ page, studio }) => {
  consoleTeams(studio);
  await openConsole(page, studio, '/board');
  const first = page.getByRole('button', { name: 'Start reviewer' }), second = page.getByRole('button', { name: 'Start new agent' });
  for (const by of ['mouse', 'space']) {
    change(studio, CONSOLE, stall([five[0]!]));
    await expect(first).toBeVisible();
    if (by === 'mouse') { await page.mouse.move(...await middle(first)); await page.mouse.down(); }
    else { await first.focus(); await page.keyboard.down(' '); }
    change(studio, CONSOLE, stall([five[1]!]));
    await expect(second).toBeVisible();
    if (by === 'mouse') await page.mouse.up(); else await page.keyboard.up(' ');
  }
  await second.click();
  await expect.poll(() => studio.server.callsOf(ProjectService.method.actOnStalledWork).map((call) => (call.request as { workId: string }).workId)).toEqual(['w2']);
});

test('A the same work in a later notice has a button of its own', async ({ page, studio }) => {
  consoleTeams(studio);
  change(studio, CONSOLE, stall([five[0]!]));
  studio.server.answer(ProjectService.method.actOnStalledWork, () => new Promise(() => {}));
  await openConsole(page, studio, '/board');
  const button = page.getByRole('button', { name: 'Start reviewer' });
  await button.click();
  await expect(button).toBeDisabled();
  change(studio, CONSOLE, stall([five[0]!], 's2'));
  await expect(button).toBeEnabled();
});

test('B a press on Resume or Pause stays with its project', async ({ page, studio }) => {
  const paused = (on: boolean) => { for (const id of [CONSOLE, 'rules']) change(studio, id, { pause: on ? { pausedAt: at(3), agents: 5, stopped: 5 } : undefined }); };
  await openStudio(page, studio);
  for (const [on, name, method] of [[true, 'Resume 5 agents', 'resumeProject'], [false, 'Pause project', 'pauseProject']] as const) {
    paused(on);
    await goTo(page, '/p/rules/board');
    await expect(page.locator('.topbar')).toContainText('Standing permission rules');
    await goTo(page, `/p/${CONSOLE}/board`);
    await expect(page.locator('.topbar')).toContainText('Agent console');
    const button = page.getByRole('button', { name });
    await button.focus();
    await page.keyboard.down(' ');
    await page.goBack();
    await expect(page.locator('.topbar')).toContainText('Standing permission rules');
    await expect(button).toBeVisible();
    await page.keyboard.up(' ');
    await button.click();
    await expect.poll(() => studio.server.callsOf(ProjectService.method[method]).map((call) => (call.request as { projectId: string }).projectId)).toEqual(['rules']);
  }
});

test('B a project whose only working agent is its chat keeps Pause', async ({ page, studio }) => {
  for (const { id, projectId } of studio.server.list<{ id: string; projectId: string }>(AgentService.method.watchAgents)) if (projectId === CONSOLE) studio.server.change(AgentService.method.watchAgents, id, { state: AgentState.STOPPED });
  await openConsole(page, studio, '/board');
  await expect(tree(page, 'Agent console')).toBeVisible();
  const pause = page.getByRole('button', { name: 'Pause project' });
  await expect(pause).toHaveCount(0);
  agent(studio, 'chat-agent', 'rules', AgentRole.PROJECT_LEAD, 'Chat', AgentState.WORKING, { chatId: 'chat-1' });
  agent(studio, 'chat-agent-2', CONSOLE, AgentRole.PROJECT_LEAD, 'Chat', AgentState.STOPPED, { chatId: 'chat-2' });
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.chatAgents?.size)).toBe(2);
  await expect(pause).toHaveCount(0);
  studio.server.change(AgentService.method.watchAgents, 'chat-agent-2', { state: AgentState.WORKING });
  await expect(pause).toBeVisible();
});

test('B the pause of a project and its end', async ({ page, studio }) => {
  consoleTeams(studio);
  studio.server.answer(ProjectService.method.pauseProject, () => { consoleTeams(studio, true); return { pause: { pausedAt: at(0), agents: 5, stopped: 0 } }; });
  studio.server.answer(ProjectService.method.resumeProject, () => { throw new ConnectError('Workstation has no free place.', Code.FailedPrecondition); });
  await openConsole(page, studio, '/board');
  await expand(page, 'team:console-threads');
  await expect(tree(page, 'Navigation').locator('.state')).toHaveText('Finished');
  await expect(tree(page, 'Git views').locator('.state')).toHaveText('On hold');
  await expect(page.getByTitle('Git views · On hold until LS-A01-2 Thread view is done')).toBeVisible();
  await shoot(page, 'B1-running-with-pause-button');
  await page.getByRole('button', { name: 'Pause project' }).click();
  await expect(page.getByRole('button', { name: 'Resume 5 agents' })).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Pause project' })).toHaveCount(0);
  await expect(page.locator('.composer-state')).toHaveText('Project lead is paused');
  // Builder 2 stopped before the pause, so its row keeps the word.
  await expect(tree(page, 'Builder 1')).toContainText('Paused');
  await expect(tree(page, 'Builder 2')).toContainText('Stopped');
  await expect(tree(page, 'Agent console').locator('.state')).toHaveText('Paused');
  await shoot(page, 'B3-paused');
  expect(studio.server.callsOf(ProjectService.method.pauseProject).map((call) => call.request)).toMatchObject([{ projectId: CONSOLE }]);
  studio.server.change(AgentService.method.watchAgents, 'threads-b1', { state: AgentState.WORKING, paused: false, stopping: true });
  change(studio, CONSOLE, { pause: { pausedAt: at(0), agents: 5, stopped: 3, runnerIds: ['studio', 'laptop'] } });
  await expect(page.locator('.pn.pause')).toContainText('Pausing3 of 5 agents stoppedLaptop is offline');
  await expect(tree(page, 'Builder 1')).toContainText('Stopping');
  await shoot(page, 'B2-pausing-machine-offline');
  await page.getByRole('button', { name: 'Resume 5 agents' }).click();
  await expect(page.getByText('Workstation has no free place.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Resume 5 agents' })).toBeEnabled();
});

test('B a team on hold and a finished team say so', async ({ page, studio }) => {
  consoleTeams(studio);
  await openConsole(page, studio, '/team/console-git');
  await expect(page.locator('.pn-team')).toHaveText(/^On holduntil LS-A01-2 Thread view is donesince .*Both change the layout of the pane\.$/);
  await shoot(page, 'B4-team-on-hold');
  await goTo(page, `/p/${CONSOLE}/team/console-nav`);
  await expect(page.locator('.pn-team')).toHaveText('Finished');
  await expand(page, 'team:console-nav');
  await expect(tree(page, 'Build lead').locator('.state')).toHaveText('Finished');
  await goTo(page, `/p/${CONSOLE}/team`);
  await expect(page.getByRole('table', { name: 'Teams' }).locator('tbody tr td:nth-child(2)')).toHaveText(['Working', 'Finished', 'On hold']);
  await shoot(page, 'B5-teams');
});

test('F the failures that a task was allowed to keep', async ({ page, studio }) => {
  consoleTeams(studio);
  const kept = (tests: string[], fields = {}) => ({ suiteKey: 'web', os: 'linux', baseCommit: '5e2d90b1c4a7f3aa', baseRunId: 'run-base', runId: 'run-task', tests, ...fields });
  studio.server.change(WorkService.method.watchTasks, 't21', { state: TaskState.DONE, outcome: TaskOutcome.COMPLETE, commit: 'a91c3f0de77b4c1a', files: ['src/thread/ToolCalls.tsx'],
    filesChanged: ['src/thread/ToolCalls.tsx', 'src/thread/tool-calls.css'], summary: 'Consecutive tool calls fold into one row that opens on a click.',
    history: [{ kind: TaskEventKind.CLAIMED, agentId: 'threads-b1', at: at(130), note: '' }, { kind: TaskEventKind.FINISHED, agentId: 'threads-b1', at: at(20), outcome: TaskOutcome.COMPLETE, commit: 'a91c3f0de77b4c1a', note: '' }],
    acceptedTestFailures: [kept(['clock.test.ts > shows the week number at the turn of the year', 'upload.test.ts > keeps the order of two large files'])] });
  await openConsole(page, studio, '/sprint/sp2/tasks/t21');
  await expect(page.locator('.tk-kept')).toBeVisible();
  await expect(page.getByRole('link', { name: '2 tests failed before this change' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Run on the base commit' })).toHaveAttribute('href', /\/r\/lgtm\/tests\?run=run-base$/);
  await shoot(page, 'F1-task-with-earlier-failures');
  studio.server.change(WorkService.method.watchTasks, 't21', { acceptedTestFailures: [
    kept(Array.from({ length: 12 }, (_, i) => `integration/conversation/scroll-position.test.ts > a long conversation with attachments > keeps the position after the window was resized ${i + 1} times`)),
    kept(['TestCheckoutKeepsUnsavedWork'], { suiteKey: 'server', os: 'macos' })] });
  await expect(page.locator('.tk-kept-suite')).toHaveCount(2);
  await page.locator('.tk-kept').scrollIntoViewIfNeeded();
  await shoot(page, 'F2-task-with-long-names');
  studio.server.change(WorkService.method.watchTasks, 't21', { acceptedTestFailures: [] });
  await expect(page.locator('.tk-kept')).toHaveCount(0);
});

const run = (id: string, commit: string, minutes: number, projectId?: string) => ({ id, repositoryId: 'lgtm', projectId, scope: TestScope.ALL, commit, treeId: 'f'.repeat(40),
  state: TestRunState.FAILED, createdAt: at(minutes), finishedAt: at(minutes - 1), items: 4, itemsDone: 4, itemsFailed: 1, legs: [] });
const linkTest = studioTest(() => workspace({ services: [TestService, ActionService] })
  .answer(TestService.method.getTestRun, ({ runId }) => ({ run: run(runId, runId === 'run-task' ? 'a91c3f0de77b' : '5e2d90b1c4a7', 90, runId === 'run-task' ? CONSOLE : undefined) }))
  .answer(ActionService.method.listActions, () => ({})).answer(TestService.method.getTestSettings, () => ({})));
linkTest('F the links of an earlier failure open its two test runs', async ({ page, studio }) => {
  // The run of the task is older than the listed ones, and the base run belongs to no project.
  studio.server.set(TestService.method.watchTestRuns, [run('run-new', '111111111111', 2, CONSOLE), run('run-full', '222222222222', 5), run('run-base', '5e2d90b1c4a7', 90)]);
  studio.server.change(WorkService.method.watchTasks, 't21', { state: TaskState.DONE, outcome: TaskOutcome.COMPLETE,
    acceptedTestFailures: [{ suiteKey: 'web', os: 'linux', baseCommit: '5e2d90b1c4a7f3aa', baseRunId: 'run-base', runId: 'run-task', tests: ['clock.test.ts > shows the week number'] }] });
  await openConsole(page, studio, '/sprint/sp2/tasks/t21');
  const commit = page.locator('.wf-rundetail .commit');
  await page.getByRole('link', { name: 'Run of this task' }).click();
  await expect(page).toHaveURL(new RegExp(`/p/${CONSOLE}/actions`));
  await expect(commit).toHaveText('a91c3f0de77b'.slice(0, 7), { useInnerText: true });
  await page.goBack();
  await page.getByRole('link', { name: 'Run on the base commit' }).click();
  await expect(page).toHaveURL(/\/r\/lgtm\/tests\?run=run-base/);
  await expect(commit).toHaveText('5e2d90b1c4a7'.slice(0, 7), { useInnerText: true });
});
linkTest('F an older run that does not load shows its error and loads again', async ({ page, studio }) => {
  let refused = true;
  studio.server.answer(TestService.method.getTestRun, ({ runId }) => {
    if (refused) throw new ConnectError('The run could not be read.', Code.Unavailable);
    return { run: run(runId, 'a91c3f0de77b', 90, CONSOLE) };
  });
  await openStudio(page, studio);
  await goTo(page, `/p/${CONSOLE}/actions?view=tests&run=run-task`);
  const detail = page.locator('.wf-rundetail');
  await expect(detail.getByRole('alert')).toContainText('The run could not be read.');
  await expect(page.getByText('No run selected.')).toHaveCount(0);
  refused = false;
  await detail.getByRole('button', { name: 'Retry' }).click();
  await expect(detail.locator('.commit')).toHaveText('a91c3f0');
});

// ---- the import ----------------------------------------------------------------------------------
type Progress = MessageInitShape<typeof GetImportProgressResponseSchema>;
const titles = ['Repository guide', 'Website screens', 'Component library', 'Test suites', 'Architecture map'];
const longTitle = 'Screens of the administration console with every state of its permission dialogs';
const known = (count: number, total: number) => ({ count, total, totalKnown: true });
const measured = (capability: ImportPart, component: string, fields: object) => create(ImportProgressPartSchema, { capability, component, directory: component, ...fields });
const cell = (component: string, part: ImportPart) => ({ component, part, timing: Timing.NOW });
const extras = { suites: ['web'], cells: [cell('apps/web', ImportPart.INTERFACE), cell('packages/ui', ImportPart.INTERFACE), cell('apps/web', ImportPart.TESTS)] };

/** The board of an import: a sprint for each deliverable, in the phases that the test names. */
function sprints(studio: StudioSite, phases: string[], names = titles, counts: object[] = []) {
  phases.forEach((phaseId, i) => studio.server.save(WorkService.method.watchSprints, { id: 'd' + (i + 1), projectId: IMPORT, number: i + 1, name: names[i]!, goal: names[i]!, phaseId,
    lane: phaseId === 'done' ? SprintLane.DONE : SprintLane.IN_PROGRESS, label: 'LS-A04-' + (i + 1), projectCode: 'A04', repositoryLetters: 'LS', rank: BigInt(i + 1), createdAt: at(300), phaseEnteredAt: at(60),
    statements: [i + 1], teamId: ['guide', 'website', 'library', 'tests', 'guide'][i % 5]!, taskCounts: counts[i] ?? { done: 3 } }));
}
let taskNumber = 0;
const task = (studio: StudioSite, sprint: number, title: string, state: TaskState, minutes?: number) => { const number = ++taskNumber; studio.server.save(WorkService.method.watchTasks, {
  id: 'it' + number, projectId: IMPORT, sprintId: 'd' + sprint, number, title, state, label: 'LS-A04-' + number, projectCode: 'A04', repositoryLetters: 'LS', kind: TaskKind.BUILD, brief: title, doneWhen: title,
  ...(minutes !== undefined && { history: [{ kind: state === TaskState.DONE ? TaskEventKind.FINISHED : TaskEventKind.CLAIMED, agentId: 'website-lead', at: at(minutes), note: '' }] }) }); };
const review = (sprint: number, state: string, names = titles) => ({ sprintId: 'd' + sprint, number: sprint, title: names[sprint - 1]!, teamId: 'website', reviewerId: state === 'queued' ? '' : 'rev-' + sprint, state });
const drawing = (tool: string, state: string, done: number, total: number, teamId = 'website', key = 'settings/default') => ({ teamId, agentId: teamId + '-lead', tool, state, done, total, key });
const pages = (built: number, checked: number) => [
  measured(ImportPart.INTERFACE, 'apps/web', { screensBuilt: known(built, 52), screensRecorded: known(built, 52), screensVerified: known(checked, 52) }),
  measured(ImportPart.INTERFACE, 'packages/ui', { componentsBuilt: known(64, 64), componentsRecorded: known(64, 64), componentsVerified: known(checked < 52 ? 61 : 64, 64) }),
];
const suite = (run: number) => measured(ImportPart.TESTS, 'apps/web', { sprintId: 'd4', suite: 'web', testingStage: TestingStage.BASELINE, runState: run < 543 ? TestRunState.RUNNING : TestRunState.PASSED, testsMapped: known(543, 543), testsRun: known(run, 543) });
const buildWork = [{ sprintId: 'd2', component: 'apps/web', tasks: known(5, 9) }, { sprintId: 'd3', component: 'packages/ui' }];
const statement = (number: number, text: string, fields: object = {}) => ({ number, text, deliverableNumber: number, deliverableTitle: titles[number - 1] ?? '', ...fields });
const statements = [
  statement(1, 'The guide in .lgtm/repository.md describes apps/web, services/api and the shared packages.'),
  statement(2, 'The website in apps/web is in OpenPencil with sample data.'), statement(3, 'Each component of packages/ui has a master with its variants.'),
  statement(4, 'The tests of apps/web and services/api are matched to their suites.'), statement(5, 'The map names each area of the code.'),
];
const extra = (number: number, deliverableTitle: string, text: string) => statement(number, text, { deliverableTitle, proposed: true, pending: true, failurePrevented: 'The pages have no drawing.', ownerWork: 'None.', canDefer: true });

function answer(studio: StudioSite, progress: Progress) { studio.server.answer(WorkService.method.getImportProgress, () => progress); }
/** An import past Define with its four teams. `reviewers` names the deliverables that have an independent reviewer. */
function importing(studio: StudioSite, { reviewers = [1, 5], state = AgentState.WORKING, more = [] as object[], grid = true } = {}) {
  change(studio, IMPORT, { importScopeReady: true, settings: grid ? { importExtras: extras } : {} });
  studio.server.save(WorkService.method.watchProjectStages, { id: IMPORT, phaseId: 'import', endResult: { goal: '', revision: 3, agreed: true, agreedRevision: 2, agreedAt: at(300), statements: [...statements, ...more] } } as { id: string });
  for (const i of [1, 2, 3, 4]) studio.server.remove(AgentService.method.watchAgents, `${IMPORT}-s${i}`);
  studio.server.change(AgentService.method.watchAgents, IMPORT + '-lead', { state: state === AgentState.WORKING ? AgentState.IDLE : state });
  for (const n of reviewers) agent(studio, 'rev-' + n, IMPORT, AgentRole.REVIEWER, 'Reviewer ' + n, state, { reviewTeamId: 'reviews-' + IMPORT, assignmentSprintId: 'd' + n, assignmentLabel: `${n}. ${titles[(n - 1) % 5]}`, startedAt: at(n * 3) });
  for (const [id, name] of [['guide', 'Architecture'], ['website', 'Website'], ['library', 'Component library'], ['tests', 'Tests']] as const) {
    agent(studio, id + '-lead', IMPORT, AgentRole.TEAM_LEAD, 'Build lead', state, { teamId: id });
    studio.server.save(WorkService.method.watchTeams, { id, projectId: IMPORT, name, leadAgentId: id + '-lead', branch: 'import/' + id, sprintIds: [], createdAt: at(200) });
  }
}
async function openImport(page: Page, studio: StudioSite, path = '/center/import') {
  await openStudio(page, studio);
  await expand(page);
  await goTo(page, `/p/${IMPORT}${path}`);
}
/** The first picture: two deliverables are built, one is accepted and one is under review. */
function building(studio: StudioSite) {
  say(studio, ['agent', 'The repository guide is accepted. The component library goes into review when its last three states are checked.']);
  importing(studio);
  sprints(studio, ['done', 'execute', 'verify', 'execute', 'verify']);
  task(studio, 2, 'Build the settings screens', TaskState.CLAIMED, 14);
  task(studio, 4, 'Run the web suite', TaskState.CLAIMED, 6);
  task(studio, 2, 'Build the last 8 screens', TaskState.QUEUED);
  task(studio, 1, 'Write the commands of the guide', TaskState.DONE, 11);
  answer(studio, { parts: [...pages(44, 31), suite(412)], buildWork, delivery: 'queued',
    reviews: [review(1, 'done'), review(2, 'queued'), review(3, 'queued'), review(4, 'queued'), review(5, 'running')],
    drawing: [drawing('capture_ui_page', 'running', 2, 6), drawing('check_ui_item', 'queued', 0, 3, 'library'), drawing('add_ui_flow', 'queued', 0, 14), drawing('check_ui_item', 'finished', 8, 8)] });
}
const row = (page: Page, n: number) => page.locator('.pl-table tbody tr').nth(n - 1).locator('td');

test('C the import has a row for each deliverable', async ({ page, studio }) => {
  building(studio);
  await openImport(page, studio);
  await expect(page.locator('.pl-table tbody tr')).toHaveCount(5);
  await expect(row(page, 1)).toHaveText(['3/3 tasks', '—', 'Accepted', '—']);
  await expect(row(page, 2)).toHaveText(['44/52 screens', '31/52 screens', '—', '—']);
  await expect(row(page, 3)).toHaveText(['64/64 states', '61/64 states', 'Queued', '—']);
  await expect(row(page, 4)).toHaveText(['543/543 tests', '412/543 tests', '—', '—']);
  await expect(row(page, 5)).toHaveText(['3/3 tasks', '—', 'Reviewing', '—']);
  await expect(page.locator('.pl-pct')).toHaveText(/^\d\d%$/);
  await expect(tree(page, 'Import lgtm-studio').locator('.state')).toHaveText(await page.locator('.pl-pct').innerText());
  const block = (name: string) => page.getByRole('region', { name, exact: true }).getByRole('listitem');
  await expect(block('Running now')).toHaveText(['Build the settings screens14 min2 · Website', 'Run the web suite6 min4 · Tests', 'Review Architecture map15 min5 · Reviews']);
  await expect(block('Next')).toHaveText(['Review Component library3 · Reviews', 'Build the last 8 screens2 · Website']);
  await expect(block('Finished last')).toHaveText(/^Write the commands of the guide\d\d:\d\d1 · Architecture$/);
  await expect(block('In the drawing now')).toHaveText(['Capture 6 states2 of 6Website']);
  await expect(block('Waiting for the drawing')).toHaveText(['Check 3 statesComponent library', 'Link 14 pagesWebsite']);
  await expect(block('Last in the drawing')).toHaveText(['Checked 8 statesWebsite']);
  await expect(page.locator('.pl-head').getByRole('button', { name: 'Review deliverables' })).toBeVisible();
  await shoot(page, 'C1-building');
});

test('C a paused import has no running work', async ({ page, studio }) => {
  building(studio);
  studio.server.change(WorkService.method.watchTasks, 'it' + (taskNumber - 3), { holderAgentId: 'website-lead' });
  // While the agents still stop, only the work of those that stopped stands still.
  studio.server.change(AgentService.method.watchAgents, 'website-lead', { state: AgentState.STOPPED, paused: true });
  change(studio, IMPORT, { pause: { pausedAt: at(2), agents: 7, stopped: 1 } });
  await openImport(page, studio);
  const block = (name: string) => page.getByRole('region', { name, exact: true }).getByRole('listitem');
  await expect(block('Running now')).toHaveText([/^Run the web suite/, /^Review Architecture map/]);
  await expect(block('Next').first()).toHaveText('Build the settings screens2 · Website');
  change(studio, IMPORT, { pause: { pausedAt: at(2), agents: 7, stopped: 7 } });
  await expect(block('Running now')).toHaveCount(0);
  await expect(block('In the drawing now')).toHaveCount(0);
  await expect(row(page, 5)).toHaveText(['3/3 tasks', '—', 'Paused', '—']);
  await page.getByRole('button', { name: '2 more' }).click();
  await expect(block('Next')).toHaveText(['Build the settings screens2 · Website', 'Run the web suite4 · Tests', 'Review Architecture map5 · Reviews', 'Review Component library3 · Reviews', 'Build the last 8 screens2 · Website']);
  await expect(page.locator('.ic-progress .ip-spin')).toHaveCount(0);
  await shoot(page, 'C7-paused');
});

test('B a paused discovery is not a stopped one', async ({ page, studio }) => {
  const id = 'importbilling';
  await openStudio(page, studio);
  await goTo(page, `/p/${id}/center/discover`);
  await expect(page.getByRole('heading', { name: 'Mapping billing-api', exact: true })).toBeVisible();
  studio.server.change(AgentService.method.watchAgents, id + '-lead', { state: AgentState.STOPPED, paused: true });
  change(studio, id, { pause: { pausedAt: at(2), agents: 3, stopped: 3 } });
  await expect(page.locator('.ic-status')).toHaveText('Import paused');
  await expect(page.locator('.dc-head h2')).toHaveText('billing-api');
  await expect(page.locator('.dc-parts li[data-state="working"]').first()).toContainText('Paused');
  await expect(page.locator('.dc-parts .auth-spin')).toHaveCount(0);
  await expect(page.getByText(/Discovery stopped/)).toHaveCount(0);
  await shoot(page, 'B6-paused-discovery');
});

test('C the import under review shows a blocked review and shared screens', async ({ page, studio }) => {
  say(studio, ['agent', 'All deliverables are built. The review of the test suites waits for the review browser.']);
  importing(studio, { reviewers: [1, 2, 3, 4] });
  sprints(studio, ['done', 'verify', 'done', 'verify', 'verify']);
  // Two deliverables hold screens of the same interface path, and the server cannot split them.
  answer(studio, { parts: [...pages(52, 52), suite(543)], delivery: 'queued', buildWork: [{ ...buildWork[0]!, tasks: known(9, 9) }, buildWork[1]!, { sprintId: 'd5', component: 'apps/web', tasks: known(4, 4) }],
    reviews: [review(1, 'done'), review(2, 'running'), review(3, 'done'), review(4, 'blocked'), review(5, 'queued')], drawing: [] });
  await openImport(page, studio);
  await expect(row(page, 2)).toHaveText(['9/9 tasks', '52/52 screens · shared', 'Reviewing', '—']);
  await expect(row(page, 5)).toHaveText(['4/4 tasks', '52/52 screens · shared', 'Queued', '—']);
  await expect(row(page, 4).nth(2)).toHaveText('Blocked');
  await expect(page.getByRole('region', { name: 'In the drawing now' })).toHaveCount(0);
  await shoot(page, 'C2-under-review');
});

test('C a finished import reads 100% and keeps every row', async ({ page, studio }) => {
  say(studio, ['agent', 'The import is delivered.']);
  change(studio, IMPORT, { importStatus: ImportStatus.COMPLETE });
  importing(studio, { reviewers: [1, 2, 3, 4, 5], state: AgentState.STOPPED });
  sprints(studio, Array(5).fill('done'));
  task(studio, 2, 'Build the last 8 screens', TaskState.DONE, 42);
  answer(studio, { parts: [...pages(52, 52), suite(543)], buildWork, delivery: 'done', reviews: [1, 2, 3, 4, 5].map((n) => review(n, 'done')), drawing: [] });
  await openImport(page, studio);
  await expect(page.locator('.pl-pct')).toHaveText('100%');
  await expect(page.getByRole('img', { name: 'Delivered' })).toHaveCount(5);
  await expect(page.locator('.pl-table').getByText('Accepted', exact)).toHaveCount(5);
  await expect(page.getByRole('region', { name: 'Running now' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Pause import' })).toHaveCount(0);
  await shoot(page, 'C3-complete');
});

const refusal = 'GitHub refused the push: the base branch changed.';
/** The rows of the import among the decisions on Home. */
async function decisions(page: Page) {
  await goTo(page, '/home');
  await expect(page.locator('.hc-attention .rq').first()).toBeVisible();
  return page.locator('.hc-attention .rq').filter({ has: page.locator('.rq-project', { hasText: 'Import lgtm-studio' }) });
}

test('C the approval and the delivery of an import are listed once', async ({ page, studio }) => {
  importing(studio, { reviewers: [] });
  sprints(studio, Array(5).fill('done'));
  answer(studio, {});
  const stage = (phaseId: string, agreed: boolean, more: object[] = []) => studio.server.change(WorkService.method.watchProjectStages, IMPORT, { phaseId, endResult: { goal: '', revision: 3, agreed, statements: [...statements, ...more] } });
  await openStudio(page, studio);
  await expect(page.locator('.app')).toBeVisible();
  studio.server.remove(RequestService.method.watchRequests, 'q-' + IMPORT + '-products');
  const rows = await decisions(page);
  await expect(rows).toHaveCount(0);
  stage('import', false);
  await expect(rows).toHaveCount(1);
  await expect(rows.first()).toContainText(/Review deliverables\s*Approval/);
  // One approval also saves the decisions about the proposals, so the proposal stands alone.
  stage('import', false, [extra(7, 'Example pages', 'The example pages in services/examples are in OpenPencil.')]);
  await expect(rows.first()).toContainText('7 · Example pages');
  await expect(rows).toHaveCount(1);
  stage('delivery', true);
  await expect(rows.first()).toContainText(/Deliver 5 deliverables\s*Merge/);
  await expect(rows).toHaveCount(1);
  await page.getByRole('button', { name: /open request/ }).click();
  await expect(page.getByRole('menuitem', { name: 'Deliver 5 deliverables' })).toHaveCount(1);
  await page.getByRole('menuitem', { name: 'Deliver 5 deliverables' }).click();
  await expect(page).toHaveURL(new RegExp(`/p/${IMPORT}/deliverables$`));
  await goTo(page, '/home');
  await rows.first().click();
  await expect(page).toHaveURL(new RegExp(`/p/${IMPORT}/deliverables$`));
  await goTo(page, '/home');
  // The choice takes the row away.
  stage('publishing', true);
  await expect(rows).toHaveCount(0);
});

test('C a delivery is told the same way in the plan, the header and the tree', async ({ page, studio }) => {
  say(studio, ['agent', 'All five deliverables are accepted.']);
  importing(studio, { reviewers: [], state: AgentState.IDLE });
  sprints(studio, Array(5).fill('done'));
  const phase = (phaseId: string) => studio.server.change(WorkService.method.watchProjectStages, IMPORT, { phaseId });
  const deliver = async (delivery: string) => {
    answer(studio, { parts: [...pages(52, 52), suite(543)], buildWork, delivery, reviews: [1, 2, 3, 4, 5].map((n) => review(n, 'done')), drawing: [] });
    await page.reload();
    await expect(page.locator('.pl-table tbody tr')).toHaveCount(5);
    await expand(page);
  };
  const delivered = page.locator('.pl-table tbody td:last-child');
  const block = (name: string) => page.getByRole('region', { name, exact: true }).getByRole('listitem');
  const needs = page.locator('[data-item="delivery"]');
  const waits = page.locator('.ic-status');
  phase('delivery');
  answer(studio, {});
  await openImport(page, studio);
  // The first choice of the owner is open.
  await deliver('queued');
  await expect(block('Next')).toHaveText(['Deliver 5 deliverablesImport lead']);
  await expect(delivered).toHaveText(Array(5).fill('Queued'));
  await expect(waits).toHaveText('Waiting for your decision');
  await expect(tree(page, 'Import lgtm-studio').getByRole('img', { name: 'Waiting for your decision' })).toBeVisible();
  await expect(page.locator('.ip-group')).toHaveCount(0);
  // The delivery was refused.
  change(studio, IMPORT, { importGithubRepository: 'example/lgtm-studio', merge: { deliveryError: refusal },
    ...stall([stalled('owner/delivery/' + IMPORT, 'Import lgtm-studio', Cause.OTHER, Action.NONE, 3, { kind: Kind.DELIVERY, text: refusal })]) });
  await deliver('blocked');
  await expect(waits).toHaveText('Waiting for your decision');
  // The tree shows the stall beside the number of decisions, and the notice says the same reason as the plan.
  await expect(tree(page, 'Import lgtm-studio').locator('.tree-stall')).toHaveText('1');
  await expect(page.locator('.pn.one .pn-cause')).toHaveText(refusal);
  await expect(delivered).toHaveText(Array(5).fill('Blocked'));
  await expect(page.locator('.ip-group[data-group="needs"] li')).toHaveCount(1);
  await expect(needs).toHaveText(/^Deliver 5 deliverables\s*Blocked\s*GitHub refused the push: the base branch changed\.\s*Deliverables$/);
  for (const name of ['Running now', 'Next']) await expect(block(name)).toHaveCount(0);
  await expect(page.locator('.ic-progress .ip-spin')).toHaveCount(0);
  await shoot(page, 'C8-blocked-delivery');
  await needs.getByRole('link', { name: 'Deliverables' }).click();
  await expect(page).toHaveURL(new RegExp(`/p/${IMPORT}/deliverables$`));
  await expect(page.getByRole('button', { name: 'Retry GitHub delivery' })).toBeVisible();
  await page.goBack();
  // The owner tried again, and the server publishes.
  phase('publishing');
  change(studio, IMPORT, { stall: undefined });
  await deliver('running');
  await expect(block('Running now')).toHaveText(['Deliver 5 deliverablesImport lead']);
  await expect(delivered).toHaveText(Array(5).fill('Running'));
  await expect(needs).toHaveCount(0);
});

test('C an errored lead shows in every phase of the delivery', async ({ page, studio }) => {
  importing(studio, { reviewers: [] });
  const lead = (fields: object) => studio.server.change(AgentService.method.watchAgents, IMPORT + '-lead', fields);
  await openImport(page, studio);
  for (const phaseId of ['delivery', 'publishing', 'handover']) {
    studio.server.change(WorkService.method.watchProjectStages, IMPORT, { phaseId });
    // A lead that finished its work has not stopped the import.
    lead({ state: AgentState.STOPPED, finished: true });
    await expect(page.locator('.ic-stopped')).toHaveCount(0);
    lead({ state: AgentState.FAILED, finished: false });
    await expect(page.locator('.ic-stopped.errored')).toContainText('Import stopped');
    await expect(tree(page, 'Import lgtm-studio').locator('.state')).toHaveText('Stopped');
  }
});

test('A work of an import that waits for the owner says the reason and leads to the deliverables', async ({ page, studio }) => {
  importing(studio, { reviewers: [] });
  sprints(studio, ['done', 'paused', 'done']);
  const waits = (id: string, title: string, text: string, fields: object) => stalled(id, title, Cause.OTHER, Action.NONE, 40, { text, ...fields });
  const delivery = waits('owner/delivery/' + IMPORT, 'Import lgtm-studio', refusal, { kind: Kind.DELIVERY });
  const paused = waits('owner/paused/d2', titles[1]!, 'The review paused after three rejections.', { kind: Kind.REVIEW, sprintId: 'd2' });
  change(studio, IMPORT, stall([delivery]));
  await openImport(page, studio);
  const one = page.locator('.pn.one');
  await expect(one.locator('.pn-cause')).toHaveText(delivery.text);
  await expect(one.getByRole('button')).toHaveCount(0);
  await expect(one.locator('.pn-work')).toHaveAttribute('href', `#/p/${IMPORT}/deliverables`);
  change(studio, IMPORT, stall([delivery, paused]));
  const rows = page.locator('.pn-list li');
  await expect(rows.locator('.pn-cause')).toHaveText([delivery.text, paused.text]);
  await expect(rows.getByRole('button')).toHaveCount(0);
  for (const row of await rows.all()) await expect(row.locator('.pn-work')).toHaveAttribute('href', `#/p/${IMPORT}/deliverables`);
  // Other work with the same cause keeps its own place: a review that waits for a sign-in, and previews that are still selected.
  const signIn = waits('review/d3', titles[2]!, 'The Claude Code sign-in expired. A new sign-in lets the work go on.', { kind: Kind.REVIEW, sprintId: 'd3', agentId: 'website-lead' });
  const previews = waits('owner/handover/' + IMPORT, 'Import lgtm-studio', 'The import is delivered. The previews that the owner refused are still selected.', { kind: Kind.PROJECT });
  change(studio, IMPORT, stall([signIn, previews]));
  await expect(rows.first().locator('.pn-work')).toHaveAttribute('href', `#/p/${IMPORT}/sprint/d3`);
  await expect(rows.last().locator('.pn-work')).toHaveAttribute('href', `#/p/${IMPORT}`);
  change(studio, IMPORT, stall([delivery, paused]));
  await expect(rows.last().locator('.pn-cause')).toHaveText(paused.text);
  // No reason is cut off.
  expect(await rows.locator('.pn-cause').evaluateAll((all) => all.every((x) => x.scrollWidth <= x.clientWidth))).toBe(true);
  await shoot(page, 'A9-waits-for-owner');
});

test('C an import without Extras counts the screens and the tasks of its sprints', async ({ page, studio }) => {
  say(studio, ['agent', 'No extra was chosen. The guide and the screens of the end result are under way.']);
  importing(studio, { reviewers: [], grid: false });
  sprints(studio, ['execute', 'execute'], titles, [{ done: 1, queued: 2 }]);
  answer(studio, { parts: [create(ImportProgressPartSchema, { capability: ImportPart.INTERFACE, sprintId: 'd2', screensRecorded: known(2, 6), screensVerified: known(1, 6) })],
    delivery: 'queued', reviews: [review(1, 'queued'), review(2, 'queued')] });
  await openImport(page, studio);
  await expect(row(page, 1)).toHaveText(['1/3 tasks', '—', '—', '—']);
  await expect(row(page, 2)).toHaveText(['2/6 screens', '1/6 screens', '—', '—']);
  await shoot(page, 'C4-without-extras');
});

test('C an import without work, and one with many long names', async ({ page, studio }) => {
  importing(studio, { reviewers: [], grid: false });
  answer(studio, {});
  await openImport(page, studio);
  await expect(page.locator('.ic-progress')).toBeVisible();
  await expect(page.locator('.pl-table')).toHaveCount(0);
  await expect(page.locator('.pl-pct')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Review deliverables' })).toBeVisible();
  await shoot(page, 'C5-no-work');
  const names = Array.from({ length: 11 }, (_, i) => i % 3 ? titles[i % 5]! : longTitle);
  importing(studio, { reviewers: [2, 4, 6] });
  sprints(studio, names.map((_, i) => ['verify', 'execute', 'done'][i % 3]!), names);
  names.forEach((_, i) => task(studio, i + 1, `Build ${longTitle.toLowerCase()} ${i + 1}`, i % 2 ? TaskState.QUEUED : TaskState.CLAIMED, 9 + i * 41));
  studio.server.change(WorkService.method.watchTeams, 'website', { name: 'Administration console and permission dialogs' });
  answer(studio, { parts: [...pages(44, 31), suite(412)], buildWork, delivery: 'queued', reviews: names.map((_, i) => review(i + 1, ['running', 'blocked', 'done', 'queued'][i % 4]!, names)),
    drawing: [drawing('capture_ui_page', 'running', 0, 1, 'website', 'administration-console/permission-dialog-with-every-choice-open'), ...Array.from({ length: 14 }, (_, i) => drawing('check_ui_item', 'queued', 0, i + 4))] });
  await page.reload();
  await expect(page.locator('.pl-table tbody tr')).toHaveCount(11);
  await expect(page.getByRole('region', { name: 'Waiting for the drawing' }).getByRole('listitem')).toHaveCount(4);
  await shoot(page, 'C6-long-names');
  await page.getByRole('button', { name: '11 more' }).click();
  await expect(page.getByRole('region', { name: 'Waiting for the drawing' }).getByRole('listitem')).toHaveCount(14);
});

test('D every approval names the number and the title of its deliverable', async ({ page, studio }) => {
  building(studio);
  studio.server.set(AgentService.method.watchThread, [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, beganAt: at(8),
    references: [7, 9].map((number) => ({ target: { case: 'statementNumber', value: number } })),
    content: { case: 'text', value: 'Two deliverables are not in the approved list. The example pages have no drawing yet. The phone screens exist only as a branch.' } }]);
  // An amendment keeps its own number for the decision and names the deliverable that it changes.
  importing(studio, { more: [extra(7, 'Example pages', 'The example pages in services/examples are in OpenPencil.'), { ...extra(9, 'Website screens', 'The website in apps/web and the phone screens are in OpenPencil.'), deliverableNumber: 2 }] });
  await openImport(page, studio, '/deliverables');
  await expect(page.locator('.mc-decide .dl-tag')).toHaveText(['7Example pages', '2Website screens']);
  await expect(page.locator('.chat-decision .dl-tag')).toHaveText('7Example pages');
  await expect(page.getByRole('radiogroup', { name: 'Proposal 2', exact: true })).toBeVisible();
  await page.locator('.chat-decision').getByRole('button', { name: 'Next (1/2)' }).click();
  await expect(page.getByRole('region', { name: 'Proposal 2', exact: true })).toBeVisible();
  await expect(page.getByRole('region', { name: 'Proposal 9', exact: true })).toHaveCount(0);
  await page.locator('.chat-decision').getByRole('button', { name: 'Next (2/2)' }).click();
  // A decision that waits is a question. The triangle stands only for a stall.
  const wait = tree(page, 'Import lgtm-studio').locator('.ip-waits');
  await expect(wait).toHaveText(/^\d\d%$/);
  await expect(wait.locator('svg circle')).toHaveCount(1);
  await expect(page.getByText('2 · Website screens', exact).first()).toBeVisible();
  await page.locator('.bell').click();
  await expect(page.getByRole('menuitem', { name: /7 · Example pages/ })).toBeVisible();
  await page.keyboard.press('Escape');
  await shoot(page, 'D1-approvals');
});

test('D a paused review names its deliverable in the chat and on the page', async ({ page, studio }) => {
  building(studio);
  // The sprint got another name, and the deliverable keeps its title.
  studio.server.change(WorkService.method.watchSprints, 'd2', { phaseId: 'paused', name: 'Screens of the website', outputs: [{ phaseId: 'verify', text: 'Two links of the settings screen are missing.' }] });
  await openImport(page, studio, '/deliverables');
  await expect(page.locator('.chat-decision')).toContainText('2Website screensReview paused');
  await expect(page.locator('.mc-proposals .mc-decide')).toHaveText('2Website screensReview paused');
  await expect(page.getByRole('region', { name: 'Review paused for Website screens', exact: true })).toBeVisible();
  await goTo(page, '/home');
  await expect(page.getByText('Retry review of 2 · Website screens?')).toBeVisible();
  await goTo(page, `/p/${IMPORT}/deliverables`);
  await shoot(page, 'D2-review-paused');
});

test('E the reviewers are one team with a row for each deliverable', async ({ page, studio }) => {
  building(studio);
  // The second reviewer of the map replaced the first.
  agent(studio, 'rev-old', IMPORT, AgentRole.REVIEWER, 'Reviewer 9', AgentState.STOPPED, { reviewTeamId: 'reviews-' + IMPORT, assignmentSprintId: 'd5', assignmentLabel: '5. Architecture map', startedAt: at(90) });
  await openImport(page, studio);
  await expand(page, 'project:' + IMPORT, 'reviews:' + IMPORT);
  const rows = page.locator('.tree-row').filter({ has: page.locator('.tree-num') });
  await expect(rows).toHaveText(titles.map((title, i) => new RegExp(`${i + 1}.*${title}`)));
  await expect(rows.nth(0).getByRole('img', { name: 'Accepted' })).toBeVisible();
  await expect(rows.nth(4).getByRole('img', { name: 'Reviewing' })).toBeVisible();
  // The team holds each reviewer once: no row of its own names an agent beside the team.
  await expect(tree(page, /^Reviewer \d/)).toHaveCount(0);
  await shoot(page, 'E1-reviewers-in-the-sidebar');
  await rows.nth(4).click();
  await expect(page).toHaveURL(/conversation\/rev-5$/);
});
