// The Reviews of the Status view, the stuck card with keep, change and drop on the Overview and the
// bell, and the owner's approval of a late round (stage 1, part 3, item s1-loop-C-W1).
//
// The website is the real build. It connects to a fixture server through its own discovery and
// watches. The fixture answers WorkService and AgentService by hand, so each check sees the calls
// that the website makes and the records that it shows.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { ProjectKind, ProjectService } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import {
  FindingSeverity, LedgerFlag, MoveActor, PhaseScope, ReviewRoundMode, ReviewSeriesKind, ReviewSeriesState, ReviewVerdict,
  SprintLane, SprintPriority, StatementDecision, TaskKind, TaskState, WorkService, WorkerComplexity,
  type ProjectStageSchema, type ReviewSeriesSchema, type SprintSchema, type TaskSchema, type WorkflowSchema,
} from '@lgtm/api/work';
import { expect, type Page } from '@playwright/test';
import { controlledAgentUnary, controlledAgentWatch, serveAgentServer } from './support/agent-server';
import { planningWatches } from './support/planning-watch';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };
const minute = 60_000;
const hour = 60 * minute;
const now = Date.now();
const at = (msAgo: number) => timestampFromMs(now - msAgo);

const machine = { id: 'rv-machine', name: 'Review machine', state: RunnerState.ONLINE, agentLimit: 4 };
const folder = { id: 'rv-folder', runnerId: machine.id, resolvedPath: '/fixture/reviews' };
const repository = { id: 'rv-repo', name: 'Review repository', folders: [folder] };
const project = {
  id: 'rv-project', name: 'Review project', goal: 'Review the work.', leadAgentId: 'rv-lead',
  repositoryId: repository.id, folderId: folder.id, runnerId: machine.id,
};
const root = `/p/${project.id}`;
const agentBase = { projectId: project.id, runnerId: machine.id, threadRevision: 1n };
const lead = { ...agentBase, harness: 'claude', id: project.leadAgentId, name: 'Project lead', role: AgentRole.PROJECT_LEAD, state: AgentState.IDLE };
const reviewerOne = { ...agentBase, harness: 'claude', id: 'rv-reviewer-1', name: 'Reviewer 1', role: AgentRole.REVIEWER, state: AgentState.IDLE, startedByAgentId: lead.id };
const reviewerTwo = { ...agentBase, harness: 'codex', id: 'rv-reviewer-2', name: 'Reviewer 2', role: AgentRole.REVIEWER, state: AgentState.IDLE, startedByAgentId: lead.id };

