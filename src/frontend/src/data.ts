import { agentsOfProject } from './worker-history';
import { t as tx } from './texts';
// The mock's sample data and the functions that read it.
// The data is plain objects. It is a design aid, not a contract for the engine.
// Agents have no personal names: an agent is known by its role and its team.
import { createSampleIdentifiers, sampleProjects, sampleRepositories } from '@lgtm/mock-server/identifiers';
import { composerDrafts } from './drafts';
import { MIN, HOUR, DAY, persist, FRAMED, live, store, parseRoute } from './lib';
import { clampTerminalSize, fontDefaults, normalizeTerminalFontName } from './font-preferences';
import type {
  Agent, Channel, Epic, Harness, Id, Machine, Post, Prefs, Project, Repo, Request, Route, Settings, Sprint, State, Status, Subscription, Task, Team, ThreadItem, ToolLine,
} from './types';

/** The share of an agent's context window from which every place that shows it turns amber (issue 1551). */
export const CONTEXT_WARN_PERCENT = 80;
/** The share of an account's limit from which every usage meter turns amber. The server's warning uses the same share. */
export const USAGE_WARN_PERCENT = 90;

const T = Date.now();
const at = (msAgo: number) => T - msAgo;

// ---- vocabulary ------------------------------------------------------------
export const usableSubscription = (account: Subscription | null | undefined): boolean => !!account && (account.signInKnown === false || account.signedIn === true);
export const STAGES = ['Define', 'Design', 'Plan', 'Build', 'Review', 'Hand over'];
export const PHASES = [
  { id: 'define', n: 1, name: tx('data.phases.name_define'), stage: null, what: tx('data.phases.what_say_what_to_change_the_end_result_page') },
  { id: 'design', n: 2, name: tx('data.phases.name_design_and_teams'), stage: 'Design', what: tx('data.phases.what_mockups_are_made_if_screens_change_the_code') },
  { id: 'plan', n: 3, name: tx('data.phases.name_plan'), stage: 'Plan', what: tx('data.phases.what_each_team_writes_its_plan_reviewers_score_it') },
  { id: 'build', n: 4, name: tx('data.phases.name_build'), stage: 'Build', what: tx('data.phases.what_tests_come_first_and_must_fail_builders_write') },
  { id: 'verify', n: 5, name: tx('data.phases.name_verify'), stage: 'Build', what: tx('data.phases.what_install_smoke_test_full_suite_and_user_flows') },
  { id: 'review', n: 6, name: tx('data.phases.name_review'), stage: 'Review', what: tx('data.phases.what_the_change_is_reviewed_against_the_end_result') },
  { id: 'handover', n: 7, name: tx('data.phases.name_hand_over'), stage: 'Hand over', what: tx('data.phases.what_the_work_is_merged_you_try_the_product') },
  { id: 'running', n: 8, name: tx('data.phases.name_keep_running'), stage: null, what: tx('data.phases.what_a_nightly_full_run_failures_are_explained_and') },
];
export const COLUMNS = ['Backlog', 'Planned', 'In progress', 'Review', 'Done'];
export const PRIORITIES = ['Urgent', 'High', 'Medium', 'Low'];
const STAGE_WORDS: Readonly<Record<string, string>> = {
  Define: tx('data.stages.define'), Design: tx('data.stages.design'), Plan: tx('data.stages.plan'),
  Build: tx('data.stages.build'), Review: tx('data.stages.review'), 'Hand over': tx('data.stages.hand_over'),
};
const LANE_WORDS: Readonly<Record<string, string>> = {
  Backlog: tx('data.sprint_lanes.backlog'), Planned: tx('data.sprint_lanes.planned'), 'In progress': tx('data.sprint_lanes.in_progress'),
  Review: tx('data.sprint_lanes.review'), Done: tx('data.sprint_lanes.done'),
};
const PRIORITY_WORDS: Readonly<Record<string, string>> = {
  Urgent: tx('data.priority.urgent'), High: tx('data.priority.high'), Medium: tx('data.priority.medium'), Low: tx('data.priority.low'),
};
export const stageWord = (stage: string): string => Object.hasOwn(STAGE_WORDS, stage) ? STAGE_WORDS[stage]! : stage;
export const laneWord = (lane: string): string => Object.hasOwn(LANE_WORDS, lane) ? LANE_WORDS[lane]! : lane;
export const priorityWord = (priority: string): string => Object.hasOwn(PRIORITY_WORDS, priority) ? PRIORITY_WORDS[priority]! : priority;
export const ROLES: Record<string, { label: string; icon: string }> = {
  'chat': { label: tx('chats.role'), icon: 'message-square' },
  'repository-agent': { label: tx('data.roles.label_repository_agent'), icon: 'network' },
  'project-lead': { label: tx('data.roles.label_project_lead'), icon: 'crown' },
  'team-lead': { label: tx('data.roles.label_team_lead'), icon: 'flag' },
  explorer: { label: tx('data.roles.label_explorer'), icon: 'search' },
  builder: { label: tx('data.roles.label_builder'), icon: 'hammer' },
  reviewer: { label: tx('data.roles.label_reviewer'), icon: 'eye' },
  tester: { label: tx('data.roles.label_test_runner'), icon: 'test-tube-diagonal' },
  'test-writer': { label: tx('data.roles.label_test_writer'), icon: 'list-checks' },
  designer: { label: tx('data.roles.label_designer'), icon: 'pencil-ruler' },
  planner: { label: tx('data.roles.label_planner'), icon: 'route' },
};
export const TASK_STATES: Record<string, string> = { queue: tx('data.task_state.queued'), active: tx('data.task_state.active'), review: tx('data.task_state.in_review'), blocked: tx('data.task_state.blocked'), done: tx('data.task_state.done') };
export const KIND_LABEL: Record<string, string> = { question: tx('data.request_kind.question'), approval: tx('data.request_kind.approval'), merge: tx('data.request_kind.merge'), failed: tx('data.request_kind.errored_start') };
export const HARNESS_ORDER: readonly string[] = ['claude', 'codex', 'antigravity', 'cursor'];

function createHarnessCatalog(): Record<string, Harness> {
  return {
    claude: { name: 'Claude Code', models: ['Fable 5.2', 'Opus 5.5', 'Sonnet 5.5', 'Haiku 5.5'], efforts: ['Low', 'Medium', 'High', 'Max'], noEffort: ['Haiku 5.5'], runMode: 'ACP' },
    codex: { name: 'Codex', models: ['GPT-6.1 Sol', 'GPT-6 Luna'], efforts: ['Low', 'Medium', 'High'], noEffort: [], runMode: 'ACP', levels: [1, 3, 4, 5] },
    antigravity: { name: 'Antigravity CLI', models: ['Gemini 4 Hydrogen'], efforts: ['Low', 'Medium', 'High', 'Extra high'], noEffort: [], runMode: 'ACP' },
    cursor: { name: 'Cursor', models: [], efforts: [], noEffort: [], runMode: 'ACP' },
  };
}

// Existing screen and engine readers use the catalog of the mounted workspace.
export let HARNESSES = createHarnessCatalog();
export function selectHarnessCatalog(state: State): void { HARNESSES = state.harnessCatalog; }
export const PERMISSION_MODES = ['Read only', 'Ask before every change', 'Edit files without asking', 'Automatic review', 'Full access'];

/**
 * The names of the levels that a harness's description offers, in the order of PERMISSION_MODES. The client's profile of
 * the harness is their one source, which the description carries (issue 272). Without a description every level shows,
 * and the server or the client refuses a level that the harness does not offer.
 */
export function permissionModesOf(levels: readonly number[] | undefined): string[] {
  return levels?.length ? PERMISSION_MODES.filter((_, index) => levels.includes(index + 1)) : PERMISSION_MODES;
}

/**
 * The level that a start form selects for a harness: the chosen level when the harness offers it, and otherwise the form's
 * default level, or the next lower level that the harness offers, so that no change of harness or machine keeps a level that
 * the picker does not show and no level is above the one asked for (second review m1). Without known levels the chosen level
 * stays.
 */
export function offeredLevel<Level extends number>(levels: readonly number[] | undefined, chosen: Level, fallback: Level): Level {
  if (!levels?.length || levels.includes(chosen)) return chosen;
  for (let level = fallback; level >= 1; level--) if (levels.includes(level)) return level as Level;
  return levels[0] as Level;
}

// ---- seed ------------------------------------------------------------------
function agent(id: Id, project: Id, team: Id | null, role: string, name: string, o: Partial<Agent> = {}): Agent {
  return {
    id, project, team, role, name,
    harness: 'claude', subscription: 'sub-max', model: 'Sonnet 5.5', effort: 'Medium', permission: 'Edit files without asking',
    state: 'working', activity: '', task: null, context: 30, turns: 40, tokens: 1.2, workState: 'working', stalled: false,
    startedAt: at(3 * HOUR), ...o,
  };
}

