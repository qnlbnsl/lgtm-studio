// The run of a project: stalled work, the pause, the progress of an import, the approvals, the reviewers and the
// failures that a task kept. LGTM_PICTURES names a folder for pictures; without it only the assertions run.
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, PermissionLevel, ThreadItemKind } from '@lgtm/api/agents';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ImportStatus, ProjectService } from '@lgtm/api/projects';
import { TaskOutcome, TaskEventKind, TaskState, WorkService } from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import type { Count, Deliverable, ImportPlan, ProjectRun, Stall, WorkRow } from '../src/project-run';
import { goTo, openStudio, studioTest, type StudioSite } from './support/studio/server';
import { importWorkspace } from './support/studio/import-projects';

const folder = process.env.LGTM_PICTURES;
const test = studioTest(importWorkspace);
test.use({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 }, timezoneId: 'UTC' });
test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The layouts are drawn for the desktop.'); });

const minute = 60_000, now = Date.now(), ago = (n: number) => now - n * minute;
const CONSOLE = 'console', IMPORT = 'importlgtm';

/** Puts what the server will send later into the store. */
async function run(page: Page, project: string, value: ProjectRun) {
  await page.evaluate(([project, value]) => {
    const { store, act } = window.lgtm;
    (store.state.runs ??= {})[project as string] = value as never;
    act.toggleExpanded('repo:lgtm', true);
  }, [project, value] as const);
}
const expand = (page: Page, ...keys: string[]) => page.evaluate((keys) => { for (const key of keys) window.lgtm.act.toggleExpanded(key, true); }, keys);
async function shoot(page: Page, name: string, light = true) {
  await expect(page.locator('[aria-busy="true"]')).toHaveCount(0);
  if (!folder) return;
  await page.mouse.move(700, 899);
  for (const theme of light ? ['dark', 'light'] as const : ['dark'] as const) {
    await page.evaluate((theme) => { window.lgtm.act.setPref('theme', theme); }, theme);
    await page.evaluate(() => document.fonts.ready);
    // The sample server closes its streams now and then, so a picture counts only between two live moments.
    const live = () => expect(page.getByText('Reconnecting', { exact: true })).toHaveCount(0);
    await expect(async () => {
      await live(); await page.waitForTimeout(250);
      await page.screenshot({ path: `${folder}/${name}-${theme}.png`, animations: 'disabled' });
      await live();
    }).toPass();
  }
}
const say = (studio: StudioSite, ...lines: [string, string][]) => studio.server.set(AgentService.method.watchThread, lines.map(([who, text], i) => ({
  number: BigInt(i + 1), turn: 1n, threadRevision: 1n, kind: who === 'owner' ? ThreadItemKind.USER : ThreadItemKind.AGENT, beganAt: timestampFromMs(ago(60 - i * 5)), content: { case: 'text', value: text } })));
const agent = (studio: StudioSite, id: string, projectId: string, role: AgentRole, name: string, state: AgentState, fields: object = {}) => studio.server.save(AgentService.method.watchAgents, {
  id, projectId, role, name, runnerId: 'studio', harness: 'claude', modelId: 'opus', effortId: 'high', permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, state,
  threadRevision: 1n, startedAt: timestampFromMs(ago(180)), startedByAgentId: projectId + '-lead', ...fields } as { id: string });