const workflow: MessageInitShape<typeof WorkflowSchema> = {
  version: 1, name: 'Build loop',
  phases: [
    { id: 'define', name: '1 Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, first: true },
    { id: 'design', name: '2 Design and teams', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED },
    { id: 'plan', name: '3 Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, first: true },
    { id: 'build', name: '4 Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
    { id: 'review', name: '6 Review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'handover', name: '7 Hand over', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
  ],
  moves: [
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'review', toPhaseId: 'handover', by: MoveActor.LEAD, gate: 'review_closed', label: 'Review closed' },
  ],
  settings: { planReview: true, agentReview: true, stuckPoints: 12, stuckSharePercent: 30, stuckRounds: 3, fullRounds: 3, approvalFromRound: 5 },
};

const stage: MessageInitShape<typeof ProjectStageSchema> = {
  id: project.id, phaseId: 'design', phaseEnteredAt: at(5 * hour),
  endResult: {
    goal: project.goal, revision: 3, agreed: true, agreedRevision: 3,
    statements: [
      { number: 1, text: 'A rule is stored per project.' },
      { number: 2, text: 'A rule matches by exact command text.' },
      { number: 3, text: 'A rule can be withdrawn.' },
    ],
  },
};

type SprintInit = MessageInitShape<typeof SprintSchema>;
const planning: SprintInit = {
  id: 'rv-sprint-3', projectId: project.id, number: 3, label: '3', name: 'Rule storage', goal: 'Store the rules.',
  phaseId: 'plan', lane: SprintLane.PLANNED, priority: SprintPriority.NORMAL, rank: 1n, statements: [1, 2],
  createdAt: at(4 * hour), phaseEnteredAt: at(4 * hour),
};
const reviewing: SprintInit = {
  id: 'rv-sprint-4', projectId: project.id, number: 4, label: '4', name: 'Rule matching', goal: 'Match the rules.',
  phaseId: 'review', lane: SprintLane.REVIEW, priority: SprintPriority.HIGH, rank: 2n, statements: [2, 3],
  createdAt: at(3 * hour), phaseEnteredAt: at(hour),
};

type TaskInit = MessageInitShape<typeof TaskSchema>;
const reviewTask = (id: string, number: number, sprint: SprintInit, seriesId: string, round: number, holder: { id: string; harness: string }, review: Pick<TaskInit, 'verdict' | 'grade' | 'flags'>): TaskInit => ({
  id, projectId: project.id, sprintId: sprint.id!, number, label: `${sprint.label}.${number}`, title: `Review round ${round}`,
  kind: TaskKind.REVIEW, complexity: WorkerComplexity.MEDIUM, state: TaskState.DONE,
  holderAgentId: holder.id, holderVendor: holder.harness === 'codex' ? 'OpenAI' : 'Anthropic', seriesId, round, ...review,
});
const planSeries = 'rv-series-plan';
const productSeries = 'rv-series-product';
const tasks: TaskInit[] = [
  reviewTask('rv-t1', 1, planning, planSeries, 1, reviewerOne, { verdict: ReviewVerdict.CHANGES, grade: 7 }),
  reviewTask('rv-t2', 2, planning, planSeries, 1, reviewerTwo, { verdict: ReviewVerdict.CHANGES, grade: 8 }),
  reviewTask('rv-t3', 3, planning, planSeries, 2, reviewerOne, { verdict: ReviewVerdict.CHANGES, grade: 7 }),
  reviewTask('rv-t4', 4, planning, planSeries, 2, reviewerTwo, { verdict: ReviewVerdict.PASS, grade: 9 }),
  reviewTask('rv-t5', 5, planning, planSeries, 3, reviewerOne, { verdict: ReviewVerdict.CHANGES, grade: 6, flags: [LedgerFlag.UNVERIFIED_CLAIM] }),
  reviewTask('rv-t6', 6, planning, planSeries, 3, reviewerTwo, { verdict: ReviewVerdict.PASS, grade: 8 }),
  reviewTask('rv-t7', 1, reviewing, productSeries, 4, reviewerTwo, { verdict: ReviewVerdict.CHANGES, grade: 5, flags: [LedgerFlag.SCOPE_CREEP, LedgerFlag.STUB] }),
];

type SeriesInit = MessageInitShape<typeof ReviewSeriesSchema>;
const finding = (id: string, taskId: string, statement: string, settled: FindingSeverity, text: string, extra: { riskScore?: number; repeats?: string } = {}) => ({
  id, reviewTaskId: taskId, settled, ...(extra.repeats && { repeatsFindingId: extra.repeats }),
  finding: { statement, text, ...(extra.riskScore === undefined ? { severity: settled } : { riskScore: extra.riskScore }) },
});
const stuckE2 = { statement: 'E2', text: 'A rule matches by exact command text.', round: 3, reason: '12 points, 92% of round 3' };
const stuckPlan = {
  id: planSeries, projectId: project.id, sprintId: planning.id!, kind: ReviewSeriesKind.PLAN, state: ReviewSeriesState.STUCK,
  rounds: [
    {
      number: 1, mode: ReviewRoundMode.FULL, openedAt: at(4 * hour), closedAt: at(3.5 * hour),
      findings: [
        finding('rv-f1', 'rv-t1', 'E2', FindingSeverity.MAJOR, 'Exact text misses a command with other spacing.'),
        finding('rv-f2', 'rv-t2', 'E1', FindingSeverity.MINOR, 'The plan does not name the table.'),
        finding('rv-f3', 'rv-t2', 'E2', FindingSeverity.MAJOR, 'Spacing changes the match.', { repeats: 'rv-f1' }),
      ],
      scores: [{ statement: 'E2', points: 3, sharePercent: 75 }, { statement: 'E1', points: 1, sharePercent: 25 }],
    },
    {
      number: 2, mode: ReviewRoundMode.FULL, openedAt: at(3 * hour), closedAt: at(2.5 * hour),
      findings: [
        finding('rv-f4', 'rv-t3', 'E2', FindingSeverity.MAJOR, 'Quoted arguments still differ.'),
        finding('rv-f5', 'rv-t4', 'E3', FindingSeverity.MINOR, 'Withdrawing has no step.'),
      ],
      scores: [{ statement: 'E2', points: 3, sharePercent: 75 }, { statement: 'E3', points: 1, sharePercent: 25 }],
    },
    {
      number: 3, mode: ReviewRoundMode.FULL, openedAt: at(2 * hour), closedAt: at(90 * minute),
      findings: [
        finding('rv-f6', 'rv-t5', 'E2', FindingSeverity.BLOCKER, 'An exact match cannot be safe and useful at once.'),
        finding('rv-f7', 'rv-t6', 'E2', FindingSeverity.MAJOR, 'Environment variables break the match.'),
        finding('rv-f8', 'rv-t6', 'E1', FindingSeverity.MINOR, 'The table has no index.'),
      ],
      scores: [{ statement: 'E2', points: 12, sharePercent: 92, stuck: true }, { statement: 'E1', points: 1, sharePercent: 8 }],
    },
  ],
  stuck: [stuckE2],
} satisfies SeriesInit;
const closedRound = (number: number, findings: ReturnType<typeof finding>[], mode = ReviewRoundMode.FULL) => ({
  number, mode, openedAt: at((6 - number) * 10 * minute), closedAt: at((5.5 - number) * 10 * minute), findings,
  scores: findings.filter((f) => !f.repeatsFindingId).map((f) => ({ statement: f.finding.statement, points: f.settled === FindingSeverity.BLOCKER ? 9 : f.settled === FindingSeverity.MAJOR ? 3 : 1, sharePercent: 100 })),
});
const waitingProduct = {
  id: productSeries, projectId: project.id, sprintId: reviewing.id!, kind: ReviewSeriesKind.PRODUCT, state: ReviewSeriesState.WAITING_FOR_APPROVAL,
  rounds: [
    closedRound(1, [finding('rv-p1', 'rv-t7', 'E3', FindingSeverity.MAJOR, 'Withdrawing leaves the rule cached.', { riskScore: 200 })]),
    closedRound(2, [finding('rv-p2', 'rv-t7', 'E3', FindingSeverity.MAJOR, 'The cache keeps it for a minute.', { riskScore: 180 })]),
    closedRound(3, [finding('rv-p3', 'rv-t7', 'E2', FindingSeverity.MAJOR, 'A tab still breaks the match.', { riskScore: 160 })]),
    closedRound(4, [finding('rv-p4', 'rv-t7', 'E2', FindingSeverity.BLOCKER, 'A command with a pipe runs unasked.', { riskScore: 420 })], ReviewRoundMode.BLOCKERS_AND_MAJORS),
  ],
} satisfies SeriesInit;

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

async function peer(pageOrigin: string, importing: boolean) {
  const { stages, sprints, tasks: taskWatch, reviews } = planningWatches();
  const decide = controlledAgentUnary(WorkService.method.decideStatement);
  const approve = controlledAgentUnary(WorkService.method.approveReviewRound);
  const thread = controlledAgentWatch(AgentService.method.watchThread);
  // The page holds several watches, so the fixture speaks HTTP/2 as the stack does.
  const server = await serveAgentServer({
    pageOrigin, tls: true,
    routes(router) {
      router.rpc(SessionService.method.getServer, () => ({
        product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true, services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName],
      }));
      router.rpc(RunnerService.method.watchRunners, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { runners: [machine] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchRepositories, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { repositories: [repository] } } };
        await untilAborted(signal);
      });
      router.rpc(ProjectService.method.watchProjects, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { projects: [importing ? { ...project, kind: ProjectKind.IMPORT, importRequestId: 'import-1' } : project] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
        yield { change: { case: 'all', value: { agents: [lead, reviewerOne, reviewerTwo] } } };
        await untilAborted(signal);
      });
      router.rpc(AgentService.method.watchHarnessChoices, async function* () {
        yield { change: { case: 'all', value: { choices: [] } } };
      });
      router.rpc(WorkService.method.getWorkflow, () => ({ workflow }));
      for (const endpoint of [stages, sprints, taskWatch, reviews, decide, approve, thread]) endpoint.register(router);
    },
  });
  return { origin: server.origin, close: server.stop, stages, sprints, tasks: taskWatch, reviews, decide, approve };
}