/** The slices that the screens' own seed functions add after seed(). */
export type SeededSlices = 'ui' | 'define' | 'worktrees' | 'gitUi' | 'terminal' | 'mocks' | 'design' | 'boardRead' | 'workflow' | 'notifications' | 'usage';
export let sampleIdentifiers = createSampleIdentifiers();
export function seed(): Omit<State, SeededSlices> {
  sampleIdentifiers = createSampleIdentifiers();
  // The machines are read from the server. See src/server/sync.ts.
  const machines: Machine[] = [];
  const subscriptions: Subscription[] = [
    { id: 'sub-max', harness: 'claude', name: 'Max', machine: 'studio', enabled: true, signedIn: true, useForNew: true, usage: { pct: 41, resetsAt: T + 3 * DAY }, weekly: 41 },
    { id: 'sub-team', harness: 'claude', name: 'Team', machine: 'buildbox', enabled: true, signedIn: true, useForNew: true, usage: { pct: 92, resetsAt: T + 5 * HOUR }, weekly: 92 },
    { id: 'sub-codex', harness: 'codex', name: 'Pro', machine: 'studio', enabled: true, signedIn: true, useForNew: true, usage: { pct: 18, resetsAt: T + 6 * DAY }, weekly: 18 },
    { id: 'sub-codex-work', harness: 'codex', name: 'Work', machine: 'buildbox', enabled: true, signedIn: false, useForNew: false, usage: null },
  ];
  const repos: Repo[] = [
    { id: sampleRepositories['lgtm'].id, name: sampleRepositories['lgtm'].name, prefix: sampleRepositories['lgtm'].letters, main: sampleRepositories['lgtm'].mainBranch, remote: 'github.com/mayaokafor/lgtm-studio', folders: { studio: '~/studio-test/lgtm-studio', buildbox: '~/Work/lgtm-studio' }, design: true, agent: 'lgtm-repo',
      plan: [
        { id: 'g1', title: 'A navigation that every other screen links into', state: 'done', project: 'console', note: 'Merged as v0.4.0' },
        { id: 'g2', title: 'Steer a project through its lead', state: 'project', project: 'console' },
        { id: 'g3', title: 'Say "always allow" once', state: 'project', project: 'rules' },
        { id: 'g4', title: 'Answer from a phone', state: 'project', project: 'phone' },
        { id: 'g5', title: 'Run agents on a second machine', state: 'open', note: 'Waits for the client package' },
        { id: 'g6', title: 'One usage ledger for every repository', state: 'open' },
      ],
      description: 'LGTM Studio runs teams of coding agents for one owner. A project lead plans the work, team leads split it, and builders, reviewers and test runners carry it out. The owner answers questions and approvals from a web page, and soon from a phone.', describedAt: at(2 * HOUR), describedBy: 'console-lead' },
    { id: sampleRepositories['atlas-docs'].id, name: sampleRepositories['atlas-docs'].name, prefix: sampleRepositories['atlas-docs'].letters, main: sampleRepositories['atlas-docs'].mainBranch, remote: 'github.com/acme/atlas-docs', folders: { studio: '~/studio-test/atlas-docs' }, agent: 'atlas-docs-repo',
      plan: [{ id: 'g1', title: 'Generate the reference from the OpenAPI file', state: 'project', project: 'apiref' }, { id: 'g2', title: 'Search across every page', state: 'open' }],
      description: 'The public documentation site for the Atlas API. The reference is generated from openapi.yaml at build time.', describedAt: at(DAY), describedBy: 'apiref-lead' },
    { id: sampleRepositories['billing-api'].id, name: sampleRepositories['billing-api'].name, prefix: sampleRepositories['billing-api'].letters, main: sampleRepositories['billing-api'].mainBranch, remote: 'github.com/acme/billing-api', folders: { buildbox: '~/Work/billing-api', studio: '~/studio-test/billing-api' }, agent: 'billing-api-repo',
      plan: [{ id: 'g1', title: 'Export invoices for accounting', state: 'project', project: 'exports' }],
      description: 'The billing service. It issues invoices, voids them, and exports them for accounting.', describedAt: at(2 * DAY), describedBy: 'exports-lead' },
  ];
  const projects: Project[] = [
    { id: sampleProjects.console.id, repo: sampleProjects.console.repositoryId, name: sampleProjects.console.name, prefix: sampleProjects.console.code, goal: 'A workspace where I steer a project through its lead and see what every team is doing.', stage: 'Build', phase: 'build', branch: 'feat/agent-console', folder: '~/studio-test/lgtm-studio/.worktrees/agent-console', machine: 'studio', lead: 'console-lead', shell: 'zsh', createdAt: at(4 * DAY), hasMocks: true, tests: 'on', agentReview: 'on' },
    { id: sampleProjects.rules.id, repo: sampleProjects.rules.repositoryId, name: sampleProjects.rules.name, prefix: sampleProjects.rules.code, goal: 'Let me say "always allow running the tests" once, and stop asking after that.', stage: 'Plan', phase: 'plan', branch: 'feat/standing-rules', folder: '~/studio-test/lgtm-studio/.worktrees/standing-rules', machine: 'studio', lead: 'rules-lead', shell: 'zsh', createdAt: at(1 * DAY + 3 * HOUR), hasMocks: false, tests: 'on', agentReview: 'on' },
    { id: sampleProjects.phone.id, repo: sampleProjects.phone.repositoryId, name: sampleProjects.phone.name, prefix: sampleProjects.phone.code, goal: 'Answer questions and approvals from my phone without opening the laptop.', stage: 'Design', phase: 'define', branch: 'feat/phone-companion', folder: '~/studio-test/lgtm-studio/.worktrees/phone-companion', machine: 'studio', lead: 'phone-lead', shell: 'zsh', createdAt: at(5 * HOUR), hasMocks: true, tests: 'on', agentReview: 'on' },
    { id: sampleProjects.apiref.id, repo: sampleProjects.apiref.repositoryId, name: sampleProjects.apiref.name, prefix: sampleProjects.apiref.code, goal: 'Generate the reference from the OpenAPI file and drop the hand-written pages.', stage: 'Hand over', phase: 'handover', branch: 'docs/api-reference', folder: '~/studio-test/atlas-docs/.worktrees/api-reference', machine: 'studio', lead: 'apiref-lead', shell: 'zsh', createdAt: at(6 * DAY), hasMocks: false, tests: 'on', agentReview: 'on' },
    { id: sampleProjects.exports.id, repo: sampleProjects.exports.repositoryId, name: sampleProjects.exports.name, prefix: sampleProjects.exports.code, goal: 'Export a month of invoices as CSV and as PDF, including voided ones.', stage: 'Build', phase: 'build', branch: 'feat/invoice-exports', folder: '~/Work/billing-api/.worktrees/invoice-exports', machine: 'buildbox', lead: 'exports-lead', shell: 'bash', createdAt: at(2 * DAY), hasMocks: false, tests: 'on', agentReview: 'off' },
    { id: sampleProjects.importbilling.id, repo: sampleProjects.importbilling.repositoryId, name: sampleProjects.importbilling.name, prefix: sampleProjects.importbilling.code, goal: 'Import the repository into LGTM Studio.', stage: 'Define', phase: 'define', branch: 'import/billing-api', folder: '~/Work/billing-api/.worktrees/import', machine: 'buildbox', lead: 'importbilling-lead', shell: 'bash', createdAt: at(25 * MIN), hasMocks: false, tests: 'on', agentReview: 'on', kind: 'import', importRequestId: 'import-billing', importSourceAgentId: 'billing-api-repo', importDeliverables: ['products', 'tests'],
      importDiscovery: [{ part: 'products', state: 'reported', workerId: 'importbilling-s1', detail: 'Found 2 products', jobId: '' }, { part: 'dependencies', state: 'working', workerId: 'importbilling-s2', detail: 'Reading lockfiles', jobId: '' }, { part: 'interface', state: 'pending', workerId: '', detail: '', jobId: '' }, { part: 'tests', state: 'failed', workerId: 'importbilling-s3', detail: 'The scout died before it reported', jobId: '' }, { part: 'architecture', state: 'working', workerId: '', detail: '', jobId: 'job-import-billing' }] },
    { id: sampleProjects.importatlas.id, repo: sampleProjects.importatlas.repositoryId, name: sampleProjects.importatlas.name, prefix: sampleProjects.importatlas.code, goal: 'Import the repository into LGTM Studio.', stage: 'Define', phase: 'define', branch: 'import/atlas-docs', folder: '~/studio-test/atlas-docs/.worktrees/import', machine: 'studio', lead: 'importatlas-lead', shell: 'zsh', createdAt: at(50 * MIN), hasMocks: false, tests: 'on', agentReview: 'on', kind: 'import', importRequestId: 'import-atlas', importSourceAgentId: 'atlas-docs-repo', importDeliverables: ['products', 'tests'],
      importDiscovery: [{ part: 'products', state: 'reported', workerId: 'importatlas-s1', detail: 'Found 3 products', jobId: '' }, { part: 'dependencies', state: 'reused', workerId: '', detail: 'Reused from the last import', jobId: '' }, { part: 'interface', state: 'reported', workerId: 'importatlas-s2', detail: 'Found 12 screens', jobId: '' }, { part: 'tests', state: 'partial', workerId: 'importatlas-s3', detail: 'Two runners found, one not certain', jobId: '' }, { part: 'architecture', state: 'mapped', workerId: '', detail: 'Mapped 640 files', jobId: 'job-import-atlas' }] },
    { id: sampleProjects.importlgtm.id, repo: sampleProjects.importlgtm.repositoryId, name: sampleProjects.importlgtm.name, prefix: sampleProjects.importlgtm.code, goal: 'Import the repository into LGTM Studio.', stage: 'Define', phase: 'define', branch: 'import/lgtm-studio', folder: '~/studio-test/lgtm-studio/.worktrees/import', machine: 'studio', lead: 'importlgtm-lead', shell: 'zsh', createdAt: at(2 * HOUR), hasMocks: true, tests: 'on', agentReview: 'on', kind: 'import', importRequestId: 'import-lgtm', importSourceAgentId: 'lgtm-repo', importDeliverables: ['products', 'tests', 'interface'],
      importDiscovery: [{ part: 'products', state: 'reported', workerId: 'importlgtm-s1', detail: 'Found 4 products', jobId: '' }, { part: 'dependencies', state: 'reported', workerId: 'importlgtm-s2', detail: 'Found 3 toolchains', jobId: '' }, { part: 'interface', state: 'reported', workerId: 'importlgtm-s3', detail: 'Found 31 screens', jobId: '' }, { part: 'tests', state: 'reported', workerId: 'importlgtm-s4', detail: 'Found 2 runners', jobId: '' }, { part: 'architecture', state: 'mapped', workerId: '', detail: 'Mapped 2,310 files', jobId: 'job-import-lgtm' }] },
    { id: sampleProjects.docsrefresh.id, repo: sampleProjects.docsrefresh.repositoryId, name: sampleProjects.docsrefresh.name, prefix: sampleProjects.docsrefresh.code, goal: 'Rewrite the getting-started guide.', stage: 'Hand over', phase: 'running', branch: 'docs/refresh', folder: '~/studio-test/atlas-docs/.worktrees/docs-refresh', machine: 'studio', lead: 'docsrefresh-lead', shell: 'zsh', createdAt: at(21 * DAY), archived: true, hasMocks: false, tests: 'on', agentReview: 'on' },
  ];
  const teams: Team[] = [
    { id: 'console-shell', project: 'console', stage: 'Build', area: 'Shell', branch: 'feat/agent-console/shell', needToKnow: false },
    { id: 'console-threads', project: 'console', stage: 'Build', area: 'Threads', branch: 'feat/agent-console/threads', needToKnow: true },
    { id: 'console-review', project: 'console', stage: 'Review', area: null, branch: 'feat/agent-console/review', needToKnow: false },
    { id: 'rules-plan', project: 'rules', stage: 'Plan', area: null, branch: 'feat/standing-rules/plan', needToKnow: false },
    { id: 'phone-design', project: 'phone', stage: 'Design', area: null, branch: 'feat/phone-companion/design', needToKnow: false },
    { id: 'apiref-review', project: 'apiref', stage: 'Review', area: null, branch: 'docs/api-reference/review', needToKnow: false },
    { id: 'exports-build', project: 'exports', stage: 'Build', area: null, branch: 'feat/invoice-exports/build', needToKnow: false },
  ];
  const agents: Agent[] = [
    // One agent for each repository. It works in the main checkout, and it belongs to no project.
    agent('lgtm-repo', MAIN + 'lgtm', null, 'repository-agent', 'Repository agent', { model: 'Opus 5.5', effort: 'High', state: 'idle', activity: '', context: 22, turns: 58, tokens: 2.6, workState: 'done', startedAt: at(6 * DAY) }),
    agent('atlas-docs-repo', MAIN + 'atlas-docs', null, 'repository-agent', 'Repository agent', { model: 'Opus 5.5', effort: 'Medium', state: 'idle', activity: '', context: 9, turns: 12, tokens: 0.4, workState: 'done', startedAt: at(9 * DAY) }),
    agent('billing-api-repo', MAIN + 'billing-api', null, 'repository-agent', 'Repository agent', { model: 'Opus 5.5', effort: 'Medium', subscription: 'sub-team', state: 'idle', activity: '', context: 11, turns: 15, tokens: 0.5, workState: 'done', startedAt: at(12 * DAY) }),
    agent('console-lead', 'console', null, 'project-lead', 'Project lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting on 3 requests', context: 34, turns: 212, tokens: 9.4, workState: 'waiting', startedAt: at(4 * DAY) }),
    agent('shell-lead', 'console', 'console-shell', 'team-lead', 'Build lead', { model: 'Opus 5.5', effort: 'Medium', state: 'waiting', activity: 'Waiting for your answer', task: 'LS-A01-17', context: 61, turns: 148, tokens: 6.1, workState: 'waiting' }),
    agent('shell-b1', 'console', 'console-shell', 'builder', 'Builder 1', { state: 'working', activity: 'Editing packages/web/src/shell/Sidebar.tsx', task: 'LS-A01-14', context: 48, turns: 63, tokens: 2.2 }),
    agent('shell-b2', 'console', 'console-shell', 'builder', 'Builder 2', { state: 'waiting', activity: 'Waiting for approval · Run the web tests', task: 'LS-A01-15', context: 52, turns: 71, tokens: 2.6, workState: 'waiting' }),
    agent('shell-test', 'console', 'console-shell', 'tester', 'Test runner', { model: 'Haiku 5.5', effort: 'Low', state: 'idle', activity: '', context: 12, turns: 18, tokens: 0.3, workState: 'assigned' }),
    agent('threads-lead', 'console', 'console-threads', 'team-lead', 'Build lead', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6.1 Sol', effort: 'High', state: 'working', activity: 'Merging Builder 1 into the team branch', context: 44, turns: 96, tokens: 4.0 }),
    agent('threads-b1', 'console', 'console-threads', 'builder', 'Builder 1', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6.1 Sol', effort: 'Medium', state: 'working', activity: 'Running pnpm typecheck', task: 'LS-A01-18', context: 71, turns: 88, tokens: 3.3, stalled: true }),
    agent('threads-tw', 'console', 'console-threads', 'test-writer', 'Test writer', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6 Luna', effort: 'Medium', state: 'working', activity: 'Writing thread-scroll.test.ts', task: 'LS-A01-19', context: 27, turns: 34, tokens: 0.9 }),
    agent('review-lead', 'console', 'console-review', 'team-lead', 'Review lead', { model: 'Opus 5.5', effort: 'High', state: 'working', activity: 'Scoring round 2 findings', context: 39, turns: 57, tokens: 2.8 }),
    agent('review-r1', 'console', 'console-review', 'reviewer', 'Reviewer', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6.1 Sol', effort: 'High', state: 'waiting', activity: 'Waiting for approval · Read the review trace', task: 'LS-A01-16', context: 58, turns: 41, tokens: 1.9, workState: 'waiting' }),

    agent('rules-lead', 'rules', null, 'project-lead', 'Project lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting on 1 request', context: 22, turns: 64, tokens: 2.4, workState: 'waiting', startedAt: at(DAY) }),
    agent('plan-lead', 'rules', 'rules-plan', 'team-lead', 'Planning lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting for your answer', context: 47, turns: 52, tokens: 2.2, workState: 'waiting' }),
    agent('plan-p1', 'rules', 'rules-plan', 'planner', 'Planner 1', { state: 'working', activity: 'Rewriting statement 7 with citations', task: 'LS-A02-3', context: 36, turns: 29, tokens: 1.1 }),
    agent('plan-p2', 'rules', 'rules-plan', 'planner', 'Planner 2', { state: 'idle', activity: '', context: 31, turns: 26, tokens: 0.9, workState: 'done' }),
    agent('plan-r1', 'rules', 'rules-plan', 'reviewer', 'Reviewer', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6.1 Sol', effort: 'High', state: 'idle', activity: '', context: 40, turns: 33, tokens: 1.5, workState: 'done' }),

    agent('phone-lead', 'phone', null, 'project-lead', 'Project lead', { model: 'Opus 5.5', effort: 'High', state: 'idle', activity: '', context: 9, turns: 14, tokens: 0.4, workState: 'off', startedAt: at(5 * HOUR) }),
    agent('design-lead', 'phone', 'phone-design', 'team-lead', 'Design lead', { state: 'idle', activity: '', context: 18, turns: 22, tokens: 0.7, workState: 'done' }),
    agent('design-d1', 'phone', 'phone-design', 'designer', 'Designer', { state: 'idle', activity: '', context: 33, turns: 37, tokens: 1.3, workState: 'done' }),

    agent('apiref-lead', 'apiref', null, 'project-lead', 'Project lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting for your merge', context: 55, turns: 301, tokens: 12.7, workState: 'waiting', startedAt: at(6 * DAY) }),
    agent('apiref-rl', 'apiref', 'apiref-review', 'team-lead', 'Review lead', { state: 'idle', activity: '', context: 42, turns: 80, tokens: 3.1, workState: 'done' }),
    agent('apiref-r1', 'apiref', 'apiref-review', 'reviewer', 'Reviewer', { harness: 'codex', subscription: 'sub-codex', model: 'GPT-6.1 Sol', state: 'idle', activity: '', context: 51, turns: 66, tokens: 2.5, workState: 'done' }),

    agent('exports-lead', 'exports', null, 'project-lead', 'Project lead', { subscription: 'sub-team', model: 'Opus 5.5', effort: 'High', state: 'working', activity: 'Reading the round 1 check reports', context: 28, turns: 77, tokens: 3.0, startedAt: at(2 * DAY) }),
    agent('exports-bl', 'exports', 'exports-build', 'team-lead', 'Build lead', { subscription: 'sub-team', state: 'working', activity: 'Assigning BA-A01-6 to Builder 1', context: 37, turns: 59, tokens: 2.1 }),
    agent('exports-b1', 'exports', 'exports-build', 'builder', 'Builder 1', { subscription: 'sub-team', state: 'working', activity: 'Editing src/exports/csv.ts', task: 'BA-A01-4', context: 64, turns: 92, tokens: 3.6 }),
    agent('exports-b2', 'exports', 'exports-build', 'builder', 'Builder 2', { harness: 'codex', subscription: 'sub-codex-work', model: 'GPT-6.1 Sol', state: 'failed', activity: 'Not signed in to Codex on Buildbox', task: 'BA-A01-5', context: 0, turns: 0, tokens: 0, workState: 'off', failure: { reason: 'Not signed in to Codex on Buildbox', fix: 'signin', machine: 'buildbox', subscription: 'sub-codex-work' } }),
    agent('exports-test', 'exports', 'exports-build', 'tester', 'Test runner', { subscription: 'sub-team', model: 'Haiku 5.5', effort: 'Low', state: 'stopped', activity: 'Stopped by you', context: 8, turns: 11, tokens: 0.2, workState: 'off' }),
    agent('importbilling-lead', 'importbilling', null, 'project-lead', 'Import lead', { subscription: 'sub-team', model: 'Opus 5.5', effort: 'High', state: 'working', activity: 'Waiting for the scouts', context: 14, turns: 22, tokens: 0.8, startedAt: at(25 * MIN) }),
    agent('importatlas-lead', 'importatlas', null, 'project-lead', 'Import lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting on 1 request', context: 21, turns: 40, tokens: 1.4, workState: 'waiting', startedAt: at(50 * MIN) }),
    agent('importlgtm-lead', 'importlgtm', null, 'project-lead', 'Import lead', { model: 'Opus 5.5', effort: 'High', state: 'waiting', activity: 'Waiting on 1 request', context: 33, turns: 71, tokens: 2.9, workState: 'waiting', startedAt: at(2 * HOUR) }),
    ...projects.flatMap(p => (p.importDiscovery ?? []).filter(part => part.workerId).map((part, index) =>
      agent(part.workerId, p.id, null, 'explorer', 'Explorer ' + (index + 1), {
        state: part.state === 'working' ? 'working' : part.state === 'failed' ? 'failed' : 'idle',
        activity: part.detail, workState: part.state === 'working' ? 'working' : part.state === 'failed' ? 'off' : 'done',
        startedAt: p.createdAt,
      }))),
    agent('docsrefresh-lead', 'docsrefresh', null, 'project-lead', 'Project lead', { state: 'stopped', activity: 'Archived', context: 0, workState: 'off' }),
  ];

  const sprints: Sprint[] = [
    { id: 'sp1', statements: [1, 2, 3], epic: 'ac-nav', priority: 'High', start: -4, end: -2, project: 'console', label: 'LS-A01-1', name: 'Navigation foundation', goal: 'Move between repositories, projects, teams and agents without losing your place.', phase: 'Hand over', column: 'Done', team: 'console-shell', dependsOn: [], evidence: { tests: '7,796 passed', review: 'Clean after round 2', merged: 'Merged into feat/agent-console' }, plan: { file: '.lgtm/plans/LS-A01-1.html', src: 'plans/sp-01-navigation-foundation.html', state: 'Approved', by: 'Planner 1' } },
    { id: 'sp2', statements: [4, 5, 6, 7], epic: 'ac-threads', priority: 'High', start: -1.5, end: 1, project: 'console', label: 'LS-A01-2', name: 'Thread view', goal: 'Keep long replies readable, keep the draft, and open at the latest message.', phase: 'Build', column: 'In progress', team: 'console-threads', dependsOn: ['sp1'], plan: { file: '.lgtm/plans/LS-A01-2.html', src: 'plans/sp-02-thread-view.html', state: 'Approved', by: 'Planner 1' } },
    { id: 'sp3', statements: [8, 9, 10], epic: 'ac-nav', priority: 'Urgent', start: -1, end: 1.5, project: 'console', label: 'LS-A01-3', name: 'Sidebar and attention', goal: 'Show what needs you from anywhere, and fold the sidebar to a rail.', phase: 'Build', column: 'In progress', team: 'console-shell', dependsOn: ['sp1'], plan: { file: '.lgtm/plans/LS-A01-3.html', src: 'plans/sp-03-sidebar-and-attention.html', state: 'Approved', by: 'Planner 1' } },
    { id: 'sp4', statements: [11, 12, 13, 14], epic: 'ac-threads', priority: 'Medium', start: -0.5, end: 1, project: 'console', label: 'LS-A01-4', name: 'Narrow-screen pass', goal: 'Verify keyboard navigation and the phone layout at 390 pixels.', phase: 'Review', column: 'Review', team: 'console-review', dependsOn: ['sp1'], plan: { file: '.lgtm/plans/LS-A01-4.html', src: 'plans/sp-04-narrow-screen-pass.html', state: 'Approved', by: 'Project lead' } },
    { id: 'sp5', epic: 'ac-board', priority: 'Medium', start: 1.5, end: 3.5, project: 'console', label: 'LS-A01-5', name: 'Project board', goal: 'Turn the project plan into sprints with owners, evidence and blockers.', phase: 'Plan', column: 'Planned', team: null, dependsOn: ['sp2', 'sp3'] },
    { id: 'sp6', epic: 'ac-board', priority: 'Medium', start: 3.5, end: 5.5, project: 'console', label: 'LS-A01-6', name: 'Git and merge review', goal: 'Stage, commit and integrate team worktrees. Open a review to the base branch.', phase: 'Plan', column: 'Planned', team: null, dependsOn: ['sp5'] },
    { id: 'fx1', epic: 'ac-nav', priority: 'Urgent', start: -0.1, end: 0.3, project: 'console', label: 'LS-A01-9', name: 'Fix the flaky reconnect test', goal: 'The starting commit failed its full run. Fix it before LS-A01-3 builds on it.', phase: 'Build', column: 'In progress', team: 'console-shell', dependsOn: [], fix: true, auto: true },
    { id: 'rp1', epic: 'pr-rules', priority: 'High', start: -1, end: 1, project: 'rules', label: 'LS-A02-4', name: 'Rule storage and matching', goal: 'Store a rule the owner approved once, and match later requests against it.', phase: 'Plan', column: 'In progress', team: 'rules-plan', dependsOn: [] },
    { id: 'rp2', epic: 'pr-rules', priority: 'Medium', start: 1, end: 2.5, project: 'rules', label: 'LS-A02-5', name: 'Rules page', goal: 'List, pause and remove standing rules.', phase: 'Plan', column: 'Planned', team: null, dependsOn: ['rp1'] },
    { id: 'ar1', epic: 'ar-ref', priority: 'High', start: -6, end: -3, project: 'apiref', label: 'AD-A02-1', name: 'Generate the reference', goal: 'Build every endpoint page from openapi.yaml.', phase: 'Hand over', column: 'Done', team: 'apiref-review', dependsOn: [], evidence: { tests: '96 passed', review: 'Clean after round 3', merged: 'Merged into docs/api-reference' } },
    { id: 'ar2', epic: 'ar-ref', priority: 'High', start: -3, end: -0.2, project: 'apiref', label: 'AD-A02-2', name: 'Remove hand-written pages', goal: 'Delete the old pages and redirect their addresses.', phase: 'Hand over', column: 'Review', team: 'apiref-review', dependsOn: ['ar1'], evidence: { tests: '104 passed', review: 'Clean after round 2' } },
    { id: 'sp7', epic: 'ac-board', priority: 'Low', start: 5.5, end: 7.5, project: 'console', label: 'LS-A01-7', name: 'Phone layout pass', goal: 'Every project tab works at 390 pixels.', phase: 'Plan', column: 'Backlog', team: null, dependsOn: ['sp4'],
      plan: { file: '.lgtm/plans/LS-A01-7.html', src: 'plans/sp-07-phone-layout.html', state: 'Draft', by: 'Project lead' } },
    { id: 'sp8', epic: 'ac-threads', priority: 'Low', start: 6, end: 7, project: 'console', label: 'LS-A01-8', name: 'Search inside a thread', goal: 'Find a word in a long thread.', phase: 'Plan', column: 'Planned', team: null, dependsOn: [],
      plan: { file: '.lgtm/plans/LS-A01-8.html', src: 'plans/sp-08-thread-search.html', state: 'Approved', by: 'Planner 1' } },
    { id: 'rp3', epic: 'pr-rules', priority: 'Low', start: 2.5, end: 3.5, project: 'rules', label: 'LS-A02-6', name: 'Rule usage counts', goal: 'Show how often each rule allowed a request.', phase: 'Plan', column: 'Backlog', team: null, dependsOn: ['rp2'] },
    { id: 'ie1', epic: 'ie-exports', priority: 'High', start: -2, end: 1, project: 'exports', label: 'BA-A01-1', name: 'CSV export', goal: 'A month of invoices as one CSV file.', phase: 'Build', column: 'In progress', team: 'exports-build', dependsOn: [] },
    { id: 'ie2', epic: 'ie-exports', priority: 'Medium', start: 1, end: 3, project: 'exports', label: 'BA-A01-2', name: 'PDF export', goal: 'The same month as one PDF, one invoice per page.', phase: 'Plan', column: 'Planned', team: 'exports-build', dependsOn: ['ie1'] },
  ];

  // A project is one goal with one or more epics under it. Each sprint belongs to one epic.
  const epics: Epic[] = [
    { id: 'ac-nav', project: 'console', name: 'Navigation and attention' },
    { id: 'ac-threads', project: 'console', name: 'Threads' },
    { id: 'ac-board', project: 'console', name: 'Board and Git' },
    { id: 'pr-rules', project: 'rules', name: 'Standing rules' },
    { id: 'ar-ref', project: 'apiref', name: 'Generated reference' },
    { id: 'ie-exports', project: 'exports', name: 'Monthly exports' },
  ];

  const tk = (id: Id, project: Id, label: string, title: string, sprint: Id, team: Id | null, owner: Id | null, state: string, o: Partial<Task> = {}): Task => ({ id, project, label, title, sprint, team, owner, state, size: 'medium', files: [], history: [], ...o });
  const tasks: Task[] = [
    tk('t11', 'console', 'LS-A01-11', 'Repository tree with independent disclosure', 'sp1', 'console-shell', 'shell-b1', 'done', { size: 'high' }),
    tk('t12', 'console', 'LS-A01-12', 'Quick switcher on Control K', 'sp1', 'console-shell', 'shell-b2', 'done'),
    tk('t13', 'console', 'LS-A01-13', 'Keep drafts and scroll position per thread', 'sp1', 'console-shell', 'shell-b1', 'done'),
    tk('t14', 'console', 'LS-A01-14', 'Fold the sidebar into a 48 pixel rail', 'sp3', 'console-shell', 'shell-b1', 'active', { size: 'medium', files: ['packages/web/src/shell/Sidebar.tsx', 'packages/web/src/shell/Rail.tsx', 'packages/web/src/styles.css'], history: [{ ts: at(52 * MIN), who: 'shell-lead', text: 'Assigned to Builder 1.' }, { ts: at(49 * MIN), who: 'shell-test', text: 'Tests written. 6 fail on their assertion, as they should.' }, { ts: at(31 * MIN), who: 'shell-b1', text: 'Rail renders. Keyboard shortcut still missing.' }] }),
    tk('t15', 'console', 'LS-A01-15', 'Attention counts in the sidebar add up to the bell', 'sp3', 'console-shell', 'shell-b2', 'blocked', { size: 'high', blockedBy: 'approval', files: ['packages/web/src/watchSituation.ts', 'packages/web/src/shell/Bell.tsx'], history: [{ ts: at(40 * MIN), who: 'shell-lead', text: 'Assigned to Builder 2.' }, { ts: at(12 * MIN), who: 'shell-b2', text: 'Code written and committed as 4be2d65.' }, { ts: at(6 * MIN), who: 'shell-b2', text: 'Asked to run the web tests.' }] }),
    tk('t17', 'console', 'LS-A01-17', 'Open an agent thread from the board', 'sp3', 'console-shell', 'shell-lead', 'blocked', { size: 'low', blockedBy: 'question', history: [{ ts: at(18 * MIN), who: 'shell-lead', text: 'Needs a decision from the owner before it can be assigned.' }] }),
    tk('t20', 'console', 'LS-A01-20', 'Only projects needing you filter', 'sp3', 'console-shell', null, 'queue', { size: 'low' }),
    tk('t18', 'console', 'LS-A01-18', 'Thread opens at the latest message', 'sp2', 'console-threads', 'threads-b1', 'active', { size: 'medium', files: ['packages/web/src/thread/Thread.tsx', 'packages/web/src/thread/useReadingPosition.ts'], history: [{ ts: at(70 * MIN), who: 'threads-lead', text: 'Assigned to Builder 1.' }, { ts: at(24 * MIN), who: 'threads-b1', text: 'Typecheck has run for 14 minutes without output.' }] }),
    tk('t19', 'console', 'LS-A01-19', 'Tests for scroll position and the Latest button', 'sp2', 'console-threads', 'threads-tw', 'active', { size: 'low', files: ['packages/web/test/thread-scroll.test.ts'] }),
    tk('t21', 'console', 'LS-A01-21', 'Group tool calls under one disclosure', 'sp2', 'console-threads', 'threads-b1', 'review', { size: 'medium', files: ['packages/web/src/thread/ToolGroup.tsx'] }),
    tk('t22', 'console', 'LS-A01-22', 'Large items load on request', 'sp2', 'console-threads', null, 'queue', { size: 'medium' }),
    tk('t16', 'console', 'LS-A01-16', 'Review keyboard order at 390 pixels', 'sp4', 'console-review', 'review-r1', 'blocked', { size: 'low', blockedBy: 'approval', history: [{ ts: at(9 * MIN), who: 'review-r1', text: 'Needs to read the review trace.' }] }),
    tk('t23', 'console', 'LS-A01-23', 'Score round 2 findings', 'sp4', 'console-review', 'review-lead', 'active', { size: 'low' }),
    tk('t24', 'console', 'LS-A01-24', 'Reconnect test waits for the socket to close', 'fx1', 'console-shell', 'shell-test', 'review', { size: 'low', files: ['packages/client/test/reconnect.test.ts'] }),
    // LS-A01-7 is still in Plan. Its tasks come from the plan, so each one names the part of the plan it carries out.
    tk('t25', 'console', 'LS-A01-25', 'Top bar holds menu, place and bell at 390 pixels', 'sp7', null, null, 'queue', { size: 'low', section: 'what-changes-at-390-pixels', sectionName: 'What changes at 390 pixels' }),
    tk('t26', 'console', 'LS-A01-26', 'The board becomes one ordered list on a phone', 'sp7', null, null, 'queue', { size: 'high', section: 'what-changes-at-390-pixels', sectionName: 'What changes at 390 pixels' }),
    tk('t27', 'console', 'LS-A01-27', 'Tables lead their second line with status', 'sp7', null, null, 'queue', { size: 'medium', section: 'what-changes-at-390-pixels', sectionName: 'What changes at 390 pixels' }),
    tk('t28', 'console', 'LS-A01-28', 'Git keeps a phone gutter and one pane at a time', 'sp7', null, null, 'queue', { size: 'medium', section: 'pages-with-their-own-cases', sectionName: 'Pages with their own cases' }),
    tk('t29', 'console', 'LS-A01-29', 'Phone cases for the service pages and Design', 'sp7', null, null, 'queue', { size: 'low', section: 'pages-with-their-own-cases', sectionName: 'Pages with their own cases' }),
    tk('t30', 'console', 'LS-A01-30', 'Browser checks at 390, 768, 1440 and 2560 pixels', 'sp7', null, null, 'queue', { size: 'medium', section: 'browser-checks', sectionName: 'Browser checks' }),
    tk('t31', 'console', 'LS-A01-31', 'Record the phone evidence for the step gate', 'sp7', null, null, 'queue', { size: 'low', section: 'evidence', sectionName: 'Evidence' }),
    tk('r1', 'rules', 'LS-A02-1', 'Plan: rule record and its fields', 'rp1', 'rules-plan', 'plan-p2', 'done'),
    tk('r2', 'rules', 'LS-A02-2', 'Plan: matching a request against rules', 'rp1', 'rules-plan', 'plan-p1', 'review'),
    tk('r3', 'rules', 'LS-A02-3', 'Rewrite statement 7 after round 3', 'rp1', 'rules-plan', 'plan-p1', 'active'),
    tk('a1', 'apiref', 'AD-A02-8', 'Redirect old page addresses', 'ar2', 'apiref-review', 'apiref-r1', 'done'),
    tk('a2', 'apiref', 'AD-A02-9', 'Final review of the generated pages', 'ar2', 'apiref-review', 'apiref-rl', 'done'),
    tk('e4', 'exports', 'BA-A01-4', 'CSV writer with voided invoices', 'ie1', 'exports-build', 'exports-b1', 'active', { size: 'high', files: ['src/exports/csv.ts', 'src/exports/query.ts'] }),
    tk('e5', 'exports', 'BA-A01-5', 'Month boundaries in the account time zone', 'ie1', 'exports-build', 'exports-b2', 'blocked', { size: 'medium', blockedBy: 'failed' }),
    tk('e6', 'exports', 'BA-A01-6', 'Streaming download endpoint', 'ie1', 'exports-build', null, 'queue', { size: 'medium' }),
  ];

  const requests: Request[] = [
    { id: 'q-import-products', kind: 'question', agent: 'importatlas-lead', project: 'importatlas', importChoice: 'products', title: 'Which products does this repository ship?', body: 'The scouts found three products.', multi: true, createdAt: at(8 * MIN), status: 'open',
      options: [
        { id: 'docs-site', label: 'Documentation site', note: 'Built from docs/ and deployed on every merge.', primary: true, paths: ['docs/site', 'docs/guides'], roles: { 'docs/site': 'Website', 'docs/guides': 'Shared guides' } },
        { id: 'sdk-samples', label: 'SDK samples', note: 'Small apps under samples/.', paths: ['samples'], roles: { 'samples': 'Example apps' } },
        { id: 'api-reference', label: 'API reference', note: 'Generated from openapi.yaml.', paths: ['openapi.yaml', 'docs/guides'], roles: { 'openapi.yaml': 'API schema', 'docs/guides': 'Shared guides' } },
      ] },
    { id: 'q-import-products-done', kind: 'question', agent: 'importlgtm-lead', project: 'importlgtm', importChoice: 'products', title: 'Which products does this repository ship?', body: 'The scouts found four products.', multi: true, createdAt: at(90 * MIN), status: 'answered', answer: 'Web app, Server, Client', answeredAt: at(80 * MIN),
      answerOptionIds: ['web', 'server', 'client'],
      options: [
        { id: 'web', label: 'Web app', note: 'The website shows the work of each team.', paths: ['apps/web', 'packages/ui', 'packages/sdk'], roles: { 'apps/web': 'Website', 'packages/ui': 'Shared interface', 'packages/sdk': 'Shared contract' } },
        { id: 'server', label: 'Server', note: 'The server stores project state.', paths: ['services/api', 'packages/sdk'], roles: { 'services/api': 'Project storage', 'packages/sdk': 'Shared contract' } },
        { id: 'client', label: 'Client', note: 'The client runs agents on each machine.', paths: ['packages/sdk'], roles: { 'packages/sdk': 'Agent runner' } },
        { id: 'mock', label: 'Sample server', note: 'The sample workspace supplies example projects.', paths: ['services/mock', 'packages/ui'], roles: { 'services/mock': 'Sample data', 'packages/ui': 'Shared interface' } },
      ] },
    { id: 'q-import-testing', kind: 'question', agent: 'importlgtm-lead', project: 'importlgtm', importChoice: 'testing', title: 'Should Studio run the tests it found?', body: 'Two runners were found. The tests run on the client that holds the repository.', createdAt: at(15 * MIN), status: 'answered', answer: 'Run the tests', answeredAt: at(12 * MIN),
      options: [{ id: 'on', label: 'Run the tests', primary: true }, { id: 'off', label: 'Leave the tests alone' }] },
    { id: 'q-import-previews', kind: 'question', agent: 'importlgtm-lead', project: 'importlgtm', importChoice: 'previews', title: 'Which previews should Studio set up?', body: 'The web app can be previewed on a local port.', createdAt: at(11 * MIN), status: 'open',
      options: [{ id: 'web', label: 'Web app preview', primary: true }, { id: 'none', label: 'No previews' }] },
    { id: 'q-failed', kind: 'failed', agent: 'exports-b2', project: 'exports', task: 'e5', title: 'Not signed in to Codex on Buildbox', body: 'Builder 2 could not start. The Codex subscription named Work has no sign-in on Buildbox.', createdAt: at(41 * MIN), status: 'open', blocks: 'BA-A01-5' },
    { id: 'q-merge', kind: 'merge', agent: 'apiref-lead', project: 'apiref', title: 'Merge docs/api-reference into main', body: 'Both sprints are done. Users will notice this change, because the old page addresses now redirect.',
      brief: 'Both sprints are done. The generated reference pages replace the hand-written ones.', notice: 'The old page addresses now redirect to the new pages.',
      createdAt: at(1 * HOUR + 25 * MIN), status: 'open', source: 'docs/api-reference', target: 'main',
      evidence: { tests: { ok: true, text: 'Full run passed · 104 tests · commit 9c1e7aa', value: '104 passed', sub: 'On the latest commit' }, review: { ok: true, text: 'Review clean after round 2', value: 'Clean, round 2', agent: 'apiref-rl' }, commits: 14, files: 37, add: 624, del: 587, conflicts: 0 } },
    { id: 'q-stuck', kind: 'question', agent: 'plan-lead', project: 'rules', task: 'r3', statement: 7, title: 'Statement 7 is stuck after round 3. Keep, change or drop it?', body: 'Statement 7 says "A rule matches by exact command text." It drew a major finding in each of three rounds, for 14 of the round\'s 31 points. Reviewers say exact text will miss `pnpm test` with a different filter.', recommendation: 'Change it to match by command and leading arguments.', options: [{ id: 'change', label: 'Change it', primary: true }, { id: 'keep', label: 'Keep it', note: 'It stays as written. Reviewers stop scoring it, and the gap stays open.' }, { id: 'drop', label: 'Drop it', note: 'It leaves the end-result page and the plan.' }], createdAt: at(34 * MIN), status: 'open', blocks: 'LS-A02-3', why: 'Round 4 does not start until this is settled.',
      brief: 'Keep, change or drop statement 7?', summary: 'Reviewers raised a major finding on it in each of three rounds.', recShort: 'Change it to match by command and leading arguments.',
      what: ['Statement 7 of the end-result page says "A rule matches by exact command text." It drew a major finding in each of the three review rounds, and 14 of round 3\'s 31 points [1].', 'The Planning lead can change the statement, keep it as written, or drop it from the page.'],
      whyText: ['Reviewers say exact text will miss `pnpm test` run with a different filter, so a standing rule would keep asking you the same question.', 'Round 4 does not start until this is settled. Sprint LS-A02-3 waits on it.'],
      recWhy: 'Matching the command and its leading arguments covers the filter case and still refuses a different command.', refs: ['.lgtm/end-result.md'] },
    { id: 'q-open', kind: 'question', agent: 'shell-lead', project: 'console', task: 't17', statement: 10, title: 'Where should an agent\'s thread open?', body: 'Should an agent\'s thread open in the main view, keeping the team easy to return to?', recommendation: 'Use the main view. A separate panel would squeeze the reading column, especially on a phone.', options: [{ id: 'main', label: 'Use the main view', primary: true }, { id: 'panel', label: 'Open it in the side panel', note: 'The board stays in view. The thread gets about 400 pixels.' }], createdAt: at(18 * MIN), status: 'open', blocks: 'LS-A01-17', files: ['packages/web/src/thread/Thread.tsx'],
      brief: 'Where should an agent\'s thread open?', summary: 'A builder\'s thread can take the main view or open in the side panel.', recShort: 'Use the main view.',
      what: ['Clicking an agent in the sidebar opens its thread [1].', 'The thread can open in the main view, in place of the board.', 'It can also open in the side panel, beside the board.'],
      whyText: ['The choice sets the width of the reading column.', 'The side panel is about 400 pixels wide, which squeezes long messages.', 'On a phone the panel covers the whole screen anyway.', 'Sprint LS-A01-17 waits on this answer.'],
      recWhy: 'Full reading width. The sidebar keeps the team one click away.', refs: ['packages/web/src/thread/Thread.tsx'] },
    { id: 'q-tests', kind: 'approval', agent: 'shell-b2', project: 'console', task: 't15', title: 'Run the web tests', command: 'pnpm --filter @lgtm/web test', folder: '~/studio-test/lgtm-studio/.worktrees/agent-console-shell', tool: 'Bash', createdAt: at(6 * MIN), status: 'open', blocks: 'LS-A01-15', options: [{ id: 'allow', label: 'Allow', primary: true }, { id: 'always', label: 'Always allow', note: 'Runs this exact command again without asking, in this project only.' }, { id: 'deny', label: 'Deny' }],
      summary: 'Builder 2 wants to check its thread layout change before it commits.', what: ['Builder 2 changed the thread layout for sprint LS-A01-15 [1]. It runs the web tests to check the change before it commits.'], whyText: ['The command only reads the code and runs the tests in the shell team\'s worktree. It does not push or change files outside that folder.'], refs: ['packages/web/src/thread/Thread.tsx'] },
    { id: 'q-trace', kind: 'approval', agent: 'review-r1', project: 'console', task: 't16', title: 'Read the review trace', command: null, folder: '~/studio-test/lgtm-studio/.worktrees/agent-console-review', tool: 'Read', blind: true, createdAt: at(2 * MIN), status: 'open', blocks: 'LS-A01-16', options: [{ id: 'allow', label: 'Allow without seeing input' }, { id: 'deny', label: 'Deny' }],
      summary: 'The Reviewer wants to read the trace of the last review round.', what: ['The Reviewer reads the trace of review round 2 to score sprint LS-A01-16.'], whyText: ['The harness hides this tool\'s input, so you cannot see which file it opens. It is a read, and the folder is the review team\'s worktree.'] },
    { id: 'q-old1', kind: 'approval', agent: 'shell-b1', project: 'console', title: 'Install the test browser', command: 'pnpm exec playwright install chromium', folder: '~/studio-test/lgtm-studio/.worktrees/agent-console-shell', tool: 'Bash', createdAt: at(3 * HOUR), status: 'answered', answer: 'Allowed', answeredAt: at(3 * HOUR - 2 * MIN) },
    { id: 'q-old2', kind: 'question', agent: 'console-lead', project: 'console', title: 'Should the board show sprints or tasks?', body: 'A board of sprints is shorter. A board of tasks shows more.', createdAt: at(2 * DAY), status: 'answered', answer: 'Sprints', answeredAt: at(2 * DAY - 9 * MIN) },
    { id: 'q-large', kind: 'question', agent: 'threads-lead', project: 'console', task: 't22', statement: 7, title: 'How big is a large item?', body: 'From what size should a tool result load only on request?', recommendation: 'Use 64 kilobytes. Nine of ten tool results in the last runs are smaller.', options: [{ id: '64', label: '64 kilobytes', primary: true }, { id: '256', label: '256 kilobytes', note: 'Fewer clicks. A thread with several large results opens slower on a phone.' }, { id: 'lines', label: 'Count lines, not bytes', note: 'Over 500 lines loads on request. A wide table with few lines loads at once.' }], createdAt: at(1 * HOUR + 12 * MIN), status: 'open', blocks: 'LS-A01-22',
      brief: 'How big is a large item?', summary: 'A tool result over a set size loads only when you ask for it.', recShort: 'Use 64 kilobytes.',
      what: ['A thread shows every tool result an agent got.', 'A large result, such as a review trace, loads only on request [1].', 'The Build lead needs the size at which a result counts as large.'],
      whyText: ['A low size means more clicks before you can read a result.', 'A high size makes a long thread open slowly on a phone.', 'Subitem LS-A01-22 is not assigned until this is settled.'],
      recWhy: '91 percent of tool results in the last 40 runs were smaller.', refs: ['packages/web/src/thread/LargeItem.tsx'] },
    { id: 'q-old4', kind: 'question', agent: 'shell-lead', project: 'console', task: 't14', title: 'Which key folds the sidebar?', body: 'Which key should fold the sidebar into the rail?', recShort: 'Control B.', options: [{ id: 'b', label: 'Control B', primary: true }, { id: 'bracket', label: 'Left bracket', note: 'One key, no modifier. It also fires while you type in a field.' }], createdAt: at(5 * HOUR), status: 'answered', answer: 'Control B', answeredAt: at(5 * HOUR - 4 * MIN), blocks: 'LS-A01-14',
      brief: 'Which key folds the sidebar?', summary: 'The rail needs a keyboard shortcut.', what: ['Sprint LS-A01-3 folds the sidebar into a 48 pixel rail [1].', 'The fold needs a key.'], recWhy: 'Free in every browser. Other editors use it for the same thing.', refs: ['packages/web/src/shell/Sidebar.tsx'] },
    { id: 'q-old5', kind: 'question', agent: 'threads-lead', project: 'console', task: 't18', title: 'Should a thread remember where you stopped reading?', body: 'A thread can open at its latest message every time, or at the place you left it.', createdAt: at(28 * HOUR), status: 'answered', answer: 'Open at the latest message. Remember the place only while the page stays open.', answeredAt: at(27 * HOUR), blocks: 'LS-A01-18' },
    { id: 'q-old3', kind: 'approval', agent: 'exports-b1', project: 'exports', title: 'Drop the scratch database', command: 'dropdb billing_scratch', folder: '~/Work/billing-api', tool: 'Bash', createdAt: at(5 * HOUR), status: 'answered', answer: 'Denied', answeredAt: at(5 * HOUR - 1 * MIN) },
  ];

  // The sample's tool calls are written as one row of lines, and turned into the live shape below.
  const threads: Record<Id, ThreadItem[]> = {
    'lgtm-repo': [
      { id: 'r1', type: 'user', ts: at(6 * DAY), text: 'Here is what I want from this repository next. Steer a project through its lead. Stop being asked for the same approval twice. Answer from my phone. Run agents on a second machine.' },
      { id: 'r2', type: 'agent', ts: at(6 * DAY - 9 * MIN), text: 'I read master and the open issues. I put your four goals on the plan and added one of my own: the navigation has to land first, because the other three link into it.\n\nI made three projects: **Agent console**, **Standing permission rules** and **Phone companion**. Each has its own lead and its own branch. I made no project for the second machine yet. It needs the client package, and Agent console is still changing that package.' },
      { id: 'r3', type: 'tools', ts: at(6 * DAY - 9 * MIN), summary: 'Read 9 files · made 3 projects', lines: [{ verb: 'Read', arg: 'README.md', res: '495 lines' }, { verb: 'Read', arg: 'docs/features.md', res: '2,610 lines' }, { verb: 'Read', arg: 'docs/issues.md', res: '7,240 lines' }, { verb: 'Run', arg: 'git log --oneline -40 master', res: '40 commits' }] },
      { id: 'r4', type: 'user', ts: at(2 * DAY + 5 * HOUR), text: 'Good. Keep master green, and tell me when a goal has no project.' },
      { id: 'r5', type: 'agent', ts: at(2 * DAY), text: 'master passed its full run after pull request 34, with 7,796 tests.\n\n**Agent console** is the furthest along: one sprint of nine is merged. **Standing permission rules** waits for your harness recordings. Two goals have no project: the second machine, and one usage ledger for every repository.' },
    ],
    'console-lead': [
      { id: 'm1', type: 'user', ts: at(4 * DAY), text: 'Build a workspace where I can steer a project through its lead and see what the teams are doing.' },
      { id: 'm2', type: 'agent', ts: at(4 * DAY - 6 * MIN), text: 'I read the repository. The web page has a thread view and a requests list, and no project model yet.\n\nI split the work into six sprints. Navigation comes first, because every other sprint links into it. Two build teams can work side by side after that: one on the shell, one on threads.' },
      { id: 'm3', type: 'tools', ts: at(4 * DAY - 6 * MIN), summary: 'Read 14 files · searched 3 times', lines: [{ verb: 'Read', arg: 'packages/web/src/app.tsx', res: '212 lines' }, { verb: 'Read', arg: 'packages/web/src/routes.ts', res: '88 lines' }, { verb: 'Search', arg: '"thread" in packages/web/src', res: '41 matches' }, { verb: 'Read', arg: 'docs/specs/2026-11-06-website-and-engine-design.md', res: '447 lines' }] },
      { id: 'm4', type: 'user', ts: at(26 * HOUR), text: 'Good. Start the shell and threads teams. Keep the review team small.' },
      { id: 'm5', type: 'agent', ts: at(26 * HOUR - 3 * MIN), text: 'Started **Build team · Shell** and **Build team · Threads**, with one reviewer in the Review team.\n\n[[sprint:sp1|LS-A01-1 Navigation foundation]] is merged. Its full run passed with 7,796 tests.' },
      { id: 'm6', type: 'agent', ts: at(50 * MIN), text: 'The starting commit for [[sprint:sp3|LS-A01-3]] failed its full run: the reconnect test is flaky. I added [[sprint:fx1|LS-A01-9]] ahead of it. Users would not notice this fix, so it merges on its own after a passing full run.' },
      { id: 'm7', type: 'tools', ts: at(50 * MIN), summary: 'Ran the full suite · 1 failed of 7,804', lines: [{ verb: 'Run', arg: 'pnpm check', res: '6 min 12 s' }, { verb: 'Read', arg: 'test-results/reconnect.test.ts.log', res: '64 lines' }] },
      { id: 'm7b', type: 'agent', ts: at(18 * MIN), text: 'The Review lead is blocked until the Reviewer may read the trace. [[post:p4|Its message is on the board]]. [[agent:shell-b2|Builder 2]] is waiting for you too.' },
      { id: 'm7c', type: 'agent', ts: at(1 * HOUR + 11 * MIN), text: 'The threads team has one question before it assigns [[task:t22|LS-A01-22]].', requests: ['q-large'] },
      { id: 'm8', type: 'agent', ts: at(17 * MIN), text: 'Three things need you before the shell team can finish.', requests: ['q-open', 'q-tests', 'q-trace'] },
    ],
    'threads-lead': [
      { id: 'm1', type: 'user', ts: at(3 * HOUR), from: 'console-lead', text: 'Your team owns LS-A01-2. A thread opens at its latest message, tool calls fold into one line, and large items load on request.' },
      { id: 'm2', type: 'agent', ts: at(3 * HOUR - 5 * MIN), text: 'Plan read. Builder 1 takes the latest message and the folded tool calls. The test writer covers scroll position.' },
      { id: 'm3', type: 'tools', ts: at(1 * HOUR + 20 * MIN), summary: 'Read 40 run logs · measured 1,312 tool results', lines: [{ verb: 'Read', arg: '.lgtm/runs/*.jsonl', res: '40 files' }] },
      { id: 'm4', type: 'agent', ts: at(1 * HOUR + 13 * MIN), text: 'I measured the tool results of the last 40 runs. One number is yours before I assign [[task:t22|LS-A01-22]].' },
      { id: 'm5', type: 'request', ts: at(1 * HOUR + 12 * MIN), requestId: 'q-large' },
    ],
    'shell-lead': [
      { id: 'm1', type: 'user', ts: at(3 * HOUR), from: 'console-lead', text: 'Your team owns LS-A01-3. Fold the sidebar, make the attention counts honest, and open agent threads from the board.' },
      { id: 'm2', type: 'agent', ts: at(3 * HOUR - 4 * MIN), text: 'Plan read. I split LS-A01-3 into four subitems, one high and three medium. Builder 1 takes the rail, and Builder 2 takes the attention counts.' },
      { id: 'm3', type: 'tools', ts: at(40 * MIN), summary: 'Assigned 2 subitems · wrote 2 builder configs', lines: [{ verb: 'Assign', arg: 'LS-A01-14 → Builder 1', res: 'medium' }, { verb: 'Assign', arg: 'LS-A01-15 → Builder 2', res: 'high' }] },
      { id: 'm4', type: 'agent', ts: at(18 * MIN), text: 'Builder 1 has the rail rendering. One navigation choice is yours before I assign [[task:t17|LS-A01-17]].' },
      { id: 'm5', type: 'request', ts: at(18 * MIN), requestId: 'q-open' },
    ],
    'shell-b1': [
      { id: 'm1', type: 'user', ts: at(52 * MIN), from: 'shell-lead', text: 'LS-A01-14: fold the sidebar into a 48 pixel rail. The tests are written and fail on their assertions.' },
      { id: 'm2', type: 'agent', ts: at(50 * MIN), text: 'Reading the sidebar and the six failing tests.' },
      { id: 'm3', type: 'tools', ts: at(44 * MIN), summary: 'Read 3 files · edited 2 · +64 −11', lines: [{ verb: 'Read', arg: 'packages/web/src/shell/Sidebar.tsx', res: '188 lines' }, { verb: 'Edit', arg: 'packages/web/src/shell/Rail.tsx', res: '+52 −0' }, { verb: 'Edit', arg: 'packages/web/src/styles.css', res: '+12 −11' }] },
      { id: 'm4', type: 'agent', ts: at(31 * MIN), text: 'The rail renders, and 4 of the 6 tests pass. The keyboard shortcut is next.' },
    ],
    'shell-b2': [
      { id: 'm1', type: 'user', ts: at(40 * MIN), from: 'shell-lead', text: 'LS-A01-15: the sidebar, the bell and Home must count the same open requests. A request held by a lead does not count for the owner.' },
      { id: 'm2', type: 'agent', ts: at(38 * MIN), text: 'Reading how the page counts requests today.' },
      { id: 'm3', type: 'tools', ts: at(30 * MIN), summary: 'Edited 2 files · +48 −19', lines: [{ verb: 'Read', arg: 'packages/web/src/watchSituation.ts', res: '131 lines' }, { verb: 'Edit', arg: 'packages/web/src/watchSituation.ts', res: '+31 −12' }, { verb: 'Edit', arg: 'packages/web/src/shell/Bell.tsx', res: '+17 −7' }, { verb: 'Commit', arg: '4be2d65 Count open requests once', res: '' }] },
      { id: 'm4', type: 'agent', ts: at(7 * MIN), text: 'The three places now read one count. I need to run the web tests to prove it.' },
      { id: 'm5', type: 'request', ts: at(6 * MIN), requestId: 'q-tests' },
    ],
    'review-r1': [
      { id: 'm1', type: 'user', ts: at(30 * MIN), from: 'review-lead', text: 'LS-A01-16: check keyboard order at 390 pixels against the end-result page, statements 11 to 14.' },
      { id: 'm2', type: 'agent', ts: at(12 * MIN), text: 'Statements 11 and 12 hold. For 13 and 14 I need the trace from the last review round.' },
      { id: 'm3', type: 'large', ts: at(10 * MIN), title: 'Review trace', size: '192 kilobytes', lines: 2140 },
      { id: 'm4', type: 'request', ts: at(2 * MIN), requestId: 'q-trace' },
    ],
    'plan-lead': [
      { id: 'm1', type: 'agent', ts: at(2 * HOUR), text: 'Round 3 is scored. 31 points: 2 blockers, 3 majors and 4 minors. Statement 7 took 12 of them.' },
      { id: 'm2', type: 'request', ts: at(34 * MIN), requestId: 'q-stuck' },
    ],
    'rules-lead': [
      { id: 'm1', type: 'user', ts: at(27 * HOUR), text: 'I want to say "always allow running the tests" once and not be asked again.' },
      { id: 'm2', type: 'agent', ts: at(27 * HOUR - 5 * MIN), text: 'Understood. No screens change, so this project starts in Plan.\n\nI wrote the end-result page with 12 numbered statements. The Planning team is on round 3 of its plan review.' },
      { id: 'm3', type: 'agent', ts: at(33 * MIN), text: 'One statement is stuck. The Planning lead needs you to keep, change or drop it.', requests: ['q-stuck'] },
    ],
    'phone-lead': [
      { id: 'm1', type: 'user', ts: at(5 * HOUR), text: 'I want to answer questions and approvals from my phone. Show me what the screens could look like.' },
      { id: 'm2', type: 'agent', ts: at(5 * HOUR - 2 * MIN), text: 'Screens change, so I started a **Design team**. The mocks are built from this repository\'s own components.\n\nThree screens are ready in the Design tab: the request list, one request, and the notification settings. Ask me for changes while a screen is open.' },
    ],
    'apiref-lead': [
      { id: 'm1', type: 'agent', ts: at(1 * HOUR + 30 * MIN), text: 'Both sprints are done and reviewed. The full run passed on commit `9c1e7aa`.\n\nUsers will notice this change, so the merge into `main` is yours.' },
      { id: 'm2', type: 'request', ts: at(1 * HOUR + 25 * MIN), requestId: 'q-merge' },
    ],
    'exports-b2': [
      { id: 'm1', type: 'request', ts: at(41 * MIN), requestId: 'q-failed' },
    ],
    'exports-lead': [
      { id: 'm1', type: 'user', ts: at(2 * DAY), text: 'Export a month of invoices as CSV and PDF. Voided invoices are included.' },
      { id: 'm2', type: 'agent', ts: at(2 * DAY - 4 * MIN), text: 'Two sprints: CSV first, then PDF on the same query. Tests are on. Agent review is off, as you set for this repository.' },
      { id: 'm3', type: 'agent', ts: at(40 * MIN), text: 'Builder 2 could not start on Buildbox. Its Codex subscription is signed out there. Builder 1 carries on with [[task:e4|BA-A01-4]].', requests: ['q-failed'] },
      { id: 'm4', type: 'agent', ts: at(39 * MIN), text: 'I cannot sign in for you, because the sign-in opens a browser. Run this in a session on Buildbox:\n\n```sh\ncodex login\n```' },
    ],
  };

  // The message board: channels per team, a leads channel per project, and direct messages.
  const channels: Channel[] = [
    { id: 'ch-console-leads', project: 'console', kind: 'leads', name: 'leads', members: ['console-lead', 'shell-lead', 'threads-lead', 'review-lead'] },
    { id: 'ch-console-shell', project: 'console', kind: 'team', team: 'console-shell', name: 'build-shell', members: ['shell-lead', 'shell-b1', 'shell-b2', 'shell-test'] },
    { id: 'ch-console-threads', project: 'console', kind: 'team', team: 'console-threads', name: 'build-threads', members: ['threads-lead', 'threads-b1', 'threads-tw'] },
    { id: 'ch-console-review', project: 'console', kind: 'team', team: 'console-review', name: 'review', members: ['review-lead', 'review-r1'] },
    { id: 'dm-shell-threads', project: 'console', kind: 'dm', name: null, members: ['shell-lead', 'threads-lead'] },
    { id: 'ch-rules-plan', project: 'rules', kind: 'team', team: 'rules-plan', name: 'planning', members: ['plan-lead', 'plan-p1', 'plan-p2', 'plan-r1'] },
    { id: 'ch-phone-design', project: 'phone', kind: 'team', team: 'phone-design', name: 'design', members: ['design-lead', 'design-d1'] },
    { id: 'ch-apiref-review', project: 'apiref', kind: 'team', team: 'apiref-review', name: 'review', members: ['apiref-rl', 'apiref-r1'] },
    { id: 'ch-exports-build', project: 'exports', kind: 'team', team: 'exports-build', name: 'build', members: ['exports-bl', 'exports-b1', 'exports-b2', 'exports-test'] },
  ];
  const post = (id: Id, channel: Id, from: Id, kind: string, action: string, text: string, msAgo: number, o: Partial<Post> = {}): Post => ({ id, channel, from, kind, action, text, ts: at(msAgo), to: [], replyTo: null, closed: false, ...o });
  const posts: Post[] = [
    post('p1', 'ch-console-leads', 'console-lead', 'decision', 'fyi', 'LS-A01-9 runs ahead of LS-A01-3. It merges on its own after a passing full run.', 50 * MIN),
    post('p2', 'ch-console-leads', 'threads-lead', 'handoff', 'needs-reply', 'Threads needs the route helper from Shell before LS-A01-22 can start. Who owns `routes.ts`?', 44 * MIN, { to: ['shell-lead'] }),
    post('p3', 'ch-console-leads', 'shell-lead', 'answer', 'fyi', 'Shell owns `routes.ts`. Builder 1 exports `threadHref` in commit 5e12347.', 41 * MIN, { replyTo: 'p2', to: ['threads-lead'] }),
    post('p4', 'ch-console-leads', 'review-lead', 'blocked', 'needs-reply', 'Review of LS-A01-4 is blocked until the Reviewer may read the trace. The owner has the approval.', 9 * MIN, { to: ['console-lead'] }),
    post('p5', 'ch-console-shell', 'shell-lead', 'note', 'fyi', 'Builder 1: LS-A01-14, the rail. Builder 2: LS-A01-15, the attention counts. Tests are written and fail on their assertions.', 40 * MIN, { to: ['shell-b1', 'shell-b2'] }),
    post('p6', 'ch-console-shell', 'shell-b1', 'note', 'fyi', 'Rail renders at 48 pixels. Shortcut next.', 31 * MIN),
    post('p7', 'ch-console-shell', 'shell-b2', 'done', 'fyi', 'LS-A01-15 committed as 4be2d65. Waiting for the owner to allow the web tests.', 12 * MIN, { replyTo: 'p5' }),
    post('p8', 'ch-console-shell', 'shell-test', 'done', 'fyi', 'LS-A01-24 check passed: reconnect test, 40 runs, 0 failures.', 8 * MIN),
    post('p9', 'ch-console-shell', 'shell-lead', 'question', 'needs-reply', 'Is the rail width a token or a literal?', 5 * MIN, { to: ['shell-b1'] }),
    post('p10', 'ch-console-threads', 'threads-lead', 'note', 'fyi', 'Builder 1: LS-A01-18. Test writer: LS-A01-19 first, the tests must fail before code is written.', 70 * MIN, { to: ['threads-b1', 'threads-tw'] }),
    post('p11', 'ch-console-threads', 'threads-tw', 'done', 'fyi', 'LS-A01-19: 9 tests written, all fail on their assertion.', 46 * MIN, { replyTo: 'p10' }),
    post('p12', 'ch-console-threads', 'threads-b1', 'blocked', 'needs-reply', 'Typecheck has not printed for 14 minutes. I may be stuck.', 10 * MIN, { to: ['threads-lead'] }),
    post('p13', 'ch-console-review', 'review-lead', 'handoff', 'needs-reply', 'Reviewer: LS-A01-16, statements 11 to 14 at 390 pixels.', 30 * MIN, { to: ['review-r1'] }),
    post('p14', 'ch-console-review', 'review-r1', 'blocked', 'needs-reply', 'Statements 13 and 14 need the last trace. Waiting for the owner.', 9 * MIN, { to: ['review-lead'], replyTo: 'p13' }),
    post('p15', 'dm-shell-threads', 'threads-lead', 'question', 'needs-reply', 'Can your Builder 1 export `threadHref` today?', 43 * MIN, { to: ['shell-lead'] }),
    post('p16', 'dm-shell-threads', 'shell-lead', 'answer', 'fyi', 'Yes. It is in 5e12347.', 41 * MIN, { replyTo: 'p15', to: ['threads-lead'] }),
    post('p20', 'ch-rules-plan', 'plan-lead', 'note', 'fyi', 'Round 3 scored: 31 points. Statement 7 is stuck and went to the owner.', 34 * MIN),
    post('p21', 'ch-rules-plan', 'plan-p1', 'note', 'fyi', 'Drafting two versions of statement 7 so either answer can land fast.', 20 * MIN),
    post('p30', 'ch-exports-build', 'exports-bl', 'blocked', 'needs-reply', 'Builder 2 errored while starting: Codex is signed out on Buildbox. BA-A01-5 waits.', 41 * MIN, { to: ['exports-lead'] }),
    post('p31', 'ch-exports-build', 'exports-b1', 'note', 'fyi', 'CSV writer handles voided invoices. Query next.', 15 * MIN),
    post('p40', 'ch-phone-design', 'design-d1', 'done', 'fyi', 'Three screens recorded: Requests, Request, Notification settings.', 4 * HOUR),
    post('p50', 'ch-apiref-review', 'apiref-rl', 'done', 'fyi', 'Round 2 clean. No blockers, no majors.', 2 * HOUR),
  ];

  // Each sample action uses the same collapsed row and detail blocks as live calls. Its verb and argument
  // stay apart for the columns of the open list.
  for (const [agent, items] of Object.entries(threads)) threads[agent] = items.flatMap((item) => item.type !== 'tools' ? [item] : (item.lines as ToolLine[]).map((line, i) => {
    const verb = { Read: 'Read', Search: 'Searched', Run: 'Ran', Edit: 'Edited', Assign: 'Assigned', Commit: 'Committed' }[line.verb] || line.verb;
    const arg = ['Read', 'Edit'].includes(line.verb) ? line.arg.split('/').pop()! : line.arg;
    return {
      id: item.id + '-' + i, type: 'tools', ts: item.ts, summary: verb + ' ' + arg, verb, arg,
      raw: line.verb, status: 'completed', details: [{ label: line.verb === 'Run' ? 'Command' : 'Input', text: line.arg }, ...(line.res ? [{ label: 'Output', text: line.res }] : [])],
    };
  }));
  threads['console-lead']!.splice(4, 0,
    { id: 'sample-edit', type: 'tools', ts: at(4 * DAY - 6 * MIN), summary: 'Edited MEMORY.md', verb: 'Edited', arg: 'MEMORY.md', raw: 'Edit', status: 'completed', details: [{ label: 'notes/MEMORY.md', kind: 'diff', text: '@@ -1 +1 @@\n-Start every team.\n+Wait for the owner to approve teams.' }] },
    { id: 'sample-write', type: 'tools', ts: at(4 * DAY - 6 * MIN), summary: 'Wrote sprint.md', verb: 'Wrote', arg: 'sprint.md', raw: 'Write', status: 'completed', details: [{ label: 'notes/sprint.md', kind: 'diff', text: '@@ -0,0 +1,2 @@\n+# Navigation\n+Build the sidebar first.' }] },
    { id: 'sample-create', type: 'tools', ts: at(4 * DAY - 6 * MIN), summary: 'Created sprint', verb: 'Created', arg: 'sprint', raw: 'mcp__lgtm__project_sprint_create', status: 'completed', details: [{ label: 'Input', text: '{"label":"LS-A01-1","name":"Navigation foundation"}' }] },
  );

  // Worst-case sample for layout checks. It loads only with `?data=worst` before the `#`.
  if (new URLSearchParams(location.search).get('data') === 'worst') {
    const sp5 = sprints.find((x) => x.id === 'sp5')!, sp8 = sprints.find((x) => x.id === 'sp8')!, ep = epics.find((x) => x.id === 'ac-board')!;
    sp5.name = 'Project board with sprints, owners, evidence, blockers and a customer-facing-status-page-integration';
    sp5.dependsOn = ['sp1', 'sp2', 'sp3', 'sp4', 'fx1', 'sp7', 'sp8'];
    ep.name = 'Board, Git, merge review and everything-that-follows-from-them';
    sp8.name = 'X'; sp8.goal = 'Find.';
    const big = requests.find((x) => x.id === 'q-large')!;
    // The command centers: a long title, a long activity, a long sprint, a long goal and a long project name.
    big.title = 'How big is a large item, in every thread, on every device, including the customer-facing-status-page-integration-preview?';
    const b1 = agents.find((x) => x.id === 'shell-b1'); if (b1) b1.activity = 'Editing packages/web/src/shell/a-very-long-folder-name-that-cannot-break/SidebarWithEveryRepositoryAndProject.tsx';
    sprints.find((x) => x.id === 'sp2')!.name = 'Thread view with long replies, drafts, and a customer-facing-status-page-integration';
    projects.find((x) => x.id === 'rules')!.name = 'Standing permission rules for every harness and every-repository-on-every-machine';
    const plan = repos.find((x) => x.id === 'lgtm')!.plan!; plan[4]!.title = 'Run agents on a second machine, a third machine, and any-number-of-machines-after-that'; plan[4]!.note = 'Waits for the client package and for the-second-machine-to-be-bought';
    for (let i = 7; i <= 18; i++) plan.push({ id: 'g' + i, title: `Sample goal ${i} of the long plan`, state: 'open' });
    // Questions: a long title with a word that cannot break, a one-letter title, a long typed answer, and a long list.
    const old = requests.find((x) => x.id === 'q-old5')!;
    big.brief = 'Should a tool result over 64 kilobytes load only on request, in every thread, on every device, including the customer-facing-status-page-integration-preview?';
    old.answer = 'Open at the latest message, remember the place only while the page stays open, and forget it when the thread is closed-or-the-agent-is-archived-or-the-project-ends.';
    requests.push({ id: 'q-w0', kind: 'question', agent: 'shell-b1', project: 'console', title: 'Y', createdAt: at(3 * DAY), status: 'answered', answer: 'N', answeredAt: at(3 * DAY - MIN) });
    for (let i = 1; i <= 24; i++) requests.push({ id: 'q-w' + i, kind: 'question', agent: i % 2 ? 'shell-lead' : 'threads-b1', project: 'console', title: `Sample question ${i} of the long list`, createdAt: at((3 + i) * DAY), status: i === 7 ? 'cancelled' : 'answered', answer: i === 7 ? 'Cancelled' : 'Yes', answeredAt: at((3 + i) * DAY - 5 * MIN) });
  }

  return {
    ...base('sample'),
    session: { status: (FRAMED && new URLSearchParams(location.hash.split('?')[1] || '').get('session')) || persist('session', 'in'), firstRun: false },
    conn: { status: 'live', lastHeard: T },
    server: { status: 'connecting', address: '', label: '', sample: false, repositoryMode: false, synced: false, fixed: false }, joining: [],
    machines, subscriptions, repos, projects, teams, agents, epics, sprints, tasks, requests, threads, channels, posts,
    expanded: { 'repo:lgtm': true, 'project:console': true, 'team:console-shell': true },
    inspecting: { console: 'feat/agent-console/shell' },
    T,
  };
}