// ---- the ordinary project ------------------------------------------------------------------------
function consoleTeams(studio: StudioSite, paused = false) {
  const work = paused ? AgentState.STOPPED : AgentState.WORKING, idle = paused ? AgentState.STOPPED : AgentState.IDLE;
  say(studio, ['owner', 'Keep the thread view small. The Git views can follow.'],
    ['agent', 'The thread view is split into five tasks. Two builders work on it, and the Git views start when the phone layout is merged.']);
  agent(studio, 'git-lead', CONSOLE, AgentRole.TEAM_LEAD, 'Build lead', idle, { teamId: 'console-git' });
  agent(studio, 'nav-lead', CONSOLE, AgentRole.TEAM_LEAD, 'Build lead', AgentState.STOPPED, { teamId: 'console-nav' });
  agent(studio, 'threads-b2', CONSOLE, AgentRole.BUILDER, 'Builder 2', AgentState.STOPPED, { teamId: 'console-threads', startedByAgentId: 'threads-lead' });
  for (const id of ['threads-lead', 'threads-b1', 'threads-tw']) studio.server.change(AgentService.method.watchAgents, id, { state: work });
  studio.server.change(AgentService.method.watchAgents, 'console-lead', { state: idle });
  const team = (id: string, name: string, leadAgentId: string, sprintIds: string[]) => studio.server.save(WorkService.method.watchTeams,
    { id, projectId: CONSOLE, name, leadAgentId, branch: 'feature/' + id, sprintIds, createdAt: timestampFromMs(ago(900)) });
  team('console-nav', 'Navigation', 'nav-lead', ['sp1']);
  team('console-git', 'Git views', 'git-lead', ['sp7']);
  studio.server.save(WorkService.method.watchTasks, { ...studio.server.list<{ id: string }>(WorkService.method.watchTasks).find((t) => t.id === 't22')!, state: TaskState.CLAIMED, holderAgentId: 'threads-b2' } as { id: string });
}
const teams: ProjectRun['teams'] = {
  'console-nav': { finished: ago(240) },
  'console-git': { hold: { until: 'LS-A01-2 Thread view', to: `/p/${CONSOLE}/sprint/sp2`, reason: 'Both change the layout of the pane.', since: ago(95) } },
};
const stall = (id: string, label: string | undefined, title: string, cause: Stall['cause'], since: number, who = {}): Stall =>
  ({ id, ...(label && { label }), title, to: `/p/${CONSOLE}/sprint/sp2`, cause, since: ago(since), ...who });
const five = [
  stall('1', 'LS-A01-21', 'Group tool calls under one disclosure', 'no_reviewer', 74),
  stall('2', 'LS-A01-22', 'Large items load on request', 'agent_stopped', 61, { agent: 'Builder 2' }),
  stall('3', 'LS-A01-7', 'Phone layout pass', 'lead_idle', 52, { agent: 'Build lead' }),
  stall('4', 'LS-A01-18', 'Thread opens at the latest message', 'folder_held', 47, { agent: 'Builder 1' }),
  stall('5', undefined, 'Screen reviews', 'browser_offline', 38, { machine: 'Buildbox' }),
];
async function openConsole(page: Page, studio: StudioSite, path: string, value: ProjectRun) {
  await openStudio(page, studio);
  await goTo(page, `/p/${CONSOLE}${path}`);
  await run(page, CONSOLE, value);
  await expand(page, 'project:' + CONSOLE);
}