type Rig = Awaited<ReturnType<typeof peer>> & { site: string };
const reviewTest = test.extend<{ rig: Rig; importing: boolean }>({
  importing: [false, { option: true }],
  rig: async ({ page, website, importing }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = await peer(web.origin, importing);
      try {
        const allowed = new Set([web.origin, server.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), server.origin);
        await use({ ...server, site: web.origin });
      } finally {
        await server.close();
      }
    } finally {
      await web.stop();
    }
  },
});
reviewTest.use({ ignoreHTTPSErrors: true });

/** Answers the watches of a project's Status: its stage, its sprints, its tasks and its review series. */
async function answer(rig: Rig, series: SeriesInit[]) {
  await expect.poll(() => rig.reviews.attempts.length).toBeGreaterThan(0);
  expect(rig.reviews.calls.every((body) => body.projectId === project.id)).toBe(true);
  rig.reviews.start(series);
  await expect.poll(() => rig.stages.attempts.length).toBeGreaterThan(0);
  rig.stages.start([stage]);
  await expect.poll(() => rig.sprints.attempts.length).toBeGreaterThan(0);
  rig.sprints.start([planning, reviewing]);
  await expect.poll(() => rig.tasks.attempts.length).toBeGreaterThan(0);
  rig.tasks.start(tasks);
}

