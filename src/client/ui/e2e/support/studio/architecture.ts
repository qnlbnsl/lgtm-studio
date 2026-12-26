// The test server's Architecture service: every call of ArchitectureService, in memory.
//
// The owner decided on 2026-12-15 that Architecture opens on demand. This module follows that rule:
// a repository has no graph and no job until a person calls StartArchitectureAnalysis. A watch, an
// estimate and every read start nothing. `control.jobs()` lists every job that was ever started, so
// a test can prove it.
//
// What the sample makes up:
// - A job moves through scanning, transferring, planning (only with an agent), and building, and
//   then saves a graph. Each step takes `stepMs` milliseconds, 600 when not set. With `stepMs` 0 a
//   job moves only when `control.advance()` is called.
// - A graph is computed from a model in architecture-sample.ts by architecture-graph.ts, or read
//   from a fixture file by architecture-fixture.ts, which documents the shape of that file.
// - A refresh keeps the newest graph readable and then saves a graph with a new revision and the
//   changed files as its recent changes.
// - An agent that gives no boundaries leaves a folder map marked incomplete when the repository has
//   no graph, and a failed job that keeps the good map otherwise. Either job keeps its scan, so
//   Retry runs the agent again without the scanning steps.
// - With the switch `describing`, an analysis with an agent saves its graph first and then
//   describes the files in steps, as the Go server does.
// - A question is answered a moment later with a made-up reply and an answer that names items.
// - A blueprint is planned from a specification after the parity work of 2026-12-18. Its job plans in steps
//   and saves a version whose parts are the headings and list lines of the specification. A change adds a part
//   named after the change, and Undo returns to the version before. A blueprint is kept apart from the scanned
//   graphs: it is never the newest graph, never in the history, and never the graph of a question.
// - A design review of the newest version of a blueprint runs as the one job of the repository, after the parity
//   work of 2026-12-18. It saves made-up findings tied to the planned parts of that version: an unclear
//   responsibility, a risky dependency, a missing part and an open question about a nested part. A new version makes
//   the review stale. A heading of the third level in a specification plans a part inside the part before it.
//
// The switches for tests are the members of `control`. A spec holds the module in its own process
// and calls them. serve.ts also offers them at the address /architecture-control for a person.
//
// This file uses no file, no network and no Node API. Only the export of a page loads
// architecture-page.ts, which reads the viewer of the real server from its folder.
import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import {
  ArchitectureAnalysis as Analysis, ArchitectureAreaKind as AreaKind, ArchitectureBasis as Basis, ArchitectureCorrectionKind as CorrectionKind, ArchitectureLinkKind as LinkKind, ArchitectureFailureKind as FailureKind, ArchitectureItemKind as Kind, ArchitectureJobStage as Stage, ArchitectureJobState as JobState,
  ArchitectureReviewFindingKind as FindingKind, ArchitectureComponentPlacementSchema, ArchitectureExportFormat, ArchitectureService, type ArchitectureCorrection,
} from '@lgtm/api/architecture';
import { fixtureGraph, type GraphFixture } from './architecture-fixture.ts';
import { buildGraph, graphBuilder, MAX_FOCUSED_CARDS, stepAt, type Correction, type Flow, type GraphInfo, type GraphModel, type GraphReader, type GraphSummary, type TourStop, type SystemFacts, type Work } from './architecture-graph.ts';
import { pageData } from './architecture-page-data.ts';
import { fieldnotesModel } from './architecture-sample.ts';
import { agentMinutes } from './import-estimate.ts';
import { requestSegments, route, score } from './web-address.ts';

type Time = ReturnType<typeof timestampFromMs>;
/** One analysis, in the fields of the generated ArchitectureJob. */
export interface Job {
  id: string; repositoryId: string; state: JobState; stage: Stage; checkout?: unknown; runnerId: string; runnerName: string; useAgent: boolean;
  refresh: boolean; harness: string; signInId: string; modelId: string; effortId: string; filesDone: number; filesTotal: number; activity: string;
  startedAt: Time; updatedAt: Time; finishedAt?: Time; tokens: bigint; estimatedUsdMicros: bigint; priced: boolean; failure: FailureKind;
  failureSentence: string; graphId: string; warnings: string[]; revision: string; filesReused: number;
  analysis: Analysis; incompleteSentence: string; retryAvailable: boolean; retry: boolean; descriptionsDone: number; descriptionsRequired: number;
  blueprint: boolean;
  /** True for a design review of a blueprint, which is also a blueprint job. */
  review: boolean;
}
export interface Answer { id: string; chatId: string; graphId: string; text: string; items: { itemId: string; note: string }[]; walkthrough: boolean; createdAt: Time; unknownItems: string[]; title: string; followUps: string[] }
export interface Account { harness: string; signInId: string; modelId: string; effortId: string; runnerId: string }

/** One repository that the service knows from the start. Any other repository starts empty. */
export interface ArchitectureRepository {
  id: string; name: string;
  /** The saved folder that holds the checkout, and its runner. */
  checkout?: unknown; runnerId?: string; runnerName?: string;
  /** The model that an analysis of the repository draws. A small made-up program when not set. */
  model?: () => GraphModel;
  /** True when the repository holds a saved graph of its model from the start. */
  saved?: boolean;
  /** A graph read from a fixture file, held from the start. */
  fixture?: GraphFixture;
}
/** The conversation machinery of the server around this module. Without it a question gets identifiers and no thread. */
export interface ArchitectureChat {
  /** Returns the dedicated conversation of a repository, and creates it on the first call. */
  open(repositoryId: string, account: Account): { chatId: string; agentId: string };
  /** Adds one message of the person or of the agent to the conversation. */
  say(agentId: string, from: 'person' | 'agent', text: string): void;
}
export interface ArchitectureOptions {
  repositories?: ArchitectureRepository[];
  /** The milliseconds of one step of a job. 0 means that only `control.advance()` moves a job. */
  stepMs?: number;
  chat?: ArchitectureChat;
  /** Told when a switch changed, so that the records around the module can follow. */
  onSwitch?: (switches: Switches) => void;
}
export interface Switches { stepMs: number; unpriced: boolean; runnerOffline: boolean; describing: boolean }

/** How far the agent got with a saved graph. A graph without it is an older graph, which the page reads by its flag. */
interface Analysed { analysis: Analysis; incompleteSentence: string; descriptionsDone: number; descriptionsRequired: number }
interface Saved { id: string; reader(): GraphReader; analysed?: Analysed }
/** One version of the blueprint of a repository, newest first in `Repo.blueprints`. */
/** The task of a team behind the changes of the saved sample graph. */
/** The person added it on the Board, so its brief holds the person's own words. */
const SAMPLE_TASK: FinishedTask = {
  taskId: 'task-sample-approve', label: '4.2', title: 'Approve an import from the review screen',
  asked: 'Let me approve or reject an import after I read its rows.', done: 'The review screen sends the decision, and the server applies an approved import.',
  commits: ['4f1c2d9e7b3a5c6d8e9f0a1b2c3d4e5f6a7b8c9d'], paths: ['web/src/screens/import-review.tsx', 'server/imports/approve.go'],
  notes: {
    'web/src/screens/import-review.tsx': 'Now shows an approve and a reject button under the rows, so that the person decides after reading them.',
    'server/imports/approve.go': 'Applies an approved import and drops a rejected one, which is what the decision on the review screen needed.',
  },
};

/**
 * A task of a team that finished since the newest graph, with the paths that its recorded commits touched. `asked` holds
 * the person's own words and stays empty for a task that a lead planned. `notes` are the notes that the agent writes for
 * the changed cards during the next analysis, by path; a path without one shows no note. `routes` are the routes whose
 * handler lines the task's newest commit of their file changed, by the identifier of the route, each with its note or ''.
 */
export interface FinishedTask {
  taskId: string; label: string; title: string; asked: string; done: string; commits: string[]; paths: string[];
  notes?: Record<string, string>; routes?: Record<string, string>;
}
interface Planned { id: string; version: number; specification: string; specificationPath: string; change: string; model: GraphModel; reader: GraphReader }
/** One finding of a design review, tied to a planned part by the identifier of its card. */
interface ReviewFinding { kind: FindingKind; itemId: string; toItemId: string; title: string; detail: string; itemLabel: string; toItemLabel: string; withinItemIds: string[] }
/** One saved design review, newest first in `Repo.reviews`. It names the version of the blueprint that it read. */
interface Reviewed { blueprintId: string; version: number; summary: string; findings: ReviewFinding[]; createdAt: Time; jobId: string }
interface Repo {
  id: string; name: string; checkout?: unknown; runnerId: string; runnerName: string; model: () => GraphModel; fixture?: GraphFixture;
  graphs: Saved[]; job?: Job; plan?: Step[]; corrections: Correction[]; version: number; answers: Answer[]; chatId: string; agentId: string;
  head: string; changed: string[]; checkedAt: number; watchers: Set<() => void>; built: number;
  /** The tasks of the teams that finished since the newest graph, oldest first. */
  finished: FinishedTask[];
  // The owner's consent that leads and builders read the saved map with map_find, map_show and map_path.
  mapForAgents: boolean;
  blueprints: Planned[];
  reviews: Reviewed[];
  /** The version of the blueprint that the running review reads. */
  reviewing?: string;
  /** What the running blueprint job plans: the specification of a new blueprint, or a change of the newest. */
  planning?: { specification: string; specificationPath: string; change: string };
}
interface Step { stage: Stage; activity: string; files?: number; tokens?: number; fail?: { kind: FailureKind; sentence: string }; described?: number }

