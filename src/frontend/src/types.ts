// The mock's data model in one place: the records the screens read, and the store's state.
// The sample data is a design aid, not a contract for the engine. The engine's own types live
// in packages/contracts. Fields that only some records carry are optional.
import type { ImportExtras_Path } from '@lgtm/api/projects';
import type { ImportPart } from '@lgtm/api/checkouts';
import type { ComponentChildren } from 'preact';
import type { FailedClientRequestKind } from '@lgtm/api/clients';
import type { UsageState } from './screens/usage';
import type { ProjectWorkflow } from './screens/workflow';
import type { TerminalState } from './screens/terminal';
import type { Mocks } from './screens/mocks';
import type { RepoDesignRecord } from './screens/design';
import type { Worktree, GitUi } from './screens/git';

export type Id = string;
/** A time in milliseconds since 1970, as Date.now() returns it. */
export type Ms = number;

// ---- the service and its machines -------------------------------------------------
export interface FailedMachineRequest {
  id: Id;
  kind: FailedClientRequestKind.SCAN_HARNESSES | FailedClientRequestKind.RESTART;
  failedAt: Ms;
}
export interface Machine {
  id: Id; name: string; role: 'master' | 'worker' | string; status: 'online' | 'offline' | 'pairing' | string;
  failedRequests?: FailedMachineRequest[];
  here?: boolean; slots: { used: number; limit: number }; address: string; workspace: string; os?: string;
  /** A missing timestamp in repository mode is represented by NaN. */
  lastSeen: Ms;
  connectedFor?: number; cpu?: number; mem?: number; cores?: number; ram?: number; version?: string;
  /** The harness versions found on the machine: null for one that is missing, and null while it is scanned. */
  harnesses?: Record<string, string | null> | null; [more: string]: unknown;
}
export interface UsageWindow { pct: number; resetsAt: Ms }
export interface Subscription {
  id: Id; harness: HarnessId; name: string; machine: Id; enabled: boolean; signedIn?: boolean | null; signInKnown?: boolean;
  useForNew?: boolean; usage: UsageWindow | null; weekly?: number; account?: string | null; window?: UsageWindow | null; model?: string;
  /** The harness's home folder for this account, when the live service reports it. */
  home?: string;
  [more: string]: unknown;
}
export type HarnessId = 'claude' | 'codex' | string;
export interface Harness {
  name: string; models: string[]; efforts: string[]; noEffort: string[]; runMode: string;
  /** The models and efforts the owner allowed, when the harness settings limit them. */
  configuredModels?: string[]; configuredEfforts?: string[];
  // What the Harnesses page shows: the sample's seed or the live service fills these.
  installed?: boolean; version?: string | null; path?: string; defaultModel?: string; defaultEffort?: string; recipe?: HarnessRecipe;
  installationReason?: string; autoPermissionReason?: string; reason?: string; effortReason?: string; signInCommand?: string;
  modelLabels?: Record<string, string>; effortLabels?: Record<string, string>;
  /** The sample's description of the levels that the harness offers, numbered as the contract's PermissionLevel. */
  levels?: number[];
  /** A custom ACP agent: the command that the machine starts, with its arguments. It needs no sign-in. */
  custom?: { command: string; args: string };
  /** Live only: the engine's settings record for the harness. */
  settings?: { id: string; [field: string]: unknown };
}
/** How a harness is installed and signed in to. */
export interface HarnessRecipe {
  automatic: boolean; packages: string[]; commands: string[]; source?: string; signInCommand?: string; signInSource?: string; reason?: string;
}