// The parts of the store that hold no sample: the owner's preferences, the page's own state,
// and the service settings at their defaults.
function base(mode: 'sample' | 'empty' | 'live'): Pick<State, 'prefs' | 'drafts' | 'pending' | 'expanded' | 'inspecting' | 'toasts' | 'dialog' | 'phoneOffer' | 'settings' | 'harnessCatalog'> {
  return {
    harnessCatalog: createHarnessCatalog(),
    prefs: {
      theme: persist('theme', 'system'), density: persist('density', 'compact'),
      interfaceFont: persist<unknown>('interfaceFont', fontDefaults.interfaceFont) === 'system' ? 'system' : fontDefaults.interfaceFont,
      terminalFontName: normalizeTerminalFontName(persist('terminalFontName', fontDefaults.terminalFontName)),
      termFont: clampTerminalSize(persist('termFont', fontDefaults.termFont)),
      terminalLigatures: persist<unknown>('terminalLigatures', fontDefaults.terminalLigatures) === true,
      sidebarFolded: persist('sidebarFolded', false), sidebarWidth: persist('sidebarWidth', 264),
      panelWidth: persist('panelWidth', 420), panelOpen: persist('panelOpen', true), onlyNeedingYou: false,
      // The width the owner dragged the conversation to, or null for the width the page picks.
      talkWidth: persist<number | null>('talkWidth', null),
      // The width the owner dragged a view's own list to, or null for each view's own width.
      listWidth: persist<number | null>('listWidth', null),
      // Whether a view's own list on the far right is shown.
      listOpen: persist('listOpen', true),
      // Whether the terminal panel is open under a project's view.
      termOpen: persist('termOpen', false),
      // The widgets that the owner hid, placed and widened on the command center. A project's command center is its repository's.
      repoCenterHidden: persist<string[]>('repoCenterHidden', []),
      repoCenterOrder: persist<string[]>('repoCenterOrder', []),
      repoCenterWide: persist<Record<string, boolean>>('repoCenterWide', {}),
      // Whether the folded sidebar slides over the page when the pointer is at the window's left edge.
      peek: persist('peek', true),
      // The projects the owner pinned, in the order they were pinned. The mock starts with two.
      pinned: persist<Id[]>('pinned', mode === 'sample' ? ['console', 'phone'] : []),
    },
    drafts: mode === 'empty' ? Object.create(null) : composerDrafts(mode === 'sample' ? 'mock' : 'live', FRAMED),
    pending: {}, expanded: {}, inspecting: {}, toasts: [], dialog: null, phoneOffer: mode === 'sample' ? persist<string | null>('phoneOffer', 'open') : null,
    settings: {
      ntfyServer: '', ntfyTopic: '', ntfyToken: '', tokenSet: false, ntfyEnabled: false, email: { enabled: false, tokenSet: false },
      webEnabled: true, port: 8787, checkIn: 15, proxyMode: false, publicAddress: '',
      stallWatch: true, standingRules: false, capacityBackoff: 5, crashRetries: 1, teamIdle: 60,
      removeCredits: false, gitModel: 'Haiku 5.5',
      notifyOn: { question: true, approval: true, merge: true, failed: true, sprint: false },
      quiet: { on: false, from: '22:00', to: '07:00', timeZone: 'UTC', failed: true },
      defaultHarness: 'claude', defaultModel: 'Sonnet 5.5', defaultEffort: 'Medium', defaultPermission: 'Automatic review',
      needToKnow: false, stallAssigned: 5, stallWorker: 10, stallLead: 20, autoNudge: true, replaceAfter: 3, capacityRetries: 12,
      workflowPath: '~/.lgtm', maxRounds: 6, testsDefault: true, reviewDefault: true,
      version: '', commit: '', dataFolder: '',
    },
  };
}

