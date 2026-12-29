import { ImportStatus } from '@lgtm/api/projects';
import type { ServerRequest } from './server/requests';
import { desktopSite } from './desktop';
import { agentsOfProject } from './worker-history';
import { t as tx } from './texts';
// The records of the page, and the functions that read them.
// Agents have no personal names: an agent is known by its role and its team.
import { persist, store, parseRoute } from './lib';
import { clampTerminalSize, fontDefaults, normalizeTerminalFontName } from './font-preferences';
import type {
  Agent, Harness, Id, Machine, Prefs, Project, Repo, Request, Sprint, State, Status, Task, Team, Deliverable,
} from './types';

/** The share of an agent's context window from which every place that shows it turns amber (issue 1551). */
export const CONTEXT_WARN_PERCENT = 80;
/** The share of an account's limit from which every usage meter turns amber. The server's warning uses the same share. */
export const USAGE_WARN_PERCENT = 90;

const T = Date.now();

// ---- vocabulary ------------------------------------------------------------
export const STAGES = ['Define', 'Design', 'Plan', 'Build', 'Review', 'Hand over'];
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
export const HARNESS_ORDER: readonly string[] = ['claude', 'codex', 'antigravity', 'cursor', 'opencode'];

function createHarnessCatalog(): Record<string, Harness> {
  return {
    claude: { name: 'Claude Code', models: ['Fable 5.2', 'Opus 5.5', 'Sonnet 5.5', 'Haiku 5.5'], efforts: ['Low', 'Medium', 'High', 'Max'], noEffort: ['Haiku 5.5'], runMode: 'ACP' },
    codex: { name: 'Codex', models: ['GPT-6.1 Sol', 'GPT-6 Luna'], efforts: ['Low', 'Medium', 'High'], noEffort: [], runMode: 'ACP', levels: [1, 3, 4, 5] },
    antigravity: { name: 'Antigravity CLI', models: ['Gemini 4 Hydrogen'], efforts: ['Low', 'Medium', 'High', 'Extra high'], noEffort: [], runMode: 'ACP' },
    opencode: { name: 'OpenCode', models: [], efforts: [], noEffort: [], runMode: 'ACP' },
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
 * and the server or the client refuses a level that the harness does not offer. `highest` is the level that the profile
 * of a running agent and its place in the workflow allow, and 0 or nothing when they set none.
 */
export function permissionModesOf(levels: readonly number[] | undefined, highest?: number): string[] {
  return PERMISSION_MODES.filter((_, index) => (!levels?.length || levels.includes(index + 1)) && (!highest || index < highest));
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

// The parts of the store that hold no sample: the owner's preferences, the page's own state,
// and the service settings at their defaults.
function base(): Pick<State, 'prefs' | 'drafts' | 'expanded' | 'inspecting' | 'toasts' | 'dialog' | 'settings' | 'harnessCatalog'> {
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
      projectCenter: persist<Prefs['projectCenter']>('projectCenter', null),
      repoCenterHidden: persist<string[]>('repoCenterHidden', []),
      repoCenterOrder: persist<string[]>('repoCenterOrder', []),
      repoCenterWide: persist<Record<string, boolean>>('repoCenterWide', {}),
      // Whether the folded sidebar slides over the page when the pointer is at the window's left edge.
      // The projects the owner pinned, in the order they were pinned.
      pinned: persist<Id[]>('pinned', []),
    },
    drafts: Object.create(null),
    expanded: {}, inspecting: {}, toasts: [], dialog: null,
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
export function emptyState(): State {
  return {
    ...base(),
    session: { status: 'checking', firstRun: false },
    conn: { status: 'reconnecting', lastHeard: Date.now() },
    server: { status: 'ready', address: '', label: '', synced: true, fixed: true }, joining: [],
    machines: [], subscriptions: [], repos: [], projects: [], teams: [], agents: [], epics: [], sprints: [], tasks: [], requests: [],
    threads: {}, channels: [], posts: [], notifications: [], ui: {}, gitUi: {},
    usage: { rows: [], limits: {}, review: { ranAt: 0, findings: [] } },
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
  if (!repo && p.withoutRepository) return { id: '', name: tx('app.project_tree.no_repository'), main: '', prefix: '', folders: {} };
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
export const sprintsOf = (s: State, pid: Id): Sprint[] => s.sprints.filter((x) => x.project === pid);
export const tasksOfSprint = (s: State, sid: Id): Task[] => s.tasks.filter((t) => t.sprint === sid);
export const tasksOfTeam = (s: State, tid: Id): Task[] => s.tasks.filter((t) => t.team === tid);
/** Whether the person sits at this machine. Only the desktop knows its computer, and Personal runs its server there. */
export const isThisComputer = (s: State, m: Machine): boolean =>
  desktopSite() === 'personal' ? m.role === 'master' : !!s.computer?.runnerId && m.id === s.computer.runnerId;
export const machineOf = (s: State, id: Id | null | undefined): Machine => byId(s.machines, id)!;

// What an agent is called in a sentence, with its team when that helps.
export function agentLabel(s: State, a: Agent | null | undefined, { withTeam = false } = {}): string {
  if (!a) return tx('data.agent_label.unknown');
  const t = withTeam && a.team ? byId(s.teams, a.team) : undefined;
  const team = t?.area ?? t?.name;
  return team ? tx('data.agent_label.with_team', { name: a.name, team }) : a.name;
}
export const roleIcon = (a: Agent): string => (a.role === 'team-lead' ? 'flag' : (ROLES[a.role] || ROLES.builder!).icon);
export const roleLabel = (a: Agent): string => (ROLES[a.role] || ROLES.builder!).label;

// Order used by Home and the bell: errored starts first, then the longest wait.
export const byAttention = (a: Request, b: Request): number => (a.kind === 'failed' ? 0 : 1) - (b.kind === 'failed' ? 0 : 1) || a.createdAt - b.createdAt;
export interface RequestFilter { project?: Id; agent?: Id; team?: Id | null; kind?: string }
export function openRequests(s: State, filter: RequestFilter = {}, includeHeld = false): ServerRequest[] {
  return s.requests.filter((r) => r.status === 'open' && (!r.heldBy || false)
    && !(byId(s.projects, r.project) || { archived: false }).archived
    && (!filter.project || r.project === filter.project)
    && (!filter.agent || r.agent === filter.agent)
    && (!filter.team || (byId(s.agents, r.agent) || { team: null }).team === filter.team)
    && (!filter.kind || r.kind === filter.kind)).sort(byAttention);
}
export const answerableRequests = (s: State, filter: RequestFilter = {}): ServerRequest[] => openRequests(s, filter, true);
/** Where the requirements of a project stand: the Deliverables of an import, and the End result of any other project. */
export function resultRoute(project: Id): string {
  return `/p/${project}/` + (byId(store.state.projects, project)?.kind === 'import' ? 'deliverables' : 'end-result');
}
export function proposalRoute(project: Id, number: number): string {
  return `${resultRoute(project)}?proposal=${number}`;
}
/** The server takes decisions about an import until it ends. */
export function importActive(p: Project): boolean {
  return p.kind === 'import' && !p.archived && !p.archiving && !p.importEndRequested
    && (!p.importStatus || p.importStatus === ImportStatus.IN_PROGRESS);
}
export function importRetries(s: State, p: Project): Sprint[] {
  return importActive(p)
    ? s.sprints.filter(sp => sp.project === p.id && sp.phaseId === 'paused') : [];
}
export function pendingProposals(s: State, p: Project): number[] {
  const pending = s.pendingProposals?.get(p.id);
  if (!pending || p.archived || p.archiving) return [];
  // In Define, the owner decides about the proposals of an import after the lead confirmed the draft.
  if (p.kind === 'import' && (!importActive(p) || pending.phaseId === 'define' && !p.importScopeReady)) return [];
  return pending.numbers;
}
/** The step of an import that the owner takes on the page of its deliverables. One approval also saves the decisions about
 * the proposals, so it stands alone only without them. A delivery that works leaves its phase in the same write, so an
 * import that is still in it needs the owner. */
export function importStep(s: State, p: Project): 'approval' | 'delivery' | undefined {
  const stage = s.stages?.get(p.id);
  if (!stage || !importActive(p)) return undefined;
  if (stage.phaseId === 'delivery') return 'delivery';
  return stage.unagreed && (stage.phaseId !== 'define' || p.importScopeReady) && !pendingProposals(s, p).length ? 'approval' : undefined;
}
/** A decision has a page of its own, and the contract gives it no time. Another request opens in place. */
export const isDecision = (r: Request): boolean => r.proposalNumber !== undefined || !!r.importRetry || !!r.importStep;
// Combine only for navigation. Answer forms and agent controls must only see actual requests.
// A proposal has no creation timestamp in the contract. Show its destination instead of an age.
export function ownerDecisions(s: State, project?: Id): Request[] {
  const requests = answerableRequests(s, project ? { project } : {});
  const retries = s.projects.flatMap(p => project && p.id !== project ? [] : importRetries(s, p).map((sp): Request => ({
    id: `retry:${sp.id}`, project: p.id, agent: p.lead, kind: 'approval', status: 'open', sprint: sp.id,
    title: `Retry review of ${deliverableText(sprintDeliverable(s, sp))}?`, importRetry: true, createdAt: 0,
  })));
  const proposals = s.projects.flatMap(p => project && p.id !== project ? [] : pendingProposals(s, p).map((number): Request => ({
    id: `proposal:${p.id}:${number}`, project: p.id, agent: p.lead, kind: 'approval', status: 'open',
    title: deliverableLabel(s, p.id, number) ?? `Review proposal ${number}`, proposalNumber: number, createdAt: 0,
  })));
  const steps = s.projects.flatMap((p): Request[] => {
    const step = project && p.id !== project ? undefined : importStep(s, p);
    const count = sprintsOf(s, p.id).length;
    return step ? [{ id: `${step}:${p.id}`, project: p.id, agent: p.lead, kind: step === 'delivery' ? 'merge' : 'approval', status: 'open',
      title: step === 'delivery' && count ? tx('import_plan.deliver', { count }) : tx('import_center.review.button'), importStep: step, createdAt: 0 }] : [];
  });
  return [...retries, ...steps, ...proposals, ...requests];
}
/** The number and the short title of the deliverable that a statement names, in the words of the approval. */
const deliverableLabel = (s: State, project: Id, statement: number): string | undefined => {
  const d = s.deliverables?.get(project)?.[statement];
  return d && deliverableText(d);
};
/** The deliverable that a sprint of an import builds. It keeps its title when the sprint gets another name. */
export const sprintDeliverable = (s: State, sp: Sprint): Deliverable =>
  Object.values(s.deliverables?.get(sp.project) ?? {}).find((d) => d.number === sp.number) ?? { number: sp.number, title: sp.name };
const deliverableText = (d: Deliverable): string => `${d.number} · ${d.title}`;
// ---- moving a sprint between lanes ---------------------------------------------
export const requestsOfSprint = (s: State, sid: Id): ServerRequest[] => { const ids = new Set<Id | undefined>(tasksOfSprint(s, sid).map((t) => t.id)); return s.requests.filter((r) => r.status === 'open' && (r.sprint === sid || ids.has(r.task))); };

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
  if (a.state === 'stopped' && a.finished && !need) return { dot: 'stopped', word: tx('team_run.finished'), tone: null };
  if (a.state === 'stopped') return need ? { dot: 'stopped waiting', word: tx('data.agent_status.stopped_with_request', { request: String(needWord) }), tone: 'warn' } : { dot: 'stopped', word: tx('data.agent_status.stopped'), tone: null };
  if (need) return { dot: 'waiting', word: needWord!, tone: 'warn' };
  // A dialog of the program in the agent's terminal waits for the owner like a question (issue 1931).
  if (a.dialog !== undefined) return { dot: 'waiting', word: KIND_LABEL.question!, tone: 'warn' };
  const led = a.role === 'project-lead' && projectOf(s, a.project);
  if (led && (pendingProposals(s, led).length || importRetries(s, led).length)) return { dot: 'waiting', word: tx('chats.waiting'), tone: 'warn' };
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
  const n = answerableRequests(s, { project: p.id }).length;
  const decisions = pendingProposals(s, p).length + importRetries(s, p).length + (importStep(s, p) ? 1 : 0);
  if (decisions) return { word: tx('chats.waiting'), tone: 'warn', n: decisions + n };
  if (n) return { word: tx('data.project_status.open_requests', { count: n }), tone: 'warn', n };
  if (p.runWord) return p.runWord;
  const working = agentsOfProject(s, p.id).some((a) => a.state === 'working');
  if (!working) return { word: tx('data.project_status.idle'), tone: null };
  return { word: ({ Design: tx('data.project_status.designing'), Plan: tx('data.project_status.planning'), Build: tx('data.project_status.building'), Review: tx('data.project_status.reviewing'), 'Hand over': tx('data.project_status.handing_over') } as Record<string, string>)[p.stage] || tx('data.project_status.working'), tone: 'ok' };
}
export function sprintProgress(s: State, sp: Sprint): { total: number; done: number; active: number } {
  const ts = tasksOfSprint(s, sp.id);
  return { total: ts.length, done: ts.filter((t) => t.state === 'done').length, active: ts.filter((t) => t.state === 'active' || t.state === 'review').length };
}
/**
 * The repository whose own project this is, on a server. The repository agent leads that project, and its workers
 * belong to it. The project has no page of its own: the repository's page is its place.
 */
export const repositoryOfProject = (s: State, projectId: Id): Id | undefined =>
  (s.agents.find((a) => a.role === 'repository-agent' && a.project === projectId) as (Agent & { repo?: Id }) | undefined)?.repo;
const projectConversationPath = (projectId: Id, agentId?: Id): string =>
  `/p/${encodeURIComponent(projectId)}/conversation${agentId ? '/' + encodeURIComponent(agentId) : ''}`;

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
// Where a link to a request leads. A question or an approval opens in the Questions view,
// wherever the link is. One that a lead holds for its team, and every other request, opens
// in the asking agent's thread.
export const routeForRequest = (s: State, r: Request): string => r.importRetry || r.importStep ? resultRoute(r.project) : r.proposalNumber !== undefined ? proposalRoute(r.project, r.proposalNumber) : threadRouteForRequest(s, r);
export const taskByLabel = (s: State, pid: Id, label: string): Task | undefined => s.tasks.find((t) => t.project === pid && t.label === label);