const open = async (page: Page, rig: Rig, path: string) => page.goto(`${rig.site}/#${root}/${path}`);
const bell = (page: Page) => page.locator('.topbar button.bell');

reviewTest('the Reviews view shows each series with its rounds, the points of each statement, the reviewers and the findings', async ({ page, rig }) => {
  await open(page, rig, 'status/review');
  await answer(rig, [waitingProduct, stuckPlan]);
  const view = page.locator('.wf');

  const nav = page.getByRole('navigation', { name: 'Status views', ...exact });
  await expect(nav.getByRole('link', { name: /^Reviews/ })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: /^Status/ })).toHaveAttribute('aria-current', 'page');

  // The series of the project, in the order of their sprints. The first is shown.
  const picker = view.getByRole('group', { name: 'Review series', ...exact });
  await expect(picker.getByRole('button')).toHaveText(['Sprint 3 · Plan review', 'Sprint 4 · Product review']);
  await expect(picker.getByRole('button', { name: 'Sprint 3 · Plan review', ...exact })).toHaveAttribute('aria-pressed', 'true');
  await expect(view.getByRole('heading', { name: 'Plan review of sprint 3 Rule storage', ...exact })).toBeVisible();
  await expect(view.locator('.wf-rvhead .badge')).toHaveText('Stuck');

  // The points of each statement in each round, with the stuck one marked.
  const points = view.getByRole('table', { name: 'Points of each statement', ...exact });
  await expect(points.getByRole('columnheader')).toHaveText(['Statement', 'Round 1', 'Round 2', 'Round 3']);
  await expect(points.getByRole('row').filter({ hasText: 'E2' }).getByRole('cell')).toHaveText(['E2', '3', '3', /^12\s*Stuck$/]);
  await expect(points.getByRole('row').filter({ hasText: 'E1' }).getByRole('cell')).toHaveText(['E1', '1', '—', '1']);

  // The last round is selected. Its reviewers show their verdict, grade and flags.
  const rounds = view.getByRole('tablist', { name: 'Review rounds', ...exact });
  await expect(rounds.getByRole('tab')).toHaveCount(3);
  await expect(rounds.getByRole('tab', { name: /^Round 3/ })).toHaveAttribute('aria-selected', 'true');
  const reviewers = view.getByRole('table', { name: 'Reviewers of round 3', ...exact });
  const first = reviewers.getByRole('row').filter({ hasText: 'Reviewer 1' });
  await expect(first).toContainText('3.5');
  await expect(first).toContainText('Changes');
  await expect(first).toContainText('6 / 10');
  await expect(first).toContainText('Unverified claim');
  const second = reviewers.getByRole('row').filter({ hasText: 'Reviewer 2' });
  await expect(second).toContainText('Pass');
  await expect(second).toContainText('8 / 10');

  // The findings of the round, with their points, their statements and their outcomes.
  const findings = view.getByRole('table', { name: 'Findings of round 3', ...exact });
  const blocker = findings.getByRole('row').filter({ hasText: 'An exact match cannot be safe and useful at once.' });
  await expect(blocker).toContainText('Blocker');
  await expect(blocker).toContainText('9');
  await expect(blocker).toContainText('Stuck');
  await expect(blocker.getByRole('link', { name: 'E2', ...exact })).toHaveAttribute('href', `#${root}/end-result`);

  // An earlier round: a finding that repeats another counts no points.
  await rounds.getByRole('tab', { name: /^Round 1/ }).click();
  await expect(page).toHaveURL(/round=1/);
  const roundOne = view.getByRole('table', { name: 'Findings of round 1', ...exact });
  const repeat = roundOne.getByRole('row').filter({ hasText: 'Spacing changes the match.' });
  await expect(repeat).toContainText('Repeats');
  await expect(repeat.getByRole('cell').nth(1)).toHaveText('—');
  await expect(roundOne.getByRole('row').filter({ hasText: 'Exact text misses' })).toContainText('Counted');

  // The product review of sprint 4: a risk score, the mode of a late round, and the round that waits.
  await picker.getByRole('button', { name: 'Sprint 4 · Product review', ...exact }).click();
  await expect(page).toHaveURL(/series=rv-series-product/);
  await expect(view.locator('.wf-rvhead .badge')).toHaveText('Waits for your approval');
  await expect(rounds.getByRole('tab', { name: /^Round 4/ })).toContainText('Blockers and majors');
  const late = view.getByRole('table', { name: 'Findings of round 4', ...exact });
  await expect(late.getByRole('row').filter({ hasText: 'A command with a pipe runs unasked.' })).toContainText('Risk 420');
  const flagged = view.getByRole('table', { name: 'Reviewers of round 4', ...exact }).getByRole('row').filter({ hasText: 'Reviewer 2' });
  await expect(flagged).toContainText('Scope creep, Stub');
  await expect(view.getByRole('region', { name: 'Round 5 of the product review of sprint 4', ...exact })).toBeVisible();
});