// The initial store for discovery and for the legacy engine. Their records arrive through
// the selected connection.
export function emptyState(): Omit<State, SeededSlices> {
  return {
    ...base(live.on ? 'live' : 'empty'),
    session: { status: 'checking', firstRun: false },
    conn: { status: 'reconnecting', lastHeard: Date.now() },
    server: { status: 'ready', address: '', label: '', sample: false, repositoryMode: false, synced: true, fixed: true }, joining: [],
    machines: [], subscriptions: [], repos: [], projects: [], teams: [], agents: [], epics: [], sprints: [], tasks: [], requests: [],
    threads: {}, channels: [], posts: [],
    T: Date.now(),
  };
}

// ---- reads -----------------------------------------------------------------
export const byId = <T extends { id: Id }>(list: readonly T[], id: Id | null | undefined): T | undefined => list.find((x) => x.id === id);
// The reads below return the record, or undefined when no record has the id, as find() does.
// The sample always has the record a screen asks for, so they are typed as found.
export function repoOf(s: State, p: Project): Repo {
  const repo = byId(s.repos, p.repo);
  if (!repo && p.removedRepositoryName) {
    return { id: p.repo, name: p.removedRepositoryName, main: '', prefix: '', folders: {} };
  }
  return repo!;
}
// ---- the main checkout of a repository ----------------------------------------------
// A repository has a main checkout on its base branch, and a repository agent that works there.
// Files, Git, the Browser page and the map read a project. The main checkout is given to them as
// a project whose id is "repository:" and the repository's id, so one screen serves both.
export const MAIN = 'repository:';
export const isMain = (p: Project | null | undefined): boolean => !!p && p.id.startsWith(MAIN);
export function mainOf(_s: State, r: Repo): Project {
  const machine = Object.keys(r.folders)[0] || '';
  return { id: MAIN + r.id, repo: r.id, name: r.name, prefix: '', goal: r.description || '', stage: 'Main checkout', phase: '', branch: r.main, folder: r.folders[machine] || '', machine, lead: r.agent || '', createdAt: 0 };
}
/** The first part of every address of a project, or of a repository for its main checkout. */
export const placePath = (p: Project): string => (isMain(p) ? '/r/' + p.repo : '/p/' + p.id);
export const projectOf = (s: State, id: Id | null | undefined): Project => {
  if (id && id.startsWith(MAIN)) { const r = byId(s.repos, id.slice(MAIN.length)); if (r) return mainOf(s, r); }
  const p = byId(s.projects, id);
  if (p || !id) return p!;
  // On a server the repository's own project is the repository's main checkout, as in the sample.
  const repo = byId(s.repos, repositoryOfProject(s, id));
  return repo ? mainOf(s, repo) : p!;
};
export const agentOf = (s: State, id: Id | null | undefined): Agent => (byId(s.agents, id) ?? s.chatAgents?.get(id ?? ''))!;
export const teamOf = (s: State, id: Id | null | undefined): Team => byId(s.teams, id)!;
// A team the engine named keeps its own name. A team without one is named by its stage and area.
export function teamName(team: Team | null | undefined): string {
  if (!team) return '';
  if (team.name) return team.name;
  const stage = team.stage === 'Plan' ? tx('data.team_name.planning') : stageWord(team.stage);
  return team.area ? tx('data.team_name.with_area', { stage, area: team.area }) : tx('data.team_name.without_area', { stage });
}
export const teamsOf = (s: State, pid: Id): Team[] => s.teams.filter((t) => t.project === pid);
export { agentsOfProject, agentsOfTeam, workerArchive } from './worker-history';
export const leadOf = (s: State, p: Project): Agent => agentOf(s, p.lead);
// Whether a model takes an effort setting.
export const hasEffort = (harness: string, model: string): boolean => !(HARNESSES[harness]?.noEffort || []).includes(model);
export const harnessOfModel = (m: string): string | undefined => Object.keys(HARNESSES).find((h) => HARNESSES[h]!.models.includes(m));
// The kinds of work a project assigns to a harness, a model and an effort.
export const WORK_KINDS = ['Plan', 'Build', 'Review', 'Test'];
// The table the project lead proposes, from the harnesses the owner has signed in to.
export interface Assignment { harness: string; model: string; effort: string | null }
export function proposeAssignment(s: State): Record<string, Assignment> {
  const on = new Set(s.subscriptions.filter((x) => usableSubscription(x) && x.enabled).map((x) => x.harness));
  const c = on.has('claude'), x = on.has('codex');
  const pick = (h: string, m: string, e: string): Assignment => ({ harness: h, model: m, effort: hasEffort(h, m) ? e : null });
  const fallback = c ? 'claude' : x ? 'codex' : 'claude';
  const best = (prefer: string): 'claude' | 'codex' => (prefer === 'codex' && x) ? 'codex' : (prefer === 'claude' && c) ? 'claude' : fallback;
  const M = { claude: { top: 'Fable 5.2', mid: 'Opus 5.5', low: 'Sonnet 5.5' }, codex: { top: 'GPT-6.1 Sol', mid: 'GPT-6.1 Sol', low: 'GPT-6 Luna' } };
  return {
    Plan: pick(best('claude'), M[best('claude')].top, 'High'),
    Build: pick(best('codex'), M[best('codex')].mid, 'Medium'),
    Review: pick(best('claude'), M[best('claude')].mid, 'High'),
    Test: pick(best('codex'), M[best('codex')].low, 'Medium'),
  };
}
export const sprintsOf = (s: State, pid: Id): Sprint[] => s.sprints.filter((x) => x.project === pid);
export const epicsOf = (s: State, pid: Id): Epic[] => s.epics.filter((x) => x.project === pid);
export const tasksOfSprint = (s: State, sid: Id): Task[] => s.tasks.filter((t) => t.sprint === sid);
export const tasksOfTeam = (s: State, tid: Id): Task[] => s.tasks.filter((t) => t.team === tid);
export const machineOf = (s: State, id: Id | null | undefined): Machine => byId(s.machines, id)!;
export const subOf = (s: State, id: Id | null | undefined): Subscription | undefined => byId(s.subscriptions, id);
export const subLabel = (s: State, id: Id | null | undefined): string => { const x = subOf(s, id); return x ? tx('data.subscription.with_harness', { harness: HARNESSES[x.harness]!.name, name: x.name }) : tx('data.subscription.missing'); };