test('A stalled work', async ({ page, studio }) => {
  consoleTeams(studio);
  await openConsole(page, studio, '/board', { stalls: [five[1]!], teams });
  await expect(page.locator('.pn.one')).toBeVisible();
  await shoot(page, 'A1-one-stall');
  await run(page, CONSOLE, { stalls: five, teams });
  await expect(page.locator('.pn-list li')).toHaveCount(5);
  // One notice for the project, and it takes no answer.
  await expect(page.locator('.pn')).toHaveCount(1);
  await expect(page.locator('.pn :is(input, textarea)')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Start reviewer' })).toBeVisible();
  await shoot(page, 'A2-five-stalls');
  const long = 'Keep the scroll position of every thread when the conversation is resized, reloaded or opened from a link in a message';
  await run(page, CONSOLE, { teams, stalls: Array.from({ length: 9 }, (_, i) => ({ ...five[i % 5]!, id: 'w' + i, title: long, label: 'LS-A01-' + (180 + i),
    ...(i % 5 === 4 && { machine: 'continuous-integration-runner-03' }) })) });
  await shoot(page, 'A3-nine-stalls-long-names', false);
  await run(page, CONSOLE, { teams, stalls: [{ ...five[4]!, title: long, label: 'LS-A01-188', machine: 'continuous-integration-runner-03' }] });
  await shoot(page, 'check-A-one-long', false);
});

test('B pause', async ({ page, studio }) => {
  consoleTeams(studio);
  await openConsole(page, studio, '/board', { teams });
  await expand(page, 'team:console-threads');
  await shoot(page, 'B1-running-with-pause-button');
  await goTo(page, `/p/${CONSOLE}/team/console-git`);
  await expect(page.locator('.pn-team')).toContainText('On hold');
  await shoot(page, 'B4-team-on-hold');
  await goTo(page, `/p/${CONSOLE}/team/console-nav`);
  await expect(page.locator('.pn-team')).toContainText('Finished');
  await shoot(page, 'check-B-team-finished', false);
  await goTo(page, `/p/${CONSOLE}/team`);
  await shoot(page, 'B5-teams', true);
});
test('B paused', async ({ page, studio }) => {
  consoleTeams(studio, true);
  const agents = ['console-lead', 'threads-lead', 'threads-b1', 'threads-tw', 'git-lead'];
  await openConsole(page, studio, '/board', { teams, pause: { since: ago(12), agents, stopped: 5, offline: [] } });
  await expand(page, 'team:console-threads');
  await expect(page.getByRole('button', { name: 'Resume 5 agents' })).toHaveCount(1);
  await expect(page.getByRole('button', { name: 'Pause project' })).toHaveCount(0);
  await expect(page.locator('.composer-state')).toHaveText('Project lead is paused');
  // Builder 2 stopped before the pause, so its row keeps the word.
  await expect(page.locator('.tree-row', { hasText: 'Builder 1' })).toContainText('Paused');
  await expect(page.locator('.tree-row', { hasText: 'Builder 2' })).toContainText('Stopped');
  await shoot(page, 'B3-paused');
  for (const id of ['threads-b1', 'threads-tw']) studio.server.change(AgentService.method.watchAgents, id, { state: AgentState.WORKING });
  await expect(page.locator('.tree-row', { hasText: 'Builder 1' })).toContainText('Working');
  await run(page, CONSOLE, { teams, pause: { since: ago(0), agents, stopped: 3, offline: ['buildbox'] } });
  await shoot(page, 'B2-pausing-machine-offline', false);
});

test('F kept failures', async ({ page, studio }) => {
  consoleTeams(studio);
  const at = (n: number) => timestampFromMs(ago(n));
  studio.server.change(WorkService.method.watchTasks, 't21', { state: TaskState.DONE, outcome: TaskOutcome.COMPLETE, commit: 'a91c3f0de77b4c1a', files: ['src/thread/ToolCalls.tsx'],
    filesChanged: ['src/thread/ToolCalls.tsx', 'src/thread/tool-calls.css'], summary: 'Consecutive tool calls fold into one row that opens on a click.',
    history: [{ kind: TaskEventKind.CLAIMED, agentId: 'threads-b1', at: at(130), note: '' }, { kind: TaskEventKind.FINISHED, agentId: 'threads-b1', at: at(20), outcome: TaskOutcome.COMPLETE, commit: 'a91c3f0de77b4c1a', note: '' }] });
  const kept = (tests: string[]) => [{ suiteKey: 'web', os: 'Linux', baseCommit: '5e2d90b1c4a7f3aa', baseRunId: 'run-base', runId: 'run-task', tests }];
  await openConsole(page, studio, '/sprint/sp2/tasks/t21', { teams, keptFailures: { t21: kept(['clock.test.ts > shows the week number at the turn of the year', 'upload.test.ts > keeps the order of two large files']) } });
  await expect(page.locator('.tk-kept')).toBeVisible();
  await expect(page.getByRole('link', { name: '2 tests failed before this change' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Run on the base commit' })).toHaveAttribute('href', /actions\?run=run-base/);
  await shoot(page, 'F1-task-with-earlier-failures');
  await run(page, CONSOLE, { teams, keptFailures: { t21: [...kept(Array.from({ length: 12 }, (_, i) => `integration/conversation/scroll-position.test.ts > a long conversation with attachments > keeps the position after the window was resized ${i + 1} times`)), { ...kept(['TestCheckoutKeepsUnsavedWork'])[0]!, suiteKey: 'server', os: 'macOS' }] } });
  await page.locator('.tk-kept').scrollIntoViewIfNeeded();
  await shoot(page, 'check-F-long', false);
});

// ---- the import ----------------------------------------------------------------------------------
const titles = ['Repository guide', 'Website screens', 'Component library', 'Test suites', 'Architecture map'];
const D = titles.map((title, i): Deliverable => ({ number: i + 1, title }));
const n = (done: number, total: number, unit: Count['unit']): Count => ({ done, total, unit });
const work = (id: string, title: string, team: string, d?: Deliverable, fields: Partial<WorkRow> = {}): WorkRow => ({ id, title, team, ...(d && { deliverable: d }), ...fields });
const building: ImportPlan = {
  pct: 58,
  rows: [
    { ...D[0]!, built: [n(1, 1, 'documents')], checked: [n(1, 1, 'documents')], review: { state: 'accepted', round: 1 }, delivered: false },
    { ...D[1]!, built: [n(44, 52, 'screens')], checked: [n(31, 52, 'screens')], delivered: false },
    { ...D[2]!, built: [n(64, 64, 'components')], checked: [n(61, 64, 'components')], review: { state: 'queued', round: 1 }, delivered: false },
    { ...D[3]!, built: [n(543, 543, 'tests')], checked: [n(412, 543, 'tests')], delivered: false },
    { ...D[4]!, built: [n(1, 1, 'documents')], checked: [n(1, 1, 'documents')], review: { state: 'running', round: 1 }, delivered: false },
  ],
  running: [
    work('r1', 'Build the settings screens', 'Website', D[1], { since: ago(14) }),
    work('r2', 'Run the web suite', 'Tests', D[3], { since: ago(6) }),
    work('r3', 'Review the architecture map', 'Reviews', D[4], { since: ago(3) }),
  ],
  drawing: {
    now: work('d1', 'Capture 6 screens', 'Website', D[1], { since: ago(2) }),
    waiting: [work('d2', 'Check 3 component states', 'Component library', D[2], { since: ago(5) }), work('d3', 'Save 14 links', 'Website', D[1], { since: ago(4) })],
    last: work('d0', 'Checked 8 screens', 'Website', D[1], { finished: ago(3) }),
  },
  next: [work('n1', 'Review the component library', 'Reviews', D[2]), work('n2', 'Build the last 8 screens', 'Website', D[1])],
  last: work('l1', 'Accepted the repository guide', 'Reviews', D[0], { finished: ago(11) }),
};
const all = (row: ImportPlan['rows'][number]) => ({ ...row, built: row.built.map((c) => ({ ...c, done: c.total })), checked: row.checked.map((c) => ({ ...c, done: c.total })) });
const reviewing: ImportPlan = {
  pct: 85,
  rows: building.rows.map((r, i) => ({ ...all(r), review: ([{ state: 'accepted', round: 1 }, { state: 'running', round: 2 }, { state: 'accepted', round: 1 }, { state: 'queued', round: 1 }, { state: 'rejected', round: 1 }] as const)[i]! })),
  running: [work('r1', 'Review the website screens again', 'Reviews', D[1], { since: ago(9) }), work('r2', 'Repair 2 links of the map', 'Architecture', D[4], { since: ago(4) })],
  drawing: { waiting: [], last: work('d0', 'Checked 52 screens', 'Website', D[1], { finished: ago(21) }) },
  next: [work('n1', 'Review the test suites', 'Reviews', D[3]), work('n2', 'Deliver 5 deliverables', 'Import lead')],
  last: work('l1', 'Accepted the component library', 'Reviews', D[2], { finished: ago(12) }),
};
const complete: ImportPlan = { pct: 100, rows: building.rows.map((r) => ({ ...all(r), review: { state: 'accepted', round: 1 }, delivered: true })), running: [], next: [], drawing: { waiting: [] },
  last: work('l1', 'Delivered 5 deliverables', 'Import lead', undefined, { finished: ago(2) }) };
const longTitle = 'Screens of the administration console with every state of its permission dialogs';
const worst: ImportPlan = {
  pct: 41,
  rows: Array.from({ length: 11 }, (_, i) => ({ number: i + 1, title: i % 3 ? titles[i % 5]! : longTitle, built: i % 4 === 1 ? [n(1044, 1152, 'screens'), n(2310, 2310, 'components')] : [n(118, 118, 'screens')],
    checked: i % 4 === 1 ? [n(931, 1152, 'screens'), n(2188, 2310, 'components')] : [n(87, 118, 'screens')], ...(i % 2 && { review: { state: (['running', 'rejected', 'accepted'] as const)[i % 3]!, round: i % 3 + 1 } }), delivered: false })),
  running: Array.from({ length: 9 }, (_, i) => work('r' + i, `Build ${longTitle.toLowerCase()} ${i + 1}`, 'Administration console and permission dialogs', { number: i + 1, title: longTitle }, { since: ago(9 + i * 41) })),
  drawing: { now: work('d', 'Capture ' + longTitle.toLowerCase(), 'Administration console and permission dialogs', { number: 2, title: longTitle }, { since: ago(12) }),
    waiting: Array.from({ length: 14 }, (_, i) => work('w' + i, `Check ${i + 4} screens`, 'Administration console and permission dialogs', { number: i + 1, title: longTitle }, { since: ago(30 - i) })) },
  next: Array.from({ length: 6 }, (_, i) => work('n' + i, 'Review ' + longTitle.toLowerCase(), 'Reviews', { number: i + 1, title: longTitle })),
  last: work('l', 'Checked ' + longTitle.toLowerCase(), 'Administration console and permission dialogs', { number: 7, title: longTitle }, { finished: ago(3) }),
};
const reviews: ProjectRun['reviews'] = [
  { deliverable: D[0]!, agent: 'rev-1', state: 'accepted', round: 1 }, { deliverable: D[1]!, agent: 'rev-2', state: 'running', round: 2 },
  { deliverable: D[2]!, agent: 'rev-3', state: 'accepted', round: 1 }, { deliverable: D[3]!, agent: 'rev-4', state: 'queued', round: 1 }, { deliverable: D[4]!, agent: 'rev-5', state: 'rejected', round: 1 },
];
const statementOf = (d: Deliverable, text: string) => ({ number: d.number, text });
const statements = [
  statementOf(D[0]!, 'The guide in .lgtm/repository.md describes apps/web, services/api and the shared packages.'),
  statementOf(D[1]!, 'The website in apps/web is in OpenPencil with sample data.'), statementOf(D[2]!, 'Each component of packages/ui has a master with its variants.'),
  statementOf(D[3]!, 'The tests of apps/web and services/api are matched to their suites.'), statementOf(D[4]!, 'The map names each area of the code.'),
];
const extra = (number: number, text: string) => ({ number, text, proposed: true, pending: true, failurePrevented: 'The pages have no drawing.', ownerWork: 'None.', canDefer: true });

async function openImport(page: Page, studio: StudioSite, path: string, value: ProjectRun, proposals: object[] = [], work = AgentState.WORKING) {
  const cell = (component: string, part: ImportPart) => ({ component, part, timing: Timing.NOW });
  studio.server.change(ProjectService.method.watchProjects, IMPORT, { importScopeReady: true, settings: { importExtras: { suites: ['web'], cells: [cell('apps/web', ImportPart.INTERFACE), cell('packages/ui', ImportPart.INTERFACE), cell('apps/web', ImportPart.TESTS)] } } });
  studio.server.save(WorkService.method.watchProjectStages, { id: IMPORT, phaseId: 'import', endResult: { goal: '', revision: 3, agreed: true, agreedRevision: 2, agreedAt: timestampFromMs(ago(300)), statements: [...statements, ...proposals] } } as { id: string });
  for (const i of [1, 2, 3, 4]) studio.server.remove(AgentService.method.watchAgents, `${IMPORT}-s${i}`);
  studio.server.change(AgentService.method.watchAgents, IMPORT + '-lead', { state: work === AgentState.WORKING ? AgentState.IDLE : work });
  reviews!.forEach((r, i) => agent(studio, r.agent, IMPORT, AgentRole.REVIEWER, 'Reviewer ' + (i + 1), r.state === 'running' || work !== AgentState.WORKING ? work : AgentState.IDLE));
  const team = (id: string, name: string) => { agent(studio, id + '-lead', IMPORT, AgentRole.TEAM_LEAD, 'Build lead', work, { teamId: id });
    studio.server.save(WorkService.method.watchTeams, { id, projectId: IMPORT, name, leadAgentId: id + '-lead', branch: 'import/' + id, sprintIds: [], createdAt: timestampFromMs(ago(200)) }); };
  team('website', 'Website'); team('library', 'Component library'); team('tests', 'Tests');
  await openStudio(page, studio);
  await goTo(page, `/p/${IMPORT}${path}`);
  await run(page, IMPORT, value);
}
const chat = (studio: StudioSite) => say(studio, ['agent', 'The repository guide is accepted. The component library goes into review when its last three states are checked.']);

const second = (studio: StudioSite) => say(studio, ['agent', 'All deliverables are built and checked. The website screens are in a second review, because two links were missing.']);
const states = [
  { name: 'a-building', plan: building, pct: '58%', say: chat, light: true }, { name: 'b-under-review', plan: reviewing, pct: '85%', say: second, light: false },
  { name: 'c-complete', plan: complete, pct: '100%', light: false, say: (studio: StudioSite) => say(studio, ['agent', 'The import is delivered.']) },
];
for (const [variant, query] of [['1', ''], ['2', '?plan=2']] as const) for (const state of states) test(`C layout ${variant} ${state.name}`, async ({ page, studio }) => {
  state.say(studio);
  const done = state.plan === complete;
  if (done) studio.server.change(ProjectService.method.watchProjects, IMPORT, { importStatus: ImportStatus.COMPLETE });
  await openImport(page, studio, '/center/import' + query, { plan: state.plan, reviews }, [], done ? AgentState.STOPPED : AgentState.WORKING);
  await expect(page.locator('.pl-pct')).toHaveText(state.pct);
  await expect(page.locator('.pl-head').getByText('Review deliverables', { exact: true })).toBeVisible();
  await shoot(page, `C${variant}${state.name}`, state.light);
  if (state.plan !== building) return;
  await run(page, IMPORT, { plan: worst });
  await shoot(page, `check-C${variant}-worst`, false);
});

test('D approvals', async ({ page, studio }) => {
  const seven = { number: 7, title: 'Example pages' }, nine = { number: 9, title: 'Phone screens' };
  studio.server.set(AgentService.method.watchThread, [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, beganAt: timestampFromMs(ago(8)),
    references: [7, 9].map((number) => ({ target: { case: 'statementNumber', value: number } })),
    content: { case: 'text', value: 'Two deliverables are not in the approved list. The example pages have no drawing yet. The phone screens exist only as a branch.' } }]);
  await openImport(page, studio, '/deliverables', { deliverables: Object.fromEntries([...D, seven, nine].map((d) => [d.number, d])), reviews, plan: building },
    [extra(7, 'The example pages in services/examples are in OpenPencil.'), extra(9, 'The phone screens on the branch feature/phone are in OpenPencil.')]);
  await expect(page.locator('.mc-decide .dl-tag')).toHaveCount(2);
  await expect(page.locator('.mc-decide').nth(0)).toContainText('7Example pages');
  await expect(page.locator('.chat-decision .dl-tag')).toHaveText('7Example pages');
  await expect(page.getByText('9 · Phone screens', { exact: true }).first()).toBeVisible();
  await shoot(page, 'D1-approvals');
});

test('E reviewers', async ({ page, studio }) => {
  second(studio);
  await openImport(page, studio, '/center/import?plan=2', { plan: reviewing, reviews });
  await expand(page, 'project:' + IMPORT, 'reviews:' + IMPORT);
  const rows = page.locator('.tree-row').filter({ has: page.locator('.tree-num') });
  await expect(rows).toHaveCount(5);
  await expect(rows.nth(1).getByRole('img', { name: 'Reviewing' })).toBeVisible();
  // The team holds each reviewer once: no row of its own names an agent beside the team.
  await expect(page.locator('.tree-row').filter({ hasText: /^Reviewer \d/ })).toHaveCount(0);
  await shoot(page, 'E1-reviewers-in-the-sidebar');
  await run(page, IMPORT, { plan: reviewing, reviews: Array.from({ length: 12 }, (_, i) => ({ deliverable: { number: i + 1, title: i % 3 ? titles[i % 5]! : longTitle }, agent: 'rev-' + i, state: (['accepted', 'running', 'rejected', 'queued'] as const)[i % 4]!, round: 2 })) });
  await shoot(page, 'check-E-many', false);
});