// ---- repositories, projects and teams ---------------------------------------------
export interface RepoFolder { id: Id; clientId: Id; resolvedPath: string }
export interface Repo {
  id: Id; name: string; main: string; remote?: string | null; folders: Record<string, string>; design?: boolean;
  remoteOmitted?: boolean;
  firstCommit?: string;
  folderRecords?: readonly RepoFolder[];
  /** The letters that start every identifier of the repository's sprints and tasks. */
  prefix: string;
  description?: string; describedAt?: Ms; describedBy?: Id;
  /** The repository agent, which works in the main checkout. */
  agent?: Id;
  /** The sample's own record of the import. A repository without it is imported. */
  sampleImport?: { state: 'new' | 'importing' | 'imported'; project?: Id };
  /** What the owner wants from the repository, as the repository agent keeps it. */
  plan?: RepoGoal[];
  [more: string]: unknown;
}
/** One line of a repository's plan. `project` is the project that carries it out. */
export interface RepoGoal { id: Id; title: string; state: 'done' | 'project' | 'open'; project?: Id; note?: string }
export type Stage = 'Define' | 'Design' | 'Plan' | 'Build' | 'Review' | 'Hand over' | string;
export interface Project {
  /** The owner chose to add tests, or screens, when an agent first needs them, in the Extras step. */
  importTestsAsYouGo?: boolean;
  importScreensAsYouGo?: boolean;
  /** The choice for each cell of the Extras step. */
  importExtras?: { path: ImportExtras_Path; cells: { component: string; part: ImportPart; selected: boolean }[]; suites: string[] };
  /** A sample of the records returned by GetImportProgress. */
  sampleImportParts?: import('@lgtm/api/work').ImportProgressPart[];
  /** Whether the project is ordinary work, the repository's own project or its import project. */
  kind?: 'import' | string;
  importRequestId?: string;
  importDeliverables?: string[];
  localImportBase?: string;
  importGithubRepository?: string;
  importScopeReady?: boolean;
  importChoices?: { kind: string; answered: boolean; productLabels: string[] }[];
  importDiscovery?: { part: string; state: string; workerId: string; detail: string; jobId: string; singleProduct?: boolean }[];
  id: Id; repo: Id; name: string; prefix: string; goal: string; stage: Stage; phase: string; branch: string; folder: string;
  machine: Id; lead: Id; shell?: string; createdAt: Ms; hasMocks?: boolean; tests?: string; agentReview?: string;
  archived?: boolean; archiving?: boolean; naming?: boolean; base?: string; fresh?: boolean; merged?: boolean;
  removedRepositoryName?: string;
  /** Project settings: the lead's permissions, the approved model assignment, and the credit setting. */
  permissions?: Record<string, { setting?: string; granted?: boolean }>; assignment?: ProjectAssignment; removeCredits?: boolean;
  [more: string]: unknown;
}
/** Which harness, model and effort each kind of work uses in a project. */
export interface ProjectAssignment { state: string; rows: Record<string, { harness: string; model: string; effort: string | null }>; changed?: string[] }
export interface Team {
  id: Id; lead?: Id; project: Id; stage: Stage; area: string | null; branch: string; needToKnow?: boolean; name?: string; forSprint?: Id; sprintIds?: Id[]; [more: string]: unknown;
}
export type Role = 'project-lead' | 'team-lead' | 'builder' | 'reviewer' | 'tester' | 'test-writer' | 'designer' | 'planner' | string;
export interface AgentFailure { reason: string; fix?: string; machine?: Id; subscription?: Id; [more: string]: unknown }
export interface Agent {
  id: Id; project: Id; team: Id | null; role: Role; name: string;
  harness: HarnessId; subscription: Id | null; model: string; effort: string | null; permission: string;
  state: 'working' | 'waiting' | 'idle' | 'stopped' | 'failed' | 'starting' | 'paused' | string;
  contextReading?: { used: number; window: number };
  contextTarget?: { tokens: number; source: string; modelId: string; modelOverride: boolean };
  activity: string; task: string | null; context: number; turns: number; tokens: number;
  /** Current work references are distinct from the opening message in the agent thread. */
  assignmentLabel?: string; assignmentSprintId?: Id; assignmentTaskId?: Id; reviewedSubjectId?: Id;
  workState: string; stalled?: boolean; startedAt: Ms; lastOutputAt?: Ms; crashed?: boolean; failure?: AgentFailure | null;
  prevState?: string; prevActivity?: string;
  /** Live mode: the model and effort change the engine is applying, and the choices it offers. */
  configuration?: { status: string; reason?: string }; models?: (string | { id: string; label?: string })[]; efforts?: (string | { id: string; label?: string })[];
  /** The dialog at which the program of an interactive agent waits in its terminal, and since when (issue 1931). */
  dialog?: string; dialogSince?: Ms;
  [more: string]: unknown;
}