// What an agent is called in a sentence, with its team when that helps.
export function agentLabel(s: State, a: Agent | null | undefined, { withTeam = false } = {}): string {
  if (!a) return tx('data.agent_label.unknown');
  // A server's agent names its team, whose record the screens of a server read from the team watch instead.
  const t = withTeam && a.team ? byId(s.teams, a.team) : undefined;
  if (!t) return a.name;
  return t.area ? tx('data.agent_label.with_team', { name: a.name, team: t.area }) : a.name;
}
export const roleIcon = (a: Agent): string => (a.role === 'team-lead' ? 'flag' : (ROLES[a.role] || ROLES.builder!).icon);
export const roleLabel = (a: Agent): string => (ROLES[a.role] || ROLES.builder!).label;

// Order used by Home and the bell: errored starts first, then the longest wait.
export const byAttention = (a: Request, b: Request): number => (a.kind === 'failed' ? 0 : 1) - (b.kind === 'failed' ? 0 : 1) || a.createdAt - b.createdAt;
export interface RequestFilter { project?: Id; agent?: Id; team?: Id | null; kind?: string }
export function openRequests(s: State, filter: RequestFilter = {}, includeHeld = false): Request[] {
  return s.requests.filter((r) => r.status === 'open' && (!r.heldBy || includeHeld && live.on && r.kind === 'approval' && r.canAnswer)
    && !(byId(s.projects, r.project) || { archived: false }).archived
    && (!filter.project || r.project === filter.project)
    && (!filter.agent || r.agent === filter.agent)
    && (!filter.team || (byId(s.agents, r.agent) || { team: null }).team === filter.team)
    && (!filter.kind || r.kind === filter.kind)).sort(byAttention);
}
export const answerableRequests = (s: State, filter: RequestFilter = {}): Request[] => openRequests(s, filter, true);
export function proposalRoute(project: Id, number: number): string {
  return `/p/${project}/end-result?proposal=${number}`;
}
export function importRetries(s: State, p: Project): Sprint[] {
  return s.server.agentMode && p.kind === 'import' && !p.archived && !p.archiving
    ? s.sprints.filter(sp => sp.project === p.id && sp.phaseId === 'paused') : [];
}
export function pendingProposals(s: State, p: Project): number[] {
  return s.server.agentMode && !p.archived && !p.archiving ? s.pendingProposals?.get(p.id) ?? [] : [];
}
// Combine only for navigation. Answer forms and agent controls must only see actual requests.
// A proposal has no creation timestamp in the contract. Show its destination instead of an age.
export function ownerDecisions(s: State, project?: Id): Request[] {
  const requests = answerableRequests(s, project ? { project } : {});
  const retries = s.projects.flatMap(p => project && p.id !== project ? [] : importRetries(s, p).map((sp): Request => ({
    id: `retry:${sp.id}`, project: p.id, agent: p.lead, kind: 'approval', status: 'open', sprint: sp.id,
    title: `Retry review of ${sp.name}?`, importRetry: true, createdAt: 0,
  })));
  const proposals = s.projects.flatMap(p => project && p.id !== project ? [] : pendingProposals(s, p).map((number): Request => ({
    id: `proposal:${p.id}:${number}`, project: p.id, agent: p.lead, kind: 'approval', status: 'open',
    title: `Review proposal ${number}`, proposalNumber: number, createdAt: 0,
  })));
  return [...retries, ...proposals, ...requests];
}
export const requestsOfTask = (s: State, tid: Id): Request[] => s.requests.filter((r) => r.task === tid && r.status === 'open');
// ---- moving a sprint between lanes ---------------------------------------------
// A lane has a stage, and a sprint that enters the lane gets a team of that stage.
export const LANE_STAGE: Record<string, string | null> = { Backlog: null, Planned: 'Plan', 'In progress': 'Build', Review: 'Review', Done: null };
export const LANE_PHASE: Record<string, string> = { Backlog: 'Plan', Planned: 'Plan', 'In progress': 'Build', Review: 'Review', Done: 'Hand over' };
// The button that moves a sprint into a lane names what the move starts.
export const LANE_VERB: Record<string, string> = { Planned: tx('data.lane_action.start_planning'), 'In progress': tx('data.lane_action.start_building'), Review: tx('data.lane_action.send_to_review'), Done: tx('data.lane_action.mark_done') };
// What one lane needs before a sprint may enter it. On the sprint page a met need reads `text`
// and an unmet one reads `lack`. `short` is the word on the board, and `miss` is the sentence in
// the question before a forced move.
export interface LaneNeed { sprint?: Sprint; text: string; lack: string; short: string; miss: string; met: boolean }
function laneNeeds(s: State, sp: Sprint, lane: string): LaneNeed[] {
  if (lane === 'In progress') return [
    ...sp.dependsOn.map((id) => byId(s.sprints, id)).filter((x): x is Sprint => !!x).map((x) => ({ sprint: x, text: tx('data.lane_need.text_done'), lack: tx('data.lane_need.lack_not_done'), short: x.label, miss: tx('data.lane_need.dependency_not_done', { label: x.label, name: x.name }), met: x.column === 'Done' })),
    { text: tx('data.lane_need.text_plan_approved'), lack: tx('data.lane_need.lack_plan_not_approved'), short: tx('data.lane_need.short_an_approved_plan'), miss: tx('data.lane_need.miss_the_plan_is_not_approved'), met: sp.plan?.state === 'Approved' }];
  if (lane === 'Review') { const pr = sprintProgress(s, sp); return [
    { text: tx('data.lane_need.text_every_task_done'), lack: pr.total ? tx('data.lane_need.tasks_left', { left: pr.total - pr.done, total: pr.total }) : tx('data.lane_need.no_tasks'), short: tx('data.lane_need.short_every_task_done'), miss: pr.total ? tx('data.lane_need.tasks_not_done', { left: pr.total - pr.done, total: pr.total }) : tx('data.lane_need.it_has_no_tasks'), met: pr.total > 0 && pr.done === pr.total },
    { text: tx('data.lane_need.text_full_test_run_passed'), lack: tx('data.lane_need.lack_no_passing_full_test_run'), short: tx('data.lane_need.short_a_passing_full_run'), miss: tx('data.lane_need.miss_the_full_test_run_has_not_passed'), met: !!sp.evidence?.tests }]; }
  if (lane === 'Done') return [
    { text: tx('data.lane_need.text_review_clean'), lack: tx('data.lane_need.lack_review_not_clean'), short: tx('data.lane_need.short_a_clean_review'), miss: tx('data.lane_need.miss_the_review_is_not_clean'), met: !!sp.evidence?.review },
    { text: tx('data.lane_need.text_merged'), lack: tx('data.lane_need.lack_not_merged'), short: tx('data.lane_need.short_the_merge'), miss: tx('data.lane_need.miss_the_work_is_not_merged'), met: !!sp.evidence?.merged }];
  return [];
}
// The needs of every lane between where the sprint is and where it goes. A move back needs nothing.
export function moveNeeds(s: State, sp: Sprint, lane: string): LaneNeed[] { const a = COLUMNS.indexOf(sp.column), b = COLUMNS.indexOf(lane); return b <= a ? [] : COLUMNS.slice(a + 1, b + 1).flatMap((c) => laneNeeds(s, sp, c)); }
export const nextLane = (sp: Sprint): string | null => COLUMNS[COLUMNS.indexOf(sp.column) + 1] || null;
export const requestsOfSprint = (s: State, sid: Id): Request[] => { const ids = new Set<Id | undefined>(tasksOfSprint(s, sid).map((t) => t.id)); return s.requests.filter((r) => r.status === 'open' && (r.sprint === sid || ids.has(r.task))); };