const KEY = 'Lgtm-Request-Key';
const FAILURES: Record<number, { at: Stage; sentence: string }> = {
  [FailureKind.RUNNER_OFFLINE]: { at: Stage.SCANNING, sentence: 'The runner went offline while it scanned the checkout.' },
  [FailureKind.SCAN]: { at: Stage.SCANNING, sentence: 'The runner could not read the checkout: the folder is not a Git checkout any more.' },
  [FailureKind.TOO_LARGE]: { at: Stage.TRANSFERRING, sentence: 'The scan is larger than the server accepts.' },
  [FailureKind.AGENT]: { at: Stage.PLANNING, sentence: 'The agent ended its turn without a plan.' },
  [FailureKind.INTERRUPTED]: { at: Stage.BUILDING, sentence: 'The server stopped while the job ran.' },
  [FailureKind.OTHER]: { at: Stage.BUILDING, sentence: 'The graph could not be saved.' },
};
const BLUEPRINT_STEPS = ['Reading the specification.', 'Choosing the planned parts.', 'Planning the links between the parts.', 'Checking the blueprint.'];
/** The most versions of a blueprint that a repository keeps, as on the server. */
const KEPT_BLUEPRINTS = 10;
const REVIEW_STEPS = ['Reading the blueprint and its specification.', 'Checking each planned part.', 'Checking the planned links.', 'Writing the findings.'];

// The findings of a made-up review: the first part of the system view is too broad, the first link is a single point
// of failure, the last part lacks a way to tell the person what happened, and the first part inside another part has an
// open question. Each finding names the parts that enclose its part.
function reviewFindings(model: GraphModel): ReviewFinding[] {
  const parts = model.nodes.filter((node) => node.kind === Kind.AREA);
  const top = parts.filter((node) => node.parent === 'sys');
  const within = (id: string): string[] => {
    const chain: string[] = [];
    for (let at = parts.find((one) => one.id === id)?.parent; at && at !== 'sys'; at = parts.find((one) => one.id === at)?.parent) chain.unshift(at);
    return chain;
  };
  const finding = (kind: FindingKind, part: typeof parts[number], title: string, detail: string, to?: typeof parts[number]): ReviewFinding => ({
    kind, itemId: part.id, itemLabel: part.label, toItemId: to?.id ?? '', toItemLabel: to?.label ?? '', title, detail,
    withinItemIds: [...new Set([...within(part.id), ...(to ? within(to.id) : [])])],
  });
  const out: ReviewFinding[] = [];
  if (!top.length) return out;
  out.push(finding(FindingKind.UNCLEAR_RESPONSIBILITY, top[0]!, `${top[0]!.label} does too much`, `${top[0]!.label} both shows the product and decides what happens, so its responsibility is unclear.`));
  if (top.length > 1) out.push(finding(FindingKind.RISKY_DEPENDENCY, top[0]!, 'One path for every request', `Every request of ${top[0]!.label} waits for ${top[1]!.label}, so a slow ${top[1]!.label.toLowerCase()} stops the product.`, top[1]));
  out.push(finding(FindingKind.MISSING_PART, top.at(-1)!, 'No notices to the person', 'The specification expects the person to learn the outcome, and no planned part sends a notice.'));
  const nested = parts.find((node) => node.parent !== 'sys');
  if (nested) out.push(finding(FindingKind.OPEN_QUESTION, nested, `What ${nested.label.toLowerCase()} accepts`, `The specification names ${nested.label.toLowerCase()} and leaves open what it accepts.`));
  return out;
}