// ---- the plan: epics, sprints and tasks --------------------------------------------
export interface Epic { id: Id; project: Id; name: string }
export interface SprintPlan { file: string; src: string; state: string; by: string }
export interface SprintEvidence { tests?: string; review?: string; merged?: string }
export interface Sprint {
  id: Id; epic: Id; priority: string; start: number; end: number; project: Id; label: string; name: string; goal: string;
  phaseId?: string; phase: string; column: string; team: Id | null; dependsOn: Id[]; evidence?: SprintEvidence; plan?: SprintPlan;
  fix?: boolean; auto?: boolean;
  /** The numbers of the end result's statements that this sprint delivers. */
  statements?: number[];
  /** The card's place in its lane, after the owner drags it. */
  rank?: number;
  [more: string]: unknown;
}
export interface TaskEvent { ts: Ms; who: Id; text: string }
/** The size of a task, which is its complexity (the owner's decision of 2026-12-06, issue 1635). */
export type TaskSize = 'low' | 'medium' | 'high';
export interface Task {
  id: Id; project: Id; label: string; title: string; sprint: Id; team: Id | null; owner: Id | null; state: string;
  size: TaskSize; files: string[]; history: TaskEvent[]; blockedBy?: string | null; section?: string; sectionName?: string;
  /** Live only: the worktree the task's changes are read from. */
  worktreeId?: Id;
  [more: string]: unknown;
}

// ---- requests: questions, approvals, merges and failed starts ------------------------
export type RequestKind = 'question' | 'approval' | 'merge' | 'failed';
export interface RequestOption { id: string; label: string; primary?: boolean; note?: string; kind?: string; /** A sample product’s tracked paths and their roles. */ paths?: string[]; roles?: Record<string, string> }
export interface MergeCheck { ok: boolean; text: string; value?: string; sub?: string; agent?: Id }
/** The line counts and the conflict count are left out until they are known. */
export interface MergeEvidence { tests: MergeCheck; review: MergeCheck; commits: number; files: number; add?: number; del?: number; conflicts?: number | null }
/** How a merge reaches the base branch: a GitHub pull request, or the reason it is merged locally. */
export interface MergeDelivery { mode: 'github' | string; url?: string; number?: number; state?: string; reason?: string; title?: string; body?: string }
export interface Request {
  /** Only on decision rows derived from the end result. Never sent as a request. */
  proposalNumber?: number;
  importRetry?: boolean;
  /** Which scope question of the Import lead this is: products, testing, design_source, coverage, environment or previews. */
  importChoice?: string;
  /** Selected sample options, independent of the displayed answer. */
  answerOptionIds?: string[];
  answerOwnText?: string;
  id: Id; kind: RequestKind | string; agent: Id; project: Id; title: string; createdAt: Ms; status: 'open' | 'answered' | 'cancelled' | string;
  task?: Id; sprint?: Id; body?: string; blocks?: string; why?: string; statement?: number;
  brief?: string; summary?: string; recommendation?: string; recShort?: string; recWhy?: string; notice?: string | null;
  what?: string[]; whyText?: string[]; refs?: string[]; files?: string[]; options?: RequestOption[];
  command?: string | null; folder?: string; tool?: string; blind?: boolean;
  source?: string; target?: string; evidence?: MergeEvidence; delivery?: MergeDelivery | null; localSync?: string | null;
  answer?: string; answeredAt?: Ms; heldBy?: Id | null; canAnswer?: boolean; answerKind?: string; reason?: string;
  projectApproval?: boolean; projectApprovalEffect?: string; projectApprovalOutcome?: string;
  [more: string]: unknown;
}

// ---- threads -------------------------------------------------------------------------
export interface ToolLine { verb: string; arg: string; res: string }
export interface ToolDetail { label: string; text: string; kind?: string; note?: string; copyLabel?: string }
/** A file or an image sent with a message, or staged in the composer. */
export interface Attachment {
  id?: Id; name: string; size: number; image?: boolean; url?: string | null; note?: string; from?: number; working?: boolean;
  useOriginal?: boolean; small?: { size: number; url: string; name: string } | null; file?: File;
}
export interface ThreadItem {
  id: Id; type: 'user' | 'agent' | 'tools' | 'request' | 'large' | string; ts: Ms;
  text?: string; from?: Id; requests?: Id[]; requestId?: Id;
  summary?: string; raw?: string; status?: string; details?: ToolDetail[];
  /** The verb and the argument of a sample tool call, for the first two columns of its line. */
  verb?: string; arg?: string;
  title?: string; size?: string; sequence?: number; files?: Attachment[]; context?: unknown[]; icon?: string;
  /** The line count of a large item; in the sample, the lines of a tool call before it is split. */
  lines?: number | ToolLine[];
  [more: string]: unknown;
}