// The open questions of a project's Define record wait for the owner like requests do.
export const defineQuestions = (s: State, pid: Id): number => ((s.define?.[pid]?.questions || []) as { status: string }[]).filter((q) => q.status === 'open').length;
// The dot and the short words for an agent, from its state and its open requests.
/** The word of what a living agent waits for: its oldest open request, or else the dialog of its program in its terminal
 * as a question (issue 1931). Null when it waits for neither. */
export function agentWaitWord(s: State, a: Agent): string | null {
  if (a.state === 'stopped' || a.state === 'failed') return null;
  const need = openRequests(s, { agent: a.id })[0];
  if (need) return KIND_LABEL[need.kind] ?? null;
  return a.dialog !== undefined ? KIND_LABEL.question! : null;
}
/** Where the terminal of an agent shows: the repository of a repository's own project, or else the agent's project. */
export function agentTerminalPlace(s: State, a: Agent): { repositoryId: Id } | { projectId: Id } {
  const repo = a.role === 'repository-agent' && typeof (a as Agent & { repo?: unknown }).repo === 'string'
    ? (a as Agent & { repo: Id }).repo : a.project.startsWith(MAIN) ? a.project.slice(MAIN.length) : repositoryOfProject(s, a.project);
  return repo ? { repositoryId: repo } : { projectId: a.project };
}
export function agentStatus(s: State, a: Agent): Status {
  const open = openRequests(s, { agent: a.id });
  const need = open[0];
  const needWord = need ? KIND_LABEL[need.kind] : null;
  if (a.crashed) return { dot: 'failed', word: a.activity || tx('data.agent_status.crashed'), tone: 'error' };
  if (a.state === 'failed') return { dot: 'failed', word: tx('data.agent_status.errored_start'), tone: 'error' };
  if (a.state === 'stopped') return need ? { dot: 'stopped waiting', word: tx('data.agent_status.stopped_with_request', { request: String(needWord) }), tone: 'warn' } : { dot: 'stopped', word: tx('data.agent_status.stopped'), tone: null };
  if (need) return { dot: 'waiting', word: needWord!, tone: 'warn' };
  // A dialog of the program in the agent's terminal waits for the owner like a question (issue 1931).
  if (a.dialog !== undefined) return { dot: 'waiting', word: KIND_LABEL.question!, tone: 'warn' };
  if (a.role === 'project-lead' && (s.pendingProposals?.get(a.project)?.length || s.sprints.some(sp => sp.project === a.project && sp.phaseId === 'paused' && projectOf(s, a.project)?.kind === 'import'))) return { dot: 'waiting', word: tx('chats.waiting'), tone: 'warn' };
  if (a.role === 'project-lead' && defineQuestions(s, a.project)) return { dot: 'waiting', word: 'Question', tone: 'warn' };
  if (a.role === 'project-lead' || a.role === 'team-lead') {
    const scope = a.role === 'project-lead' ? openRequests(s, { project: a.project }) : openRequests(s, { team: a.team });
    if (scope.length) return { dot: 'waiting', word: tx('data.agent_status.waiting_on_requests', { count: scope.length }), tone: 'warn' };
  }
  if (a.state === 'working') return { dot: 'working pulse', word: a.stalled ? 'May be stuck' : 'Working', tone: a.stalled ? 'warn' : null };
  if (a.state === 'starting') return { dot: 'starting', word: 'Starting', tone: null };
  if (a.state === 'paused') return { dot: 'paused', word: 'Paused', tone: null };
  return { dot: 'idle', word: 'Idle', tone: null };
}
export function projectStatus(s: State, p: Project): Status {
  if (p.archived) return { word: tx('data.project_status.archived'), tone: null };
  if (p.archiving) return { word: tx('data.project_status.archiving'), tone: 'warn' };
  const n = answerableRequests(s, { project: p.id }).length + defineQuestions(s, p.id);
  const decisions = pendingProposals(s, p).length + importRetries(s, p).length;
  if (decisions) return { word: tx('chats.waiting'), tone: 'warn', n: decisions + n };
  if (n) return { word: tx('data.project_status.open_requests', { count: n }), tone: 'warn', n };
  const working = agentsOfProject(s, p.id).some((a) => a.state === 'working');
  if (!working) return { word: tx('data.project_status.idle'), tone: null };
  return { word: ({ Design: tx('data.project_status.designing'), Plan: tx('data.project_status.planning'), Build: tx('data.project_status.building'), Review: tx('data.project_status.reviewing'), 'Hand over': tx('data.project_status.handing_over') } as Record<string, string>)[p.stage] || tx('data.project_status.working'), tone: 'ok' };
}
export function sprintProgress(s: State, sp: Sprint): { total: number; done: number; active: number } {
  const ts = tasksOfSprint(s, sp.id);
  return { total: ts.length, done: ts.filter((t) => t.state === 'done').length, active: ts.filter((t) => t.state === 'active' || t.state === 'review').length };
}
export const threadOf = (s: State, aid: Id): ThreadItem[] => s.threads[aid] || (live.on ? [] : (s.threads[aid] = []));
/**
 * The repository whose own project this is, on a server. The repository agent leads that project, and its workers
 * belong to it. The project has no page of its own: the repository's page is its place.
 */