// The parts of a made-up blueprint: the headings and list lines of the specification, or three parts of any shop.
function blueprintModel(title: string, specification: string, change: string, before?: GraphModel): GraphModel {
  const b = graphBuilder({ title, summary: specification.split('\n').find((line) => line.trim() && !/^[#*-]/.test(line.trim()))?.trim().slice(0, 200) ?? '', branch: '' });
  // A part of the system view has no parent. A heading of the third level is a part inside the part of the heading before it.
  const areas = (before?.nodes ?? []).filter((node) => node.kind === Kind.AREA);
  const named: { label: string; summary: string; parent?: number }[] = areas.map((node) => {
    const parent = areas.findIndex((one) => one.id === node.parent);
    return { label: node.label, summary: node.summary, ...(parent >= 0 && { parent }) };
  });
  if (!before) {
    let top = -1;
    for (const line of specification.split('\n')) {
      const found = line.trim().match(/^(#{2,3}|[-*])\s+(.{3,60}?)[.:]?$/);
      const label = found?.[2];
      if (!label || named.length >= 7 || named.some((one) => one.label === label)) continue;
      const inside = found![1] === '###' && top >= 0;
      named.push({ label, summary: `Will be responsible for ${label.toLowerCase()}.`, ...(inside && { parent: top }) });
      if (!inside) top = named.length - 1;
    }
    if (named.length < 2) named.splice(0, named.length, { label: 'Website', summary: 'Will show the product to the people who use it.' },
      { label: 'Service', summary: 'Will decide what happens and keep the records.' }, { label: 'Records', summary: 'Will keep every record of the product.' });
  }
  if (change) {
    const label = change.replace(/^(add|plan)\s+(an?|the)\s+/i, '').split(/[.,;:]/)[0]!.trim().slice(0, 40) || 'New part';
    named.push({ label: label[0]!.toUpperCase() + label.slice(1), summary: change.trim().slice(0, 200) });
  }
  const ids = named.map((one, at) => b.area('part-' + (at + 1), one.parent === undefined ? '' : 'part-' + (one.parent + 1), one.label, AreaKind.UNSPECIFIED, one.summary));
  // The planned links and the flow join the parts of the system view in order.
  const top = named.map((one, at) => ({ one, id: ids[at]! })).filter(({ one }) => one.parent === undefined);
  for (let at = 1; at < top.length; at++) b.link(top[at - 1]!.id, top[at]!.id, LinkKind.CALL, { inferred: true, reason: `${top[at - 1]!.one.label} will ask ${top[at]!.one.label}.` });
  if (top.length >= 2) b.model.flows.push({ id: 'planned', title: `From ${top[0]!.one.label} to ${top.at(-1)!.one.label}`, description: 'The planned path of one request.', origin: 'agent',
    steps: top.map(({ id }) => ({ item: id, note: '' })) });
  return b.model;
}

const PLANNING = ['Reading the entry points.', 'Choosing the boundaries of the areas.', 'Naming the areas in plain language.', 'Writing the flows and the tour.', 'Checking the plan against the scan.'];

// A made-up commit: 40 hexadecimal characters that depend only on the text.
function revisionOf(text: string): string {
  let a = 0x811c9dc5, out = '';
  for (let round = 0; out.length < 40; round++) {
    for (const ch of text + round) a = Math.imul(a ^ ch.charCodeAt(0), 0x01000193) >>> 0;
    out += a.toString(16).padStart(8, '0');
  }
  return out.slice(0, 40);
}
const bytes = (text: string) => new TextEncoder().encode(text).length;

/** The mock Architecture service. `register` has the shape of the other mock modules. */
export function sampleArchitecture(options: ArchitectureOptions = {}) {
  const switches: Switches = { stepMs: options.stepMs ?? 600, unpriced: false, runnerOffline: false, describing: false };
  const repos = new Map<string, Repo>();
  const graphs = new Map<string, { repo: Repo; saved: Saved }>();
  const jobs: Job[] = [];
  const calls: { method: string; repositoryId: string }[] = [];
  const startKeys = new Map<string, Job>();
  let failNext: { kind: FailureKind; sentence: string } | undefined;
  let position = 0n, serial = 0;

  // ---- time: a step is a timer, or a call of control.advance() when stepMs is 0 ----
  const pending = new Set<{ run: () => void; steps: number; timer?: ReturnType<typeof setTimeout> }>();
  const arm = (entry: { run: () => void; steps: number; timer?: ReturnType<typeof setTimeout> }) => {
    if (switches.stepMs <= 0) return;
    entry.timer = setTimeout(() => { pending.delete(entry); entry.run(); }, entry.steps * switches.stepMs);
    (entry.timer as { unref?: () => void }).unref?.();
  };
  const soon = (steps: number, run: () => void) => { const entry = { run, steps }; pending.add(entry); arm(entry); };

  // ---- the repositories and their graphs ----
  const keep = (repo: Repo, id: string, read: (corrections: Correction[]) => GraphReader): Saved => {
    let made: { version: number; reader: GraphReader } | undefined;
    const saved: Saved = { id, reader: () => (made?.version === repo.version ? made : (made = { version: repo.version, reader: read(repo.corrections) })).reader };
    repo.graphs.unshift(saved);
    graphs.set(id, { repo, saved });
    return saved;
  };
  /**
   * The recent changes of a new graph, each under the newest finished task whose commits touched it, and those tasks
   * newest first. A path that no task names stays without a task, as on the server.
   */
  const explain = (changes: { path: string; change: string }[], finished: readonly FinishedTask[]) => {
    const newest = [...finished].reverse();
    const work: Omit<Work, 'changes'>[] = newest.map(({ paths: _, notes: __, routes: ___, ...task }) => task);
    const listed = new Set(changes.map((change) => change.path));
    // A changed route follows its file, and only a route of a task whose file changed counts.
    const routes = newest.flatMap((task) => Object.entries(task.routes ?? {})
      .filter(() => task.paths.some((path) => listed.has(path)))
      .map(([route, note]) => ({ path: '', change: 'changed', task: task.taskId, route, ...(note && { note }) })));
    return {
      work,
      changes: [...changes.map((change) => {
        const task = change.change === 'uncommitted' ? undefined : newest.find((one) => one.paths.includes(change.path));
        if (!task) return change;
        const note = task.notes?.[change.path];
        return note ? { ...change, task: task.taskId, note } : { ...change, task: task.taskId };
      }), ...routes],
    };
  };
  const saveGraph = (repo: Repo, job: { id: string; useAgent: boolean; checkout?: unknown } | undefined, changed: { path: string; change: string }[], at: number,
    finished: readonly FinishedTask[] = []): Saved => {
    const { changes, work } = explain(changed, finished);
    const id = `graph-${repo.id}-${++repo.built}`;
    // A repository of a fixture file keeps the boards of the file. Only the identifier and the commit are new.
    if (repo.fixture) { const { fixture } = repo, revision = repo.head; return keep(repo, id, (corrections) => fixtureGraph(fixture, repo.id, corrections, { id, revision })); }
    const model = repo.model();
    const meta = {
      id, repositoryId: repo.id, jobId: job?.id ?? '', createdAt: at, revision: repo.head, agentReviewed: job?.useAgent ?? true,
      checkout: job?.checkout ?? repo.checkout, runnerId: repo.runnerId, runnerName: repo.runnerName, changes, work,
    };
    return keep(repo, meta.id, (corrections) => buildGraph(model, meta, corrections));
  };
  const repoOf = (id: string, known?: ArchitectureRepository): Repo => {
    let repo = repos.get(id);
    if (repo) return repo;
    if (!id) throw new ConnectError('Name the repository.', Code.InvalidArgument);
    repo = {
      id, name: known?.name ?? id, checkout: known?.checkout, runnerId: known?.runnerId ?? '', runnerName: known?.runnerName ?? '',
      model: known?.model ?? fieldnotesModel, fixture: known?.fixture, graphs: [], corrections: [], version: 0, answers: [], chatId: '', agentId: '', mapForAgents: false, blueprints: [], reviews: [],
      head: revisionOf(id + ':head:0'), changed: [], finished: [], checkedAt: Date.now(), watchers: new Set(), built: 0,
    };
    repos.set(id, repo);
    return repo;
  };
  for (const known of options.repositories ?? []) {
    const repo = repoOf(known.id, known);
    if (known.fixture) {
      const first = fixtureGraph(known.fixture, repo.id);
      repo.head = first.info().revision || repo.head;
      keep(repo, first.info().id, (corrections) => fixtureGraph(known.fixture!, repo.id, corrections));
    } else if (known.saved) {
      // The sample graph was saved two hours ago by a job with an agent, which also opened the conversation.
      // The recent changes name only files that the repository's model holds.
      const paths = new Set(repo.model().nodes.map((node) => node.path));
      // A team's task changed the review screen and the approval. No task explains the migration.
      saveGraph(repo, undefined, [
        { path: 'web/src/screens/import-review.tsx', change: 'changed' }, { path: 'server/imports/approve.go', change: 'changed' },
        { path: 'store/migrations/0002_queue.sql', change: 'added' },
      ].filter((change) => paths.has(change.path)), Date.now() - 2 * 3_600_000, [SAMPLE_TASK]);
    }
  }

  const freshness = (repo: Repo) => repo.graphs.length === 0 ? undefined : {
    checked: !switches.runnerOffline, checkedAt: timestampFromMs(switches.runnerOffline ? repo.checkedAt : (repo.checkedAt = Date.now())),
    stale: repo.changed.length > 0, revision: repo.head, changedFiles: repo.changed.length, paths: repo.changed.slice(0, 20), compared: repo.changed.length > 0, runnerOnline: !switches.runnerOffline,
  };
  const infoOf = (saved: Saved) => ({ ...saved.reader().info(), ...saved.analysed });
  const stateOf = (repo: Repo) => ({
    repositoryId: repo.id, graph: repo.graphs[0] && infoOf(repo.graphs[0]), job: repo.job && { ...repo.job }, freshness: freshness(repo), chatId: repo.chatId, agentId: repo.agentId,
    answers: repo.answers.slice(0, 8), history: repo.graphs.slice(1, 11).map(infoOf), mapForAgents: repo.mapForAgents, correctionsVersion: BigInt(repo.version),
    blueprint: repo.blueprints[0] && {
      graph: repo.blueprints[0].reader.info(), version: repo.blueprints[0].version, specificationPath: repo.blueprints[0].specificationPath,
      change: repo.blueprints[0].change, undoAvailable: repo.blueprints.length > 1, review: reviewOf(repo),
    },
  });
  // The review to show with the newest version: its own review when one exists, and the newest review otherwise.
  const reviewOf = (repo: Repo) => {
    const newest = repo.blueprints[0];
    const shown = repo.reviews.find((one) => one.blueprintId === newest?.id) ?? repo.reviews[0];
    return shown && { ...shown, findings: shown.findings.map((one) => ({ ...one, withinItemIds: [...one.withinItemIds] })), stale: shown.blueprintId !== newest?.id };
  };
  const saveReview = (repo: Repo, job: Job) => {
    const planned = repo.blueprints.find((one) => one.id === repo.reviewing);
    repo.reviewing = undefined;
    if (!planned) return false;
    const findings = reviewFindings(planned.model);
    repo.reviews.unshift({
      blueprintId: planned.id, version: planned.version, jobId: job.id, createdAt: timestampFromMs(Date.now()), findings,
      summary: findings.length ? `The blueprint covers the specification, with ${findings.length} findings to settle before building.` : 'The blueprint is sound.',
    });
    repo.reviews.length = Math.min(repo.reviews.length, KEPT_BLUEPRINTS);
    return true;
  };
  // ---- the blueprint of a repository ----
  const saveBlueprint = (repo: Repo, job: Job) => {
    const asked = repo.planning!;
    const before = asked.change ? repo.blueprints[0] : undefined;
    const version = (repo.blueprints[0]?.version ?? 0) + 1;
    const id = `blueprint-${repo.id}-${version}-${++serial}`;
    const model = blueprintModel(before?.model.title ?? (asked.specification.match(/^#\s+(.+)$/m)?.[1]?.trim() || repo.name), before?.specification ?? asked.specification, asked.change, before?.model);
    const reader = buildGraph(model, { id, repositoryId: repo.id, jobId: job.id, createdAt: Date.now(), revision: '', agentReviewed: true, runnerId: '', runnerName: '', blueprint: true });
    repo.blueprints.unshift({ id, version, specification: before?.specification ?? asked.specification, specificationPath: before?.specificationPath ?? asked.specificationPath, change: asked.change, model, reader });
    repo.blueprints.length = Math.min(repo.blueprints.length, KEPT_BLUEPRINTS);
    repo.planning = undefined;
  };
  const blueprintOf = (graphId: string): { repo: Repo; planned: Planned } | undefined => {
    for (const repo of repos.values()) { const planned = repo.blueprints.find((one) => one.id === graphId); if (planned) return { repo, planned }; }
    return undefined;
  };
  const tell = (repo: Repo) => { for (const watcher of repo.watchers) watcher(); };
  const tellAll = () => { for (const repo of repos.values()) tell(repo); };

  // ---- the job of a repository ----
  const stepsOf = (repo: Repo, job: Job): Step[] => {
    const areas = repo.fixture ? [] : repo.model().nodes.filter((node) => node.kind === Kind.AREA && node.parent === 'sys' && node.path).map((node) => node.path!);
    const scans = job.refresh ? 2 : 6;
    const steps: Step[] = Array.from({ length: scans }, (_, at) => ({
      stage: Stage.SCANNING, files: Math.round(job.filesTotal * (at + 1) / scans), activity: `Reading the files of ${areas[at % Math.max(1, areas.length)] ?? 'the checkout'}.`,
    }));
    steps.push({ stage: Stage.TRANSFERRING, activity: 'Sending the scan to the server.' });
    if (job.useAgent) for (const activity of job.refresh ? PLANNING.slice(3) : PLANNING) steps.push({ stage: Stage.PLANNING, activity, tokens: 9_400 + activity.length * 137 });
    steps.push({ stage: Stage.BUILDING, activity: 'Checking the boundaries against the scan.' });
    if (!job.refresh) steps.push({ stage: Stage.BUILDING, activity: 'Saving the graph.' });
    return steps;
  };
  const end = (repo: Repo, job: Job, state: JobState, more: Partial<Job> = {}) => {
    Object.assign(job, more, { state, updatedAt: timestampFromMs(Date.now()), finishedAt: timestampFromMs(Date.now()) });
    repo.plan = undefined;
    if (job.blueprint) { repo.planning = undefined; repo.reviewing = undefined; }
    tell(repo);
  };
  const fail = (repo: Repo, job: Job, kind: FailureKind, sentence: string) => end(repo, job, JobState.FAILED, { failure: kind, failureSentence: sentence, activity: '' });
  // An agent that gives no accepted boundaries never passes as an analysis. A first analysis keeps a folder map marked
  // incomplete, and a repository with a map that an agent drew keeps that map. The job keeps its scan for Retry.
  const noBoundaries = (repo: Repo, job: Job, sentence: string) => {
    const newest = repo.graphs[0];
    if (newest?.reader().info()['agentReviewed'] && newest.analysed?.analysis !== Analysis.FOLDERS) {
      return end(repo, job, JobState.FAILED, {
        failure: FailureKind.AGENT, failureSentence: `${sentence} The earlier map stays, and Retry runs the agent again on the same scan.`,
        activity: '', analysis: Analysis.FOLDERS, incompleteSentence: sentence, retryAvailable: job.useAgent,
      });
    }
    const saved = saveGraph(repo, { ...job, useAgent: false }, [], Date.now());
    saved.analysed = { analysis: Analysis.FOLDERS, incompleteSentence: sentence, descriptionsDone: 0, descriptionsRequired: 0 };
    return end(repo, job, JobState.SUCCEEDED, { graphId: saved.id, activity: '', filesDone: job.filesTotal, analysis: Analysis.FOLDERS, incompleteSentence: sentence, retryAvailable: job.useAgent });
  };
  const tick = (repo: Repo, job: Job) => {
    if (repo.job !== job || job.state !== JobState.RUNNING) return;
    if (switches.runnerOffline && job.stage === Stage.SCANNING) return fail(repo, job, FailureKind.RUNNER_OFFLINE, FAILURES[FailureKind.RUNNER_OFFLINE]!.sentence);
    const step = repo.plan!.shift();
    if (!step && job.review) {
      if (!saveReview(repo, job)) return fail(repo, job, FailureKind.AGENT, 'The reviewed version of the blueprint is no longer kept.');
      return end(repo, job, JobState.SUCCEEDED, { activity: '', graphId: '' });
    }
    if (!step && job.blueprint) {
      saveBlueprint(repo, job);
      return end(repo, job, JobState.SUCCEEDED, { activity: '', graphId: '' });
    }
    if (!step && job.stage === Stage.DESCRIBING) {
      const saved = repo.graphs.find((one) => one.id === job.graphId)!;
      saved.analysed = { analysis: Analysis.COMPLETE, incompleteSentence: '', descriptionsDone: job.descriptionsRequired, descriptionsRequired: job.descriptionsRequired };
      return end(repo, job, JobState.SUCCEEDED, { activity: '', analysis: Analysis.COMPLETE, descriptionsDone: job.descriptionsRequired, retryAvailable: false });
    }
    if (!step) {
      // The job is done: the new graph takes the place of the old one, which stays in the history.
      const refresh = repo.graphs.length > 0;
      const changes = refresh ? (repo.changed.length ? repo.changed : repo.model().nodes.filter((node) => node.kind === Kind.FILE).slice(3, 5).map((node) => node.path!)) : [];
      repo.changed = [];
      const saved = saveGraph(repo, job, changes.map((path) => ({ path, change: 'changed' })), Date.now(), repo.finished);
      repo.finished = [];
      if (job.useAgent) {
        const required = (saved.reader().info()['counts'] as { files?: number } | undefined)?.files ?? 0;
        if (switches.describing && required > 0) {
          // The graph is saved at once, and the agent describes its files in batches of 40.
          const sentence = `${required} of ${required} important files and routes still have no accepted description.`;
          saved.analysed = { analysis: Analysis.PARTIAL, incompleteSentence: sentence, descriptionsDone: 0, descriptionsRequired: required };
          Object.assign(job, { graphId: saved.id, stage: Stage.DESCRIBING, analysis: Analysis.PARTIAL, incompleteSentence: sentence, descriptionsDone: 0, descriptionsRequired: required });
          for (let done = Math.min(40, required); ; done = Math.min(done + 40, required)) {
            repo.plan!.push({ stage: Stage.DESCRIBING, activity: `The agent describes the important files and routes: ${done} of ${required}.`, described: done });
            if (done >= required) break;
          }
          job.activity = `The agent describes the important files and routes: 0 of ${required}.`;
          tell(repo);
          soon(1, () => tick(repo, job));
          return;
        }
        saved.analysed = { analysis: Analysis.COMPLETE, incompleteSentence: '', descriptionsDone: required, descriptionsRequired: required };
        Object.assign(job, { analysis: Analysis.COMPLETE, descriptionsDone: required, descriptionsRequired: required });
      } else Object.assign(job, { analysis: Analysis.SCAN_ONLY });
      return end(repo, job, JobState.SUCCEEDED, { graphId: saved.id, activity: '', filesDone: job.filesTotal, warnings: job.useAgent ? [] : ['No agent reviewed the boundaries. They follow the folders.'] });
    }
    if (step.fail?.kind === FailureKind.AGENT && !job.blueprint) return noBoundaries(repo, job, step.fail.sentence);
    if (step.fail) return fail(repo, job, step.fail.kind, step.fail.sentence);
    if (step.described !== undefined) {
      const saved = repo.graphs.find((one) => one.id === job.graphId)!;
      const left = job.descriptionsRequired - step.described;
      job.descriptionsDone = step.described;
      job.incompleteSentence = left > 0 ? `${left} of ${job.descriptionsRequired} important files and routes still have no accepted description.` : '';
      saved.analysed = { analysis: Analysis.PARTIAL, incompleteSentence: job.incompleteSentence, descriptionsDone: step.described, descriptionsRequired: job.descriptionsRequired };
    }
    job.stage = step.stage; job.activity = step.activity; job.updatedAt = timestampFromMs(Date.now());
    if (step.files !== undefined) job.filesDone = step.files;
    if (step.tokens) {
      job.tokens += BigInt(step.tokens);
      job.priced = !switches.unpriced;
      job.estimatedUsdMicros = switches.unpriced ? 0n : job.tokens * 42n / 10n;
    }
    // The agent step opens the dedicated conversation of the repository.
    // A blueprint plans in a conversation of its own, which ends with the job.
    if (step.stage === Stage.PLANNING && !repo.agentId && !job.blueprint) Object.assign(repo, openChat(repo, job));
    tell(repo);
    soon(1, () => tick(repo, job));
  };
  const openChat = (repo: Repo, account: { harness: string; signInId: string; modelId: string; effortId: string }) => {
    const about = { harness: account.harness, signInId: account.signInId, modelId: account.modelId, effortId: account.effortId, runnerId: repo.runnerId };
    return options.chat?.open(repo.id, about) ?? { chatId: `architecture-chat-${repo.id}`, agentId: `architecture-agent-${repo.id}` };
  };
  const shape = (repo: Repo) => {
    if (repo.fixture) {
      const counts = repo.graphs[0]?.reader().info().counts as { files?: number; lines?: number } | undefined;
      return { files: counts?.files ?? 0, lines: counts?.lines ?? 0 };
    }
    const model = repo.model();
    const files = model.nodes.filter((node) => node.kind === Kind.FILE);
    const tracked = files.length + model.unassigned + model.unmapped.reduce((sum, row) => sum + row.files, 0);
    return { files: tracked, lines: files.reduce((sum, file) => sum + (file.lines ?? 0), 0) };
  };

  // ---- the questions ----
  const answerFor = (reader: GraphReader, question: string, itemIds: string[]) => {
    const words = question.toLowerCase().match(/[a-z]{4,}/g) ?? [];
    const flows = reader.summary().flows;
    const unknownItems = /payment|billing|invoice/i.test(question) ? ['server/payments'] : [];
    const approve = /approv/i.test(question) ? flows.find((flow) => flow.id === 'approve-import') : undefined;
    const flow = approve ?? flows.map((one) => ({ one, score: one.title.toLowerCase().split(/\W+/).filter((word) => word.length > 3 && words.some((typed) => typed.startsWith(word.slice(0, 5)))).length }))
      .sort((x, y) => y.score - x.score).find((scored) => scored.score > 0)?.one;
    if (flow && !itemIds.length) {
      // The approval goes on in the worker, so its walkthrough follows the job across the second boundary.
      const after = approve ? flows.find((one) => one.id === 'apply-import')?.steps.slice(3) ?? [] : [];
      const steps = [...(approve ? flow.steps.slice(0, -1) : flow.steps), ...after];
      const lines = steps.map((step, at) => `${at + 1}. **${step.label}**${step.crossesProcess ? ` (now in the ${step.process})` : ''}: ${step.note}`);
      const text = (approve
        ? 'Approving an import starts in the website, is decided by the server and is finished by the worker. The server does not wait for the worker: the queue of import jobs is the only thing that joins them.'
        : `${flow.description}`) + '\n\n' + lines.join('\n');
      // As on the server, an answer shows its first 14 items.
      return { text, items: steps.slice(0, 14).map((step) => ({ itemId: step.itemId, note: step.note })), walkthrough: true, unknownItems,
        title: approve ? 'Approving an import' : flow.title,
        followUps: approve ? ['What happens when the worker fails?', 'Where is the approval stored?', 'Who may approve an import?']
          : [`What starts ${flow.title.toLowerCase()}?`, 'Where does it store its data?'] };
    }
    if (itemIds.length) {
      const items = itemIds.map((id) => reader.item(id)).filter((item) => !!item);
      const lines = items.map((item) => `**${item.card.label}**: ${item.card.summary}` + (item.uses.length ? ` It uses ${item.uses.slice(0, 3).map((n) => n.card.label).join(', ')}.` : '')
        + (item.usedBy.length ? ` It is used by ${item.usedBy.slice(0, 3).map((n) => n.card.label).join(', ')}.` : ''));
      const around = items.flatMap((item) => [...item.usedBy.slice(0, 2), ...item.uses.slice(0, 2)].map((n) => ({ itemId: n.card.id, note: `Connected to ${item.card.label}.` })));
      const named = items.map((item) => ({ itemId: item.card.id, note: item.card.summary }));
      const first = items[0]?.card.label ?? 'the item';
      return { text: lines.join('\n\n') || 'The graph does not hold that item any more.', items: [...named, ...around.filter((one) => !named.some((n) => n.itemId === one.itemId))].slice(0, 12), walkthrough: false, unknownItems: [...unknownItems, ...itemIds.filter((id) => !reader.has(id))],
        title: items.length ? `About ${first}` : 'An item that is gone', followUps: [`What calls ${first}?`, `What does ${first} depend on?`] };
    }
    const hits = words.flatMap((word) => reader.search(word, []).hits.slice(0, 2)).filter((hit, at, list) => list.findIndex((other) => other.card.id === hit.card.id) === at).slice(0, 5);
    if (!hits.length) return { text: 'I could not find that in the graph. Ask about an area, a file or an address by its name.', items: [], walkthrough: false, unknownItems,
      title: 'Nothing matched', followUps: ['What are the main parts?', 'How is an import approved?'] };
    return {
      text: 'These parts of the repository are the closest match.\n\n' + hits.map((hit) => `- **${hit.card.label}**: ${hit.card.summary}`).join('\n'),
      items: hits.map((hit) => ({ itemId: hit.card.id, note: hit.card.summary })), walkthrough: false, unknownItems,
      title: `Closest to ${hits[0]!.card.label}`, followUps: [`What uses ${hits[0]!.card.label}?`, 'How is an import approved?'] };
  };
  const ask = (repo: Repo, text: string, itemIds: string[], graphId: string, posted = false) => {
    const saved = (graphId ? graphs.get(graphId)?.saved : undefined) ?? repo.graphs[0];
    if (!saved) throw new ConnectError('The repository has no saved graph to ask about.', Code.FailedPrecondition);
    if (!posted) options.chat?.say(repo.agentId, 'person', text);
    soon(2, () => {
      const made = answerFor(saved.reader(), text, itemIds);
      options.chat?.say(repo.agentId, 'agent', made.text);
      repo.answers.unshift({ id: `answer-${++serial}`, chatId: repo.chatId, graphId: saved.id, createdAt: timestampFromMs(Date.now()), ...made });
      repo.answers.length = Math.min(repo.answers.length, 8);
      tell(repo);
    });
  };

  // ---- the calls ----
  const graphOf = (graphId: string): GraphReader => {
    const found = graphs.get(graphId);
    if (!found) {
      const planned = blueprintOf(graphId);
      if (planned) return planned.planned.reader;
      throw new ConnectError(`No graph has the id "${graphId}".`, Code.NotFound);
    }
    return found.saved.reader();
  };
  const noItem = (id: string) => new ConnectError(`The graph holds no item "${id}".`, Code.NotFound);
  const needKey = (ctx: HandlerContext): string => {
    const key = ctx.requestHeader.get(KEY);
    if (!key) throw new ConnectError('The request key is invalid.', Code.InvalidArgument);
    return key;
  };
  const note = (method: string, repositoryId: string) => { calls.push({ method, repositoryId }); };
  // The messages are built as plain objects in the field names of the contract.
  const out = <T,>(value: unknown): T => value as T;

  const register = (router: ConnectRouter, needSession: (ctx: HandlerContext) => void): void => {
    router.service(ArchitectureService, {
      async *watchArchitecture(req, ctx) {
        needSession(ctx);
        note('WatchArchitecture', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        let dirty = false, wake = () => {};
        const push = () => { dirty = true; wake(); };
        const stop = () => wake();
        repo.watchers.add(push);
        ctx.signal.addEventListener('abort', stop);
        try {
          yield out({ change: { case: 'all', value: { states: [stateOf(repo)] } }, position: { value: position } });
          while (!ctx.signal.aborted) {
            if (dirty) { dirty = false; yield out({ change: { case: 'saved', value: stateOf(repo) }, position: { value: ++position } }); continue; }
            await new Promise<void>((resolve) => { wake = resolve; if (dirty || ctx.signal.aborted) resolve(); });
          }
        } finally {
          repo.watchers.delete(push);
          ctx.signal.removeEventListener('abort', stop);
        }
      },
      estimateArchitectureAnalysis(req, ctx) {
        needSession(ctx);
        note('EstimateArchitectureAnalysis', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        if (!req.checkout) throw new ConnectError('Choose the checkout to measure.', Code.InvalidArgument);
        if (switches.runnerOffline) throw new ConnectError('The runner that holds this checkout is offline.', Code.Unavailable);
        const { files, lines } = shape(repo);
        return out({ estimate: {
          files, bytes: BigInt(lines * 34 + files * 210), revision: repo.head, dirty: false, scanSecondsLow: Math.max(2, Math.round(files / 150)), scanSecondsHigh: Math.max(6, Math.round(files / 40)),
          agentMinutesLow: agentMinutes(files).low, agentMinutesHigh: agentMinutes(files).high, filesCached: repo.graphs.length ? Math.max(0, files - repo.changed.length) : 0,
        } });
      },
      startArchitectureAnalysis(req, ctx) {
        needSession(ctx);
        note('StartArchitectureAnalysis', req.repositoryId);
        const key = needKey(ctx);
        const repeated = startKeys.get(key);
        if (repeated) return out({ job: { ...repeated }, alreadyRunning: false });
        const repo = repoOf(req.repositoryId);
        if (repo.job?.state === JobState.RUNNING) return out({ job: { ...repo.job }, alreadyRunning: true });
        if (!req.checkout) throw new ConnectError('Choose the checkout to scan.', Code.InvalidArgument);
        if (req.useAgent && (!req.harness || !req.signInId)) throw new ConnectError('Choose the account that the agent uses.', Code.InvalidArgument);
        if (switches.runnerOffline) throw new ConnectError('The runner that holds this checkout is offline.', Code.FailedPrecondition);
        const refresh = req.refresh && repo.graphs.length > 0;
        const { files } = shape(repo);
        const now = timestampFromMs(Date.now());
        const job: Job = {
          id: `architecture-job-${++serial}`, repositoryId: repo.id, state: JobState.RUNNING, stage: Stage.SCANNING, checkout: req.checkout, runnerId: repo.runnerId, runnerName: repo.runnerName,
          useAgent: req.useAgent, refresh, harness: req.useAgent ? req.harness : '', signInId: req.useAgent ? req.signInId : '', modelId: req.useAgent ? req.modelId : '',
          effortId: req.useAgent ? req.effortId : '', filesDone: 0, filesTotal: files, activity: 'Waiting for the runner to start the scan.', startedAt: now, updatedAt: now, tokens: 0n,
          estimatedUsdMicros: 0n, priced: !switches.unpriced, failure: FailureKind.UNSPECIFIED, failureSentence: '', graphId: '', warnings: [], revision: repo.head,
          filesReused: refresh ? Math.max(0, files - Math.max(repo.changed.length, 2)) : 0,
          analysis: Analysis.UNSPECIFIED, incompleteSentence: '', retryAvailable: false, retry: false, descriptionsDone: 0, descriptionsRequired: 0, blueprint: false, review: false,
        };
        const kept = req.retry ? jobs.filter((one) => one.repositoryId === repo.id).at(-1) : undefined;
        if (req.retry && !kept?.retryAvailable) throw new ConnectError('Nothing is kept to retry. Start a new analysis.', Code.FailedPrecondition);
        if (kept) kept.retryAvailable = false;
        repo.job = job;
        repo.plan = stepsOf(repo, job);
        if (kept) {
          // A retry runs the agent again on the kept scan, so the scanning steps are left out.
          Object.assign(job, { retry: true, filesDone: files, stage: Stage.PLANNING, activity: 'Preparing the scan for the agent.' });
          repo.plan = repo.plan.filter((step) => step.stage !== Stage.SCANNING && step.stage !== Stage.TRANSFERRING);
        }
        if (failNext) {
          // The job fails at the first step of the stage where such a failure happens, or at its last step.
          const planned = failNext;
          failNext = undefined;
          const at = repo.plan.findIndex((step) => step.stage === FAILURES[planned.kind]!.at);
          repo.plan.splice(at < 0 ? repo.plan.length - 1 : at + 1, 0, { stage: FAILURES[planned.kind]!.at, activity: '', fail: planned });
        }
        jobs.push(job);
        startKeys.set(key, job);
        tell(repo);
        soon(1, () => tick(repo, job));
        return out({ job: { ...job }, alreadyRunning: false });
      },
      cancelArchitectureAnalysis(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        const job = jobs.find((one) => one.id === req.jobId);
        note('CancelArchitectureAnalysis', job?.repositoryId ?? '');
        if (!job) throw new ConnectError(`No job has the id "${req.jobId}".`, Code.NotFound);
        if (job.state === JobState.RUNNING) end(repos.get(job.repositoryId)!, job, JobState.CANCELLED, { activity: '', failure: FailureKind.UNSPECIFIED, failureSentence: '' });
        return out({ job: { ...job } });
      },
      startArchitectureBlueprint(req, ctx) {
        needSession(ctx);
        note('StartArchitectureBlueprint', req.repositoryId);
        const key = needKey(ctx);
        const repeated = startKeys.get(key);
        if (repeated) return out({ job: { ...repeated }, alreadyRunning: false });
        const repo = repoOf(req.repositoryId);
        if (!req.checkout) throw new ConnectError('Choose the checkout whose runner runs the agent.', Code.InvalidArgument);
        if (!req.harness || !req.signInId) throw new ConnectError('Choose the account that the agent uses.', Code.InvalidArgument);
        const specification = req.specification.trim(), change = req.change.trim(), specificationPath = req.specificationPath.trim().replace(/^\.\//, '');
        if (bytes(req.change) > 2000 || (change && (specification || specificationPath))) throw new ConnectError('A change holds at most 2,000 bytes and comes without a specification.', Code.InvalidArgument);
        if (!change && (!specification || bytes(req.specification) > 16_000)) throw new ConnectError('The specification is empty or longer than 16,000 bytes.', Code.InvalidArgument);
        if (change && !repo.blueprints.length) throw new ConnectError('The repository has no blueprint to change.', Code.NotFound);
        if (repo.job?.state === JobState.RUNNING) return out({ job: { id: repo.job.id }, alreadyRunning: true });
        if (switches.runnerOffline) throw new ConnectError('The runner that holds this checkout is offline.', Code.FailedPrecondition);
        const now = timestampFromMs(Date.now());
        const job: Job = {
          id: `architecture-job-${++serial}`, repositoryId: repo.id, state: JobState.RUNNING, stage: Stage.PLANNING, checkout: req.checkout, runnerId: repo.runnerId, runnerName: repo.runnerName,
          useAgent: true, refresh: false, harness: req.harness, signInId: req.signInId, modelId: req.modelId, effortId: req.effortId, filesDone: 0, filesTotal: 0,
          activity: 'Starting the agent.', startedAt: now, updatedAt: now, tokens: 0n, estimatedUsdMicros: 0n, priced: !switches.unpriced, failure: FailureKind.UNSPECIFIED,
          failureSentence: '', graphId: '', warnings: [], revision: '', filesReused: 0, analysis: Analysis.UNSPECIFIED, incompleteSentence: '', retryAvailable: false, retry: false,
          descriptionsDone: 0, descriptionsRequired: 0, blueprint: true, review: false,
        };
        repo.job = job;
        repo.planning = { specification, specificationPath, change };
        repo.plan = BLUEPRINT_STEPS.map((activity) => ({ stage: Stage.PLANNING, activity, tokens: 4_200 + activity.length * 97 }));
        if (failNext) {
          // A blueprint has only the agent's step, so any planned failure is the agent's.
          const planned = failNext;
          failNext = undefined;
          repo.plan.splice(1, 0, { stage: Stage.PLANNING, activity: '', fail: { kind: FailureKind.AGENT, sentence: planned.kind === FailureKind.AGENT ? 'The agent ended its turn without a blueprint.' : planned.sentence } });
        }
        jobs.push(job);
        startKeys.set(key, job);
        tell(repo);
        soon(1, () => tick(repo, job));
        return out({ job: { ...job }, alreadyRunning: false });
      },
      startArchitectureReview(req, ctx) {
        needSession(ctx);
        note('StartArchitectureReview', req.repositoryId);
        const key = needKey(ctx);
        const repeated = startKeys.get(key);
        if (repeated) return out({ job: { ...repeated } });
        const repo = repoOf(req.repositoryId);
        if (!req.checkout) throw new ConnectError('Choose the checkout whose runner runs the agent.', Code.InvalidArgument);
        if (!req.harness || !req.signInId) throw new ConnectError('Choose the account that the agent uses.', Code.InvalidArgument);
        if (repo.job?.state === JobState.RUNNING) throw new ConnectError('Another analysis, blueprint or review is running. A review starts after it ends.', Code.FailedPrecondition);
        const newest = repo.blueprints[0];
        if (!newest) throw new ConnectError('The repository has no blueprint yet.', Code.NotFound);
        if (req.version && req.version !== newest.version) throw new ConnectError('The blueprint has a newer version than the one shown. Review the newest version.', Code.FailedPrecondition);
        if (switches.runnerOffline) throw new ConnectError('The runner that holds this checkout is offline.', Code.FailedPrecondition);
        const now = timestampFromMs(Date.now());
        const job: Job = {
          id: `architecture-job-${++serial}`, repositoryId: repo.id, state: JobState.RUNNING, stage: Stage.PLANNING, checkout: req.checkout, runnerId: repo.runnerId, runnerName: repo.runnerName,
          useAgent: true, refresh: false, harness: req.harness, signInId: req.signInId, modelId: req.modelId, effortId: req.effortId, filesDone: 0, filesTotal: 0,
          activity: 'Starting the agent.', startedAt: now, updatedAt: now, tokens: 0n, estimatedUsdMicros: 0n, priced: !switches.unpriced, failure: FailureKind.UNSPECIFIED,
          failureSentence: '', graphId: '', warnings: [], revision: '', filesReused: 0, analysis: Analysis.UNSPECIFIED, incompleteSentence: '', retryAvailable: false, retry: false,
          descriptionsDone: 0, descriptionsRequired: 0, blueprint: true, review: true,
        };
        repo.job = job;
        repo.reviewing = newest.id;
        repo.plan = REVIEW_STEPS.map((activity) => ({ stage: Stage.PLANNING, activity, tokens: 3_100 + activity.length * 89 }));
        if (failNext) {
          const planned = failNext;
          failNext = undefined;
          repo.plan.splice(1, 0, { stage: Stage.PLANNING, activity: '', fail: { kind: FailureKind.AGENT, sentence: planned.kind === FailureKind.AGENT ? 'The agent ended two turns without submitting a review, also after a reminder.' : planned.sentence } });
        }
        jobs.push(job);
        startKeys.set(key, job);
        tell(repo);
        soon(1, () => tick(repo, job));
        return out({ job: { ...job } });
      },
      undoArchitectureBlueprint(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        note('UndoArchitectureBlueprint', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        if (repo.job?.state === JobState.RUNNING && repo.job.blueprint) throw new ConnectError('A blueprint is being planned. Undo waits for it.', Code.FailedPrecondition);
        if (!repo.blueprints.length) throw new ConnectError('The repository has no blueprint.', Code.NotFound);
        if (repo.blueprints.length < 2) throw new ConnectError('The blueprint has no earlier version.', Code.FailedPrecondition);
        repo.blueprints.shift();
        tell(repo);
        return out({ blueprint: stateOf(repo).blueprint });
      },
      setArchitectureMapForAgents(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        note('SetArchitectureMapForAgents', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        repo.mapForAgents = req.on;
        tell(repo);
        return out({});
      },
      getArchitectureGraph(req, ctx) {
        needSession(ctx);
        note('GetArchitectureGraph', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        const planned = req.graphId ? repo.blueprints.find((one) => one.id === req.graphId) : undefined;
        if (planned) return out({ graph: planned.reader.summary() });
        const saved = req.graphId ? repo.graphs.find((one) => one.id === req.graphId) : repo.graphs[0];
        if (!saved) throw new ConnectError(req.graphId ? `The repository has no graph "${req.graphId}".` : 'The repository has no saved graph.', Code.NotFound);
        return out({ graph: saved.reader().summary() });
      },
      getArchitectureSystem(req, ctx) {
        needSession(ctx);
        const ids = req.repositoryIds;
        note('GetArchitectureSystem', ids.join(','));
        if (ids.length < 2 || ids.length > 8 || new Set(ids).size !== ids.length || ids.some((id) => !id)) {
          throw new ConnectError('Choose two to eight different repositories.', Code.InvalidArgument);
        }
        // The view only reads. A repository without a saved graph is named as missing, and nothing is analysed.
        const parts = ids.map((id) => {
          const repo = repoOf(id), saved = repo.graphs[0];
          if (!saved) return { part: { repositoryId: id, name: repo.name, missing: true }, facts: undefined, cards: [] };
          const board = saved.reader().board('', 0, [], []);
          return { part: { repositoryId: id, name: repo.name, missing: false, board: board && { ...board, graphId: saved.id } }, facts: saved.reader().systemFacts(), cards: board?.cards ?? [] };
        });
        return out({ system: { parts: parts.map((one) => one.part), links: systemLinks(parts) } });
      },
      getArchitectureBoard(req, ctx) {
        needSession(ctx);
        note('GetArchitectureBoard', graphs.get(req.graphId)?.repo.id ?? '');
        if (req.itemIds.length > MAX_FOCUSED_CARDS) throw new ConnectError(`A focused board holds at most ${MAX_FOCUSED_CARDS} items.`, Code.InvalidArgument);
        if (req.componentPaths.length > 256 || req.componentPaths.some((path) =>
          bytes(path) > 1024 || /[\\\0]/.test(path) || path.split('/').some((part) => !part || part === '.' || part === '..' || part.toLowerCase() === '.git'))) {
          throw new ConnectError('The component paths are invalid.', Code.InvalidArgument);
        }
        const graph = graphOf(req.graphId);
        const board = req.itemIds.length
          ? graph.focusedBoard(req.itemIds, req.hiddenKinds, req.hiddenStatuses)
          : graph.board(req.itemId, req.page, req.hiddenKinds, req.hiddenStatuses);
        if (!board) throw noItem(req.itemIds[0] ?? req.itemId);
        const components = req.componentPaths.length
          ? graph.components(board, req.componentPaths).map((item) => create(ArchitectureComponentPlacementSchema, item)) : [];
        return out({ board: { ...board, components } });
      },
      getArchitectureItem(req, ctx) {
        needSession(ctx);
        note('GetArchitectureItem', graphs.get(req.graphId)?.repo.id ?? '');
        const item = graphOf(req.graphId).item(req.itemId);
        if (!item) throw noItem(req.itemId);
        return out({ item });
      },
      getArchitectureConnection(req, ctx) {
        needSession(ctx);
        note('GetArchitectureConnection', graphs.get(req.graphId)?.repo.id ?? '');
        const page = graphOf(req.graphId).connection(req.from, req.to, req.page);
        if (!page) throw noItem(graphOf(req.graphId).has(req.from) ? req.to : req.from);
        return out(page);
      },
      searchArchitecture(req, ctx) {
        needSession(ctx);
        note('SearchArchitecture', graphs.get(req.graphId)?.repo.id ?? '');
        if (bytes(req.query) > 200) throw new ConnectError('A search holds at most 200 bytes.', Code.InvalidArgument);
        return out(graphOf(req.graphId).search(req.query, req.kinds));
      },
      traceArchitecturePath(req, ctx) {
        needSession(ctx);
        note('TraceArchitecturePath', graphs.get(req.graphId)?.repo.id ?? '');
        const reader = graphOf(req.graphId);
        for (const id of [req.from, req.to]) if (!reader.has(id)) throw noItem(id);
        return out({ flow: reader.path(req.from, req.to) });
      },
      saveArchitectureCorrection(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        note('SaveArchitectureCorrection', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        const given = req.correction;
        if (!given?.kind) throw new ConnectError('Say what the correction changes.', Code.InvalidArgument);
        if (!given.itemId) throw new ConnectError('Name the item of the correction.', Code.InvalidArgument);
        if (bytes(given.text) > 2000) throw new ConnectError('The text of a correction holds at most 2,000 bytes.', Code.InvalidArgument);
        const at = given.id ? repo.corrections.findIndex((one) => one.id === given.id) : -1;
        if (given.id && at < 0) throw new ConnectError(`The repository has no correction "${given.id}".`, Code.NotFound);
        if (given.kind === CorrectionKind.SAVE_FLOW && (!given.text.trim() || bytes(given.text) > 120 || given.steps.length < 2 || given.steps.length > 24)) {
          throw new ConnectError('A saved flow needs a title of one line of at most 120 bytes and 2 to 24 steps.', Code.InvalidArgument);
        }
        // An edit of a step or of a stop of the tour finds its step in the newest graph, as on the server.
        let step = 0;
        if (given.kind === CorrectionKind.EDIT_FLOW_STEP || given.kind === CorrectionKind.EDIT_TOUR_STOP) {
          const summary = repo.graphs[0]?.reader().summary() as (GraphSummary & { tour: TourStop[]; screens: { walkthrough?: Flow }[] }) | undefined;
          if (!summary) throw new ConnectError('The repository has no saved graph to correct.', Code.FailedPrecondition);
          let shown: { itemId: string; correctionId?: string }[] = [];
          if (given.kind === CorrectionKind.EDIT_FLOW_STEP) {
            if (!given.flowId) throw new ConnectError('Name the flow of the step.', Code.InvalidArgument);
            if (given.flowId.startsWith('saved:')) throw new ConnectError('A flow that a person saved changes by saving it again.', Code.InvalidArgument);
            if (bytes(given.text) > 400) throw new ConnectError('The note of a step is text of at most 400 bytes.', Code.InvalidArgument);
            if (given.toItemId === 'sys') throw new ConnectError('A step of a flow shows a part of the system, not the whole system.', Code.InvalidArgument);
            shown = [...(summary.flows ?? []), ...(summary.screens ?? []).flatMap((screen) => (screen.walkthrough ? [screen.walkthrough] : []))].find((flow) => flow.id === given.flowId)?.steps ?? [];
          } else {
            if (!given.title.trim() || bytes(given.title) > 120 || /[\r\n]/.test(given.title)) throw new ConnectError('A stop of the tour needs a title of one line of at most 120 bytes.', Code.InvalidArgument);
            shown = summary.tour ?? [];
          }
          const replaced = given.id ? shown.findIndex((one) => one.correctionId === given.id) : -1;
          step = replaced >= 0 ? replaced : stepAt(shown.map((one) => one.itemId), given.step, given.itemId);
          if (step < 0) throw new ConnectError(given.kind === CorrectionKind.EDIT_FLOW_STEP ? 'The newest graph has no such step in this flow.' : 'The newest graph has no such stop in the tour.', Code.NotFound);
        }
        const correction: Correction = {
          id: given.id || `correction-${++serial}`, kind: given.kind, itemId: given.itemId, toItemId: given.toItemId, text: given.text, status: given.status, linkKind: given.linkKind,
          ...(given.kind === CorrectionKind.SAVE_FLOW && { steps: given.steps.map((step) => ({ itemId: step.itemId, note: step.note })) }),
          ...(given.kind === CorrectionKind.EDIT_FLOW_STEP && { flowId: given.flowId, step, toItemId: given.toItemId || given.itemId, text: given.text.trim() }),
          ...(given.kind === CorrectionKind.EDIT_TOUR_STOP && { step, title: given.title.trim(), text: given.text.trim() }),
          createdAt: at >= 0 ? repo.corrections[at]!.createdAt : timestampFromMs(Date.now()), applied: false,
        };
        if (at >= 0) repo.corrections[at] = correction; else repo.corrections.push(correction);
        repo.version++;
        tell(repo);
        const listed = repo.graphs[0]?.reader().summary().corrections.find((one) => one.id === correction.id);
        return out({ correction: listed ?? correction });
      },
      removeArchitectureCorrection(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        note('RemoveArchitectureCorrection', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        const before = repo.corrections.length;
        repo.corrections = repo.corrections.filter((one) => one.id !== req.correctionId);
        if (repo.corrections.length !== before) { repo.version++; tell(repo); }
        return {};
      },
      askArchitecture(req, ctx) {
        needSession(ctx);
        needKey(ctx);
        note('AskArchitecture', req.repositoryId);
        const repo = repoOf(req.repositoryId);
        if (!req.text.trim()) throw new ConnectError('Type a question.', Code.InvalidArgument);
        if (bytes(req.text) > 8000) throw new ConnectError('A question holds at most 8,000 bytes.', Code.InvalidArgument);
        if (req.itemIds.length > 12) throw new ConnectError('A question names at most 12 items.', Code.InvalidArgument);
        if (!repo.graphs.length) throw new ConnectError('The repository has no saved graph to ask about.', Code.FailedPrecondition);
        if (req.graphId && repo.blueprints.some((one) => one.id === req.graphId)) throw new ConnectError('A blueprint has no code to ask about. Ask about the scanned map.', Code.FailedPrecondition);
        // The agent runs on the runner of the checkout, as on the real server, so an offline runner refuses the question and is named.
        if (switches.runnerOffline) {
          throw new ConnectError(repo.runnerName ? `The runner ${repo.runnerName} is offline, so the Architecture agent cannot answer.`
            : 'The runner that holds the checkout is offline, so the Architecture agent cannot answer.', Code.Unavailable);
        }
        if (!repo.agentId) {
          if (!req.harness || !req.signInId) throw new ConnectError('Choose the account of the Architecture conversation.', Code.InvalidArgument);
          Object.assign(repo, openChat(repo, req));
          tell(repo);
        }
        ask(repo, req.text, req.itemIds, req.graphId);
        return { chatId: repo.chatId, agentId: repo.agentId };
      },
      async *exportArchitecture(req, ctx) {
        needSession(ctx);
        note('ExportArchitecture', graphs.get(req.graphId)?.repo.id ?? '');
        if (!req.format) throw new ConnectError('Choose the form of the file.', Code.InvalidArgument);
        const graph = graphOf(req.graphId);
        let file = req.format === ArchitectureExportFormat.HTML ? undefined : graph.export(req.format, req.contents);
        if (!file) {
          // The page needs the viewer files of the real server, which only a module with Node reads.
          const { renderPage } = await import('./architecture-page.ts');
          const name = (graph.info().title || 'architecture').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'architecture';
          file = { fileName: `${name}-architecture.html`, mediaType: 'text/html; charset=utf-8', data: renderPage(pageData(graph.pageInput(), req.contents)) };
        }
        const part = 64 * 1024;
        for (let at = 0; at === 0 || at < file.data.length; at += part) {
          yield at === 0 ? { data: file.data.slice(0, part), fileName: file.fileName, mediaType: file.mediaType } : { data: file.data.slice(at, at + part) };
        }
      },
    });
  };

  /** The switches for tests. */
  const control = {
    /** Changes the speed of jobs, the pricing of tokens, or whether the runner of every checkout is online. */
    set(change: Partial<Switches>) {
      Object.assign(switches, change);
      if (change.stepMs !== undefined) for (const entry of pending) { clearTimeout(entry.timer); entry.timer = undefined; arm(entry); }
      if (change.runnerOffline !== undefined) tellAll();
      options.onSwitch?.({ ...switches });
    },
    /** Makes the next job that starts fail with this kind, at the stage where such a failure happens. */
    failNext(kind: FailureKind, sentence = FAILURES[kind]?.sentence ?? FAILURES[FailureKind.OTHER]!.sentence) { failNext = { kind: FAILURES[kind] ? kind : FailureKind.OTHER, sentence }; },
    /** Says that files of the checkout changed since the newest graph. The page then shows the graph as stale. */
    stale(repositoryId: string, paths?: string[]) {
      const repo = repoOf(repositoryId);
      const files = repo.model().nodes.filter((node) => node.kind === Kind.FILE).map((node) => node.path!);
      repo.changed = paths ?? [files[0]!, files[Math.min(7, files.length - 1)]!, 'docs/notes.md'];
      repo.head = revisionOf(`${repo.id}:head:${++serial}`);
      tell(repo);
    },
    /**
     * Says that a team's task finished with commits that touched these paths. The paths become changes of the checkout,
     * so the next refresh lists them under the task.
     */
    finishTask(repositoryId: string, task: FinishedTask) {
      const repo = repoOf(repositoryId);
      repo.finished.push(task);
      repo.changed = [...new Set([...repo.changed, ...task.paths])];
      repo.head = revisionOf(`${repo.id}:head:${++serial}`);
      tell(repo);
    },
    /** Saves the sample graph of a repository at once, as a finished analysis without an agent would, and tells the watchers. */
    saveSample(repositoryId: string) {
      const repo = repoOf(repositoryId);
      saveGraph(repo, { id: '', useAgent: false }, [], Date.now());
      tell(repo);
    },
    /** Moves every waiting step once: the running jobs and the answers that are due. Only needed with stepMs 0. */
    advance(times = 1) {
      for (let n = 0; n < times; n++) for (const entry of [...pending]) { if (entry.timer === undefined) { pending.delete(entry); entry.run(); } }
    },
    /** Every job that was ever started, oldest first. */
    jobs: () => jobs.map((job) => ({ ...job })),
    /** Every call that the service answered, oldest first. */
    calls,
    state: (repositoryId: string) => stateOf(repoOf(repositoryId)),
    switches: () => ({ ...switches }),
    /** Applies switches written as text, for the control address of serve.ts. It returns one sentence on what is set now. */
    steer(query: Record<string, string | undefined>): string {
      const kinds: Record<string, FailureKind> = { offline: FailureKind.RUNNER_OFFLINE, scan: FailureKind.SCAN, large: FailureKind.TOO_LARGE, agent: FailureKind.AGENT, interrupted: FailureKind.INTERRUPTED, other: FailureKind.OTHER };
      if (query.step !== undefined) control.set({ stepMs: Math.max(0, Number(query.step) || 0) });
      if (query.unpriced !== undefined) control.set({ unpriced: query.unpriced === '1' });
      if (query.offline !== undefined) control.set({ runnerOffline: query.offline === '1' });
      if (query.describing !== undefined) control.set({ describing: query.describing === '1' });
      if (query.fail !== undefined) { if (kinds[query.fail]) control.failNext(kinds[query.fail]!); else failNext = undefined; }
      if (query.stale) control.stale(query.stale, query.paths ? query.paths.split(',') : undefined);
      if (query.advance !== undefined) control.advance(Number(query.advance) || 1);
      return `stepMs ${switches.stepMs}, unpriced ${switches.unpriced}, runnerOffline ${switches.runnerOffline}, failNext ${failNext ? FailureKind[failNext.kind] : 'none'}, jobs started ${jobs.length}.`;
    },
  };

  return {
    register, control,
    /** The name of the service, for the list that GetServer returns. */
    service: ArchitectureService.typeName,
    /** A message that the person sent in the dedicated conversation is a question too. The caller already stored it. */
    followUp(agentId: string, text: string) {
      const repo = [...repos.values()].find((one) => one.agentId === agentId);
      if (repo?.graphs.length) ask(repo, text, [], '', true);
      return !!repo;
    },
    /** The conversation of a repository, when it has one. */
    chatOf: (repositoryId: string) => { const repo = repos.get(repositoryId); return repo?.agentId ? { chatId: repo.chatId, agentId: repo.agentId } : undefined; },
    /** Gives a repository its conversation before any question, as a job with an agent would have. */
    adoptChat(repositoryId: string, chat: { chatId: string; agentId: string }) { Object.assign(repoOf(repositoryId), chat); },
  };
}
export type SampleArchitecture = ReturnType<typeof sampleArchitecture>;

interface SystemLink {
  fromRepositoryId: string; from: string; fromPart: string; toRepositoryId: string; to: string; toPart: string; basis: Basis; label: string; connections: number; kind: LinkKind;
  calls: { path: string; line: number; method: string; address: string; endpoint: string; match: string; procedure: string }[];
}

interface DeployableCard { id: string; kind: Kind; areaKind: AreaKind; process: string }

/**
 * The deployable part of a fact, as the Go server finds it: the card of the fact when that card is an area of the kind
 * interface, service or worker, or an area of no kind whose files run in one process. Otherwise it is the one such area
 * of the fact's process, and empty when no one area runs that process.
 */
function deployables(cards: readonly DeployableCard[]): (card: string, process: string) => string {
  const own = new Set<string>(), byProcess = new Map<string, string>(), shared = new Set<string>();
  for (const card of cards) {
    const deployable = card.kind === Kind.AREA && (DEPLOYABLE.has(card.areaKind) || (card.areaKind === AreaKind.UNSPECIFIED && !!card.process));
    if (!deployable) continue;
    own.add(card.id);
    if (card.process) { if (byProcess.has(card.process)) shared.add(card.process); byProcess.set(card.process, card.id); }
  }
  for (const process of shared) byProcess.delete(process);
  return (card, process) => (own.has(card) ? card : (process && byProcess.get(process)) || '');
}
const DEPLOYABLE = new Set([AreaKind.INTERFACE, AreaKind.SERVICE, AreaKind.WORKER]);

/**
 * Joins the unanswered calls of each repository with what the others answer, as the Go server does. A remote procedure
 * call goes to the one handler of the same full procedure among the other repositories, and stays unlinked when two
 * repositories handle it. A web request goes to the endpoint of the highest rank among the other repositories, and the
 * repository named first wins a tie. Every such link is inferred, because no scan observed it.
 */
function systemLinks(parts: { part: { repositoryId: string }; facts: SystemFacts | undefined; cards: readonly DeployableCard[] }[]): SystemLink[] {
  const links: SystemLink[] = [];
  const index = new Map<string, SystemLink>();
  const partOf = parts.map((one) => deployables(one.cards));
  type End = { at: number; card: string; process: string };
  const add = (kind: LinkKind, fromEnd: End, toEnd: End, label: string, call: SystemLink['calls'][number]) => {
    const fromId = parts[fromEnd.at]!.part.repositoryId, from = fromEnd.card, fromPart = partOf[fromEnd.at]!(fromEnd.card, fromEnd.process);
    const toId = parts[toEnd.at]!.part.repositoryId, to = toEnd.card, toPart = partOf[toEnd.at]!(toEnd.card, toEnd.process);
    const key = [kind, fromId, from, fromPart, toId, to, toPart].join('\u0000');
    let link = index.get(key);
    if (!link) {
      link = { fromRepositoryId: fromId, from, fromPart, toRepositoryId: toId, to, toPart, basis: Basis.INFERRED, label, connections: 0, kind, calls: [] };
      index.set(key, link);
      links.push(link);
    }
    link.connections++;
    if (link.calls.length < 20) link.calls.push(call);
  };
  const sent = new Set<string>();
  parts.forEach((caller, from) => {
    for (const call of caller.facts?.calls ?? []) {
      const found = parts.flatMap((answerer, to) => (to === from ? [] : (answerer.facts?.handlers ?? []).filter((one) => one.procedure === call.procedure).map((handler) => ({ to, handler }))));
      if (found.length !== 1) continue;
      const { to, handler } = found[0]!;
      sent.add([from, call.path, call.line].join('\u0000'));
      add(LinkKind.RPC, { at: from, card: call.card, process: call.process }, { at: to, card: handler.card, process: handler.process }, handler.label,
        { path: call.path, line: call.line, method: '', address: call.address, endpoint: handler.item, match: 'exact', procedure: call.procedure });
    }
  });
  parts.forEach((caller, from) => {
    for (const request of caller.facts?.requests ?? []) {
      if (sent.has([from, request.path, request.line].join('\u0000'))) continue;
      const segments = requestSegments(request.address);
      const method = request.method.toUpperCase();
      let best: { at: number; endpoint: SystemFacts['endpoints'][number]; quality: string; rank: number } | undefined;
      parts.forEach((answerer, to) => {
        if (to === from) return;
        for (const endpoint of answerer.facts?.endpoints ?? []) {
          const { quality, rank } = score(method, segments, route(endpoint.method, endpoint.address));
          if (quality !== 'none' && rank > (best?.rank ?? -1)) best = { at: to, endpoint, quality, rank };
        }
      });
      if (!best) continue;
      add(LinkKind.HTTP, { at: from, card: request.card, process: request.process }, { at: best.at, card: best.endpoint.card, process: best.endpoint.process }, best.endpoint.label,
        { path: request.path, line: request.line, method, address: request.address, endpoint: best.endpoint.item, match: best.quality, procedure: '' });
    }
  });
  return links;
}
export type { ArchitectureCorrection, GraphInfo };