// ---- the message board -----------------------------------------------------------------
export interface Channel { id: Id; project: Id; kind: 'leads' | 'team' | 'dm' | string; team?: Id; name: string | null; members: Id[]; archived?: boolean; [more: string]: unknown }
export interface Post {
  id: Id; channel: Id; from: Id; kind: string; action: string; text: string; ts: Ms; to: Id[]; replyTo: Id | null; closed: boolean;
  /** What a blocked post holds up, and the request that would clear it. */
  blocks?: string; request?: Id;
  /** Live only: how a closed post ended, and its place in the board's order. */
  outcome?: string; sequence?: number; wakeRefused?: boolean;
  [more: string]: unknown;
}

// ---- the page's own state ---------------------------------------------------------------
export interface Prefs {
  theme: string; density: string; sidebarFolded: boolean; sidebarWidth: number; panelWidth: number; panelOpen: boolean;
  interfaceFont: 'inter' | 'system'; terminalFontName: string; termFont: number; terminalLigatures: boolean;
  onlyNeedingYou: boolean; talkWidth: number | null; listWidth: number | null; listOpen: boolean; termOpen: boolean; peek: boolean; pinned: Id[];
  // The add-on placements saved by the project grid also apply to its repository.
  projectCenter: { widget: string; size: string; columns?: number; height?: number }[] | null;
  repoCenterHidden: string[];
  // The owner's own order of the widgets, and the widgets whose width the owner changed (true is two columns).
  repoCenterOrder: string[]; repoCenterWide: Record<string, boolean>;
  [more: string]: unknown;
}
export interface Toast { id: Id; text: ComponentChildren; tone: string; [more: string]: unknown }
/** The open dialog. Each dialog type reads its own fields. */
export interface DialogState { type: string; [field: string]: any }
export interface Settings {
  ntfyServer: string; ntfyTopic: string; ntfyToken: string; tokenSet: boolean; ntfyEnabled: boolean;
  email: { enabled: boolean; tokenSet: boolean; host?: string; port?: number; security?: string; username?: string; from?: string; to?: string; [more: string]: unknown };
  webEnabled: boolean; port: number; checkIn: number; proxyMode: boolean; publicAddress: string;
  stallWatch: boolean; standingRules: boolean; capacityBackoff: number; crashRetries: number; teamIdle: number;
  removeCredits: boolean; gitModel: string;
  notifyOn: Record<string, boolean>;
  quiet: { on: boolean | null; from: string; to: string; timeZone?: string; failed: boolean | null };
  defaultHarness: string; defaultModel: string; defaultEffort: string; defaultPermission: string;
  needToKnow: boolean; stallAssigned: number; stallWorker: number; stallLead: number; autoNudge: boolean; replaceAfter: number;
  capacityRetries: number; workflowPath: string; maxRounds: number; testsDefault: boolean; reviewDefault: boolean;
  version: string; commit: string; dataFolder: string; terminalEnabled?: boolean; workspaceFolder?: string;
  [more: string]: unknown;
}
/** The server the website talks to, and how far the first read of it has come. */
export interface ServerState {
  /** ask: no address yet. connecting: the first call is out. unreachable: nothing usable answered. ready: the server answered. */
  status: 'ask' | 'connecting' | 'unreachable' | 'ready';
  /** The address as the owner typed it, and as the page shows it. */
  address: string; label: string;
  /** True for a server that holds sample data only. */
  sample: boolean;
  /** True when discovery selected the real repository workspace. */
  repositoryMode: boolean;
  /** True when discovery selected real agent work in the repository workspace. */
  agentMode?: boolean;
  /** True once the records the server owns have arrived. */
  synced: boolean;
  /** True when the build fixed the address, so the page does not ask for one. */
  fixed: boolean;
  error?: string | undefined;
}
/** A client that used a token and waits for the owner's approval. */
export interface JoiningClient {
  id: Id; host: string; address: string; os: string; cores: number; ram: number; tokenId: string;
  /** True when the server marked it as the machine that runs the server, from the token of its own command. */
  hostsServer?: boolean;
}
export interface Session { status: 'checking' | 'in' | 'out' | 'rejected' | 'expired' | 'unavailable' | string; firstRun: boolean; [more: string]: unknown }
export interface Connection {
  status: 'live' | 'reconnecting' | 'offline' | string; lastHeard: Ms;
  /** Live only: what the service said about the connection, and its start-up progress. */
  notice?: string; starting?: { recovered: number; total: number };
  /** A server's workspace only: why the last watch errored before the first records arrived. */
  watchError?: string;
  [more: string]: unknown;
}
export interface Notification {
  id: Id; ts: Ms; kind: string; title: string; request?: Id; project?: Id; agent?: Id; read: boolean; delivery: string;
  to?: string; answer?: string; error?: string | null; deliveries?: { carrier: string; status: string; reason?: string }[];
  [more: string]: unknown;
}
export interface UiState {
  panelAgent?: Id | null; panelReq?: Id | null; panelDrawer?: boolean; declined?: Record<Id, boolean>; saved?: Ms | null; serviceReady?: boolean;
  boardBusy?: Record<string, boolean>; chatBusy?: Record<string, boolean>; setupCreated?: Id;
  /** The welcome of the first run was passed in this tab. */
  welcomePassed?: boolean;
  /** The path chosen on the welcome in this tab. */
  welcomePath?: 'personal' | 'server' | 'sample';
  /** Live only: the Git and service actions in flight, by key. */
  gitPending?: Record<string, boolean>;
  /** Focus hides the shell around the board. panelAuto opens the lead panel on a narrow screen. */
  focus?: boolean; panelAuto?: boolean; ccEdit?: boolean;
  /** The project whose command center shows the whole repository, because the owner closed its filter. The owner leaving the project clears it. */
  centerAll?: Id;
  /** Where the terminal outside a project is open: a repository's main checkout, or a machine. */
  termPlace?: string | null;
  /**
   * A view that draws its own conversation in the column beside it, in place of the agent of the place, such as the
   * Architecture agent of a repository. `id` names the view and `label` names the column. The column of a wide window
   * shows an empty slot while it is set, and the view draws into the slot.
   */
  sideView?: { id: string; label: string } | null;
  /** Whether the sample server is connected to GitHub, and the repository that is being set up. */
  /** The GitHub accounts the server is connected to. */
  github?: string[]; settingUp?: Record<Id, Id>;
  [more: string]: unknown;
}