export const repositoryOfProject = (s: State, projectId: Id): Id | undefined =>
  (s.agents.find((a) => a.role === 'repository-agent' && a.project === projectId) as (Agent & { repo?: Id }) | undefined)?.repo;
const projectConversationPath = (projectId: Id, agentId?: Id): string =>
  `/p/${encodeURIComponent(projectId)}/conversation${agentId ? '/' + encodeURIComponent(agentId) : ''}`;

export function legacyChatPath({ parts, query }: Route): string | undefined {
  const [scope, projectId, view, agentId] = parts;
  if (scope !== 'p' || !projectId || view !== 'chat' || parts.length > 4) return;
  const search = query.toString();
  return projectConversationPath(projectId, agentId) + (search ? '?' + search : '');
}

export const routeForAgent = (s: State, a: Agent): string => {
  const chat = s.chatAgents?.get(a.id);
  if (chat) {
    if (!chat.project) {
      const { path, query } = parseRoute();
      query.delete('req');
      query.set('studioChat', chat.chatId);
      return path + '?' + query;
    }
    const repo = repositoryOfProject(s, chat.project);
    return (repo ? '/r/' + repo : '/p/' + chat.project) + '/chats/' + encodeURIComponent(chat.chatId);
  }
  if (a.project.startsWith(MAIN)) return '/r/' + a.project.slice(MAIN.length);
  const repo = repositoryOfProject(s, a.project);
  return repo ? '/r/' + repo : projectConversationPath(a.project, a.id);
};
/** The address of a task: it opens inside the Tasks tab of its sprint. */
export const taskPath = (t: Task): string => `/p/${t.project}/sprint/${t.sprint}/tasks/${t.id}`;
/** The address of a task that is known only by its id. A task that does not exist gets the address that says so. */
export const taskPathById = (pid: Id, id: Id): string => { const t = store.state?.tasks.find((x) => x.id === id); return t ? taskPath(t) : `/p/${pid}/task/${id}`; };
// A request in the thread of the agent that made it.
// A request of the repository agent, or of one of its workers, opens on the repository's page.
export const threadRouteForRequest = (s: State, r: Request): string => {
  const chat = s.chatAgents?.get(r.agent);
  if (chat) return routeForAgent(s, chat) + (chat.project ? '?' : '&') + new URLSearchParams({ req: r.id });
  const repo = repositoryOfProject(s, r.project);
  return (repo ? `/r/${repo}` : projectConversationPath(r.project, r.agent)) + '?' + new URLSearchParams({ req: r.id });
};
// One question in the Questions view of its project. The view is on only where the shell has it,
// which is the mock. Elsewhere a question's card still opens its details in place.
export const questionsView = { on: false };
// A server question without a header uses its whole body as the document title.
// Keep that body available to the answer form and search, and limit only the navigation preview.
export function requestLabel(r: Request): string {
  if (r.kind !== 'question' || r.title !== r.body) return r.title;
  const line = r.title.trim().replace(/\s+/g, ' ');
  const words = line.split(' ', 7).join(' ');
  const short = Array.from(words).slice(0, 42).join('');
  return short === line ? short : short.trimEnd() + '…';
}
export const questionRoute = (r: Request): string => `/p/${r.project}/questions/${r.id}`;
// A question and an approval both have a page in the Questions view. Other requests do not.
export const inQuestionsView = (r: Request): boolean => !r.importRetry && r.proposalNumber === undefined && questionsView.on && (r.kind === 'question' || r.kind === 'approval') && !(r.status === 'open' && r.heldBy);
// Where a link to a request leads. A question or an approval opens in the Questions view,
// wherever the link is. One that a lead holds for its team, and every other request, opens
// in the asking agent's thread.
export const routeForRequest = (s: State, r: Request): string => r.importRetry ? `/p/${r.project}/end-result` : r.proposalNumber !== undefined ? proposalRoute(r.project, r.proposalNumber) : (inQuestionsView(r) ? questionRoute(r) : threadRouteForRequest(s, r));
export const taskByLabel = (s: State, pid: Id, label: string): Task | undefined => s.tasks.find((t) => t.project === pid && t.label === label);