reviewTest('plan rounds show measured sizes, group reports by end result and keep product review separate', async ({ page, rig }) => {
  await open(page, rig, 'status/review');
  const plan = {
    ...stuckPlan, state: ReviewSeriesState.WAITING_FOR_APPROVAL, stuck: [],
    rounds: [
      { ...stuckPlan.rounds![0], planBytes: 100 },
      { ...closedRound(2, [
        finding('rv-f4', 'rv-t3', 'E2', FindingSeverity.BLOCKER, 'Quoted arguments still differ.'),
        finding('rv-f5', 'rv-t4', 'P1', FindingSeverity.MAJOR, 'The plan omits an example.'),
      ], ReviewRoundMode.BLOCKERS_ONLY),
        planBytes: 201, planGrowthWarning: true },
    ],
  };
  await answer(rig, [plan, waitingProduct]);
  const view = page.locator('.wf');
  const rounds = view.getByRole('tablist', { name: 'Review rounds', ...exact });
  await expect(view.locator('.wf-rvhead')).toContainText('Round 2 · Blockers only');
  await expect(rounds.getByRole('tab').first()).toContainText('Plan · 100 bytes');
  await expect(rounds.getByRole('tab').last()).toContainText('Plan · 201 bytes');
  await expect(rounds.getByRole('tab').last()).toContainText('More than doubled');
  const approval = view.getByRole('region', { name: 'Round 3 of the plan review of sprint 3', ...exact });
  await expect(approval).toContainText('1 blocker open after round 2');
  await expect(approval).not.toContainText('major');
  await expect(approval).toContainText('The plan in round 2 is more than twice the size of the first nonempty inline plan.');
  const groups = view.getByRole('region', { name: 'Plan findings by end result', ...exact });
  await expect(groups.locator('summary')).toHaveText(['E2 · 3 findings']);
  await groups.locator('summary').click();
  await expect(groups.getByRole('listitem')).toHaveText([/Round 1.*Exact text misses/, /Round 1.*Repeats another finding.*Spacing changes/, /Round 2.*Quoted arguments/]);
  await groups.getByRole('button', { name: 'Round 1', ...exact }).first().click();
  await expect(rounds.getByRole('tab').first()).toHaveAttribute('aria-selected', 'true');
  const opened = rig.reviews.attempts.length;
  for (const attempt of rig.reviews.attempts) attempt.send('end');
  await expect.poll(() => rig.reviews.attempts.length).toBeGreaterThan(opened);
  expect(rig.reviews.calls.at(-1)!.projectId).toBe(project.id);
  await expect(rounds.getByRole('tab').last()).toContainText('Plan · 201 bytes');
  rig.reviews.save({ ...plan, rounds: [plan.rounds[0]!, { ...plan.rounds[1], planBytes: undefined, planGrowthWarning: false }] });
  await expect(rounds.getByRole('tab').last()).toContainText('Plan size unknown');
  await expect(approval).not.toContainText('more than twice');
  await view.getByRole('button', { name: 'Sprint 4 · Product review', ...exact }).click();
  await expect(rounds.getByRole('tab').last()).toContainText('Blockers and majors');
  await expect(groups).toHaveCount(0);
  await expect(rounds).not.toContainText('Plan');
});