/**
 * Records that only some screens use. Their screens own their exact shape, and the sample
 * keeps them loose, so they are typed as open records here.
 */
export type Loose = Record<string, any>;

// ---- the store's state ------------------------------------------------------------------
export interface State {
  // The page's own state.
  prefs: Prefs; drafts: Record<string, string>; pending: Record<string, any>; expanded: Record<string, boolean>;
  inspecting: Record<Id, string>; toasts: Toast[]; dialog: DialogState | null; phoneOffer: string | null;
  settings: Settings; ui: UiState; harnessCatalog: Record<string, Harness>;
  // Only the numbers needed for navigation. The end result owns the wording and decisions.
  pendingProposals?: Map<Id, number[]>;
  // The records.
  session: Session; conn: Connection;
  server: ServerState; joining: JoiningClient[];
  /** Chats can own requests, but are not members of the project roster. */
  chatAgents?: Map<Id, Agent & { chatId: Id }>;
  machines: Machine[]; subscriptions: Subscription[]; repos: Repo[]; projects: Project[]; teams: Team[]; agents: Agent[];
  epics: Epic[]; sprints: Sprint[]; tasks: Task[]; requests: Request[]; threads: Record<Id, ThreadItem[]>;
  channels: Channel[]; posts: Post[];
  /** The time the sample was made. Sample times are counted back from it. */
  T: Ms;
  // Slices that each screen seeds.
  define: Record<Id, Loose>;
  worktrees: Worktree[];
  gitUi: GitUi;
  terminal: TerminalState;
  mocks: Record<Id, Mocks>;
  design: Record<Id, RepoDesignRecord>;
  boardRead: Record<Id, number>;
  workflow: Record<Id, ProjectWorkflow>;
  notifications: Notification[];
  usage: UsageState;
  /** The sample Files tab's committed text and saved text, by worktree and path. */
  fileBase?: Record<Id, Record<string, string>>; fileSaves?: Record<Id, Record<string, string>>;
  // Slices the live website fills.
  /** Live only: true once the engine's first snapshot is in the store. */
  snapshotReady?: boolean;
  boardUnread?: Record<Id, number>; boardRevision?: number; boardDetails?: Loose; taskDetails?: Loose; setupData?: Loose | null;
  boardAgents?: Loose; projectLeadSettings?: Loose; machineDetails?: Loose | null; accountLimits?: Loose;
}

/** What agentStatus() and projectStatus() return: a dot, a short word, and a tone. */
export interface Status { dot?: string; word: string; tone: string | null; n?: number }

/** The route parsed from the address after the #. */
export interface Route { parts: string[]; query: URLSearchParams; path: string }