reviewTest('a stuck statement shows on the bell and the Overview, and the owner changes it', async ({ page, rig }) => {
  await open(page, rig, 'status');
  await answer(rig, [stuckPlan]);

  // The bell holds one entry for the stuck round, with the statement and its points.
  await expect(bell(page)).toHaveAccessibleName(/1 stuck review/);
  await bell(page).click();
  const entry = page.getByRole('menuitem', { name: /E2 stuck in the plan review of sprint 3/ });
  await expect(entry).toContainText('12 points');
  await entry.click();
  await expect(page).toHaveURL(new RegExp(`#${root}/status$`));

  // The stuck card on the Overview: the statement, its text, its points and the three choices.
  const card = page.getByRole('region', { name: 'Stuck in the plan review of sprint 3', ...exact });
  await expect(card).toContainText('A rule matches by exact command text.');
  await expect(card).toContainText('12 points');
  await expect(card).toContainText('92%');
  await expect(card.getByRole('button', { name: 'Keep E2', ...exact })).toBeVisible();
  await expect(card.getByRole('button', { name: 'Drop E2', ...exact })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Status views', ...exact }).getByRole('link', { name: /^Reviews/ })).toContainText('Stuck');

  // A change carries the new text and the note.
  await card.getByRole('button', { name: 'Change E2', ...exact }).click();
  const text = card.getByRole('textbox', { name: 'New text of E2', ...exact });
  await expect(text).toHaveValue('A rule matches by exact command text.');
  await text.fill('A rule matches by a command pattern.');
  await card.getByRole('textbox', { name: 'Note about E2', ...exact }).fill('Patterns are safer.');
  expect(rig.decide.calls).toHaveLength(0);
  await card.getByRole('button', { name: 'Save E2', ...exact }).click();
  await expect.poll(() => rig.decide.calls.map(({ body }) => [body.seriesId, body.statement, body.decision, body.text, body.note])).toEqual([
    [planSeries, 'E2', StatementDecision.CHANGE, 'A rule matches by a command pattern.', 'Patterns are safer.'],
  ]);
  expect(rig.decide.calls[0]!.requestKey).toBeTruthy();
  const decided: SeriesInit = {
    ...stuckPlan, state: ReviewSeriesState.OPEN,
    stuck: [{ ...stuckE2, decision: StatementDecision.CHANGE, newText: 'A rule matches by a command pattern.', note: 'Patterns are safer.', decidedAt: at(0) }],
  };
  rig.decide.calls[0]!.reply({ series: rig.reviews.remember(decided) });

  // The decided statement leaves the Overview and the bell.
  await expect(card).toHaveCount(0);
  await expect(bell(page)).not.toHaveAccessibleName(/stuck/);
});

reviewTest('a late round waits for the owner, who approves it or stops the review', async ({ page, rig }) => {
  await open(page, rig, 'status');
  await answer(rig, [waitingProduct]);

  await expect(bell(page)).toHaveAccessibleName(/1 round waits for you/);
  await bell(page).click();
  await expect(page.getByRole('menuitem', { name: /Round 5 of the product review of sprint 4 waits for you/ })).toBeVisible();
  await page.keyboard.press('Escape');

  // The owner approves round 5.
  const card = page.getByRole('region', { name: 'Round 5 of the product review of sprint 4', ...exact });
  await expect(card).toContainText('1 blocker open after round 4');
  await card.getByRole('button', { name: 'Approve round 5', ...exact }).click();
  await expect.poll(() => rig.approve.calls.map(({ body }) => [body.seriesId, body.round, body.approve])).toEqual([[productSeries, 5, true]]);
  expect(rig.approve.calls[0]!.requestKey).toBeTruthy();
  const approved = { ...waitingProduct, state: ReviewSeriesState.OPEN, rounds: [...waitingProduct.rounds!, { number: 5, mode: ReviewRoundMode.BLOCKERS_AND_MAJORS, approvedByOwner: true, openedAt: at(0) }] };
  rig.approve.calls[0]!.reply({ series: rig.reviews.remember(approved) });
  await expect(card).toHaveCount(0);

  // Round 5 closes with a blocker open, so round 6 waits. The owner stops reviewing and goes on.
  const fifth = { ...approved.rounds.at(-1)!, closedAt: at(0), findings: [finding('rv-p5', 'rv-t7', 'E2', FindingSeverity.BLOCKER, 'A pipe still runs.', { riskScore: 410 })] };
  rig.reviews.save({ ...approved, state: ReviewSeriesState.WAITING_FOR_APPROVAL, rounds: [...waitingProduct.rounds!, fifth] });
  const sixth = page.getByRole('region', { name: 'Round 6 of the product review of sprint 4', ...exact });
  await sixth.getByRole('textbox', { name: 'Note to the lead', ...exact }).fill('Ship it; the pipe is a later sprint.');
  await sixth.getByRole('button', { name: 'Stop reviewing and go on', ...exact }).click();
  await expect.poll(() => rig.approve.calls.map(({ body }) => [body.round, body.approve, body.note])).toEqual([
    [5, true, ''], [6, false, 'Ship it; the pipe is a later sprint.'],
  ]);
  rig.approve.calls[1]!.reply({ series: rig.reviews.remember({ ...approved, state: ReviewSeriesState.ACCEPTED }) });
  await expect(sixth).toHaveCount(0);
  await expect(bell(page)).not.toHaveAccessibleName(/waits for you/);
});

reviewTest.describe('Import verification', () => {
  reviewTest.use({ importing: true });
  reviewTest('keeps a minor finding on the graph without asking for a repair', async ({ page, rig }) => {
    await open(page, rig, 'status/review');
    const note = finding('rv-note', 'rv-t7', 'E4', FindingSeverity.MINOR, 'The dialog opened despite the focus diagnostic.', { riskScore: 25 });
    await answer(rig, [{ ...waitingProduct, state: ReviewSeriesState.CLEAN, rounds: [closedRound(1, [note])] }]);
    const view = page.locator('.wf');
    await expect(view.locator('.wf-rvhead h2')).toContainText('Review of deliverable 4');
    await expect(view.locator('.wf-rvhead .badge')).toHaveText('Passed with notes');
    await expect(view.locator('.wf-round .wf-col')).toHaveText('1');
    await expect(view.getByText('Recorded · no repair required')).toBeVisible();
    await expect(view.getByText('The dialog opened despite the focus diagnostic.')).toBeVisible();
  });
});
