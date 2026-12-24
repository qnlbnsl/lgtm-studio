// Settings → Stall watch, Settings → Workflow and the Workflows page on a server (item s2-rest-D-W of
// docs/specs/2026-12-02-rest-of-the-website-design.md).
//
// The website is the real build. A fixture server answers the watches that the pages need, SettingsService and
// WorkflowService, and keeps the overrides and their versions in memory, so each check sees what the website sent and
// what it drew. The paired checks D1 to D5 run the real server and runner; these checks cover the website's half.
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { Code, ConnectError, type ConnectRouter, type HandlerContext } from '@connectrpc/connect';
import { AgentRole, AgentService, AgentState } from '@lgtm/api/agents';
import { RunnerService, RunnerState } from '@lgtm/api/runners';
import { GithubAs, ProjectKind, ProjectService, type Project } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import { SettingsService } from '@lgtm/api/settings';
import { MoveActor, PhaseScope, ReviewVendorRule, SprintLane, WorkflowSchema, WorkService, type Workflow } from '@lgtm/api/work';
import { DefinitionState, WorkflowService, type WorkflowDiagnostic, type WorkflowRun } from '@lgtm/api/workflows';
import { create } from '@bufbuild/protobuf';
import { expect, type Page } from '@playwright/test';
import { controlledAgentWatch, serveAgentServer } from './agent-server';
import { serveWebsite, test } from './repository-server';
import { definitionRoutes, type DefinitionStore, type Kept } from './studio/workflows';

const exact = { exact: true };
const machine = { id: 'wf-machine', name: 'Studio host', state: RunnerState.ONLINE, agentLimit: 4, hostsServer: true };
const folder = { id: 'wf-folder', runnerId: machine.id, resolvedPath: '/fixture/wf' };
export const repository = { id: 'wf-repo', name: 'Workflow repository', mainBranch: 'main', folders: [folder] };
const project = { id: 'wf-project', name: 'Workflow project', goal: 'Edit the build loop.', leadAgentId: 'wf-lead', repositoryId: repository.id, folderId: folder.id,
  runnerId: machine.id, branch: 'lgtm/workflow-project', kind: ProjectKind.WORK, archived: false, settings: { autoMergeFix: true, nightlyFullRun: true } };
const lead = { id: 'wf-lead', name: 'Project lead', projectId: project.id, runnerId: machine.id, role: AgentRole.PROJECT_LEAD, harness: 'claude', state: AgentState.STOPPED, threadRevision: 1n };

// The shipped workflow of the fixture: a phase of the project and three of a sprint, none with blocks.
export const shipped = {
  version: 1, id: 'build-loop', name: 'Build loop',
  agents: [
    { id: 'lead', profile: 'lead', starts: ['builder', 'test-writer', 'reviewer'], delegatesTo: ['builder', 'test-writer', 'reviewer'], resultsFrom: ['builder', 'test-writer', 'reviewer'], approves: ['define'], folder: 1, work: 1, workArea: 3 },
    { id: 'builder', profile: 'builder', folder: 1, work: 1, workArea: 3 },
    { id: 'test-writer', profile: 'test-writer', folder: 1, work: 2, workArea: 3 },
    { id: 'reviewer', profile: 'reviewer', folder: 2, work: 3, workArea: 3 },
  ],
  phases: [
    { id: 'define', name: 'Define', scope: PhaseScope.PROJECT, lane: SprintLane.PLANNED, steps: 'Agree the end result.', first: true },
    { id: 'plan', name: 'Plan', scope: PhaseScope.SPRINT, lane: SprintLane.PLANNED, steps: 'Write the plan.', first: true },
    { id: 'build', name: 'Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS, steps: 'Build the plan.' },
    { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE, steps: '' },
  ],
  moves: [
    { fromPhaseId: 'plan', toPhaseId: 'build', by: MoveActor.LEAD, label: 'Plans agreed' },
    { fromPhaseId: 'build', toPhaseId: 'plan', by: MoveActor.LEAD, label: 'Plan wrong' },
    { fromPhaseId: 'build', toPhaseId: 'done', by: MoveActor.LEAD, gate: 'tasks_done', label: 'All teams merged' },
  ],
  settings: { tests: true, agentReview: true, planReview: true, reviewVendor: ReviewVendorRule.OTHER_PREFERRED, testsFirst: true,
    stuckPoints: 12, stuckSharePercent: 30, stuckRounds: 3, fullRounds: 3, approvalFromRound: 5, mockupApprovalBeforePlanning: true },
};
// The mock's values of the stall watch.
const stall = { on: true, workerMinutes: 10, leadMinutes: 20, assignedMinutes: 5, wakeOnce: true, replaceAfter: 3, usageWaitMinutes: 5, usageTries: 12, crashRestarts: 1, teamIdleMinutes: 60 };

const untilAborted = (signal: AbortSignal) => new Promise<void>((done) => {
  if (signal.aborted) done();
  else signal.addEventListener('abort', () => done(), { once: true });
});

// A watch that sends its snapshot on open, then every frame that the fixture sends to all open watches.
function feed<F>() {
  const subscribers = new Set<(frame: F) => void>();
  return {
    send(frame: F) { for (const s of subscribers) s(frame); },
    async *open(first: () => F, signal: AbortSignal): AsyncGenerator<F> {
      const queue: F[] = [first()];
      let wake = () => {};
      const subscriber = (frame: F) => { queue.push(frame); wake(); };
      subscribers.add(subscriber);
      try {
        while (!signal.aborted) {
          while (queue.length) yield queue.shift()!;
          await Promise.race([new Promise<void>((done) => { wake = done; }), untilAborted(signal)]);
        }
      } finally { subscribers.delete(subscriber); }
    },
  };
}

interface Call { method: string; key: string | null; body: Record<string, unknown> }
function fixture() {
  const calls: Call[] = [];
  const record = (method: string, context: HandlerContext, body: Record<string, unknown>) => {
    calls.push({ method, key: context.requestHeader.get('Lgtm-Request-Key'), body });
  };
  const state = {
    templates: undefined as Workflow | undefined,
    settings: { revision: 7n, removeAgentCredits: false, publicAddress: '', githubAs: GithubAs.UNSPECIFIED, stall: { ...stall } } as Record<string, unknown> & { revision: bigint },
    // The overrides by their place: 'service', or the identifier of a repository.
    overrides: new Map<string, Kept[]>(),
    // The files of the main checkout that a save or a person changed.
    checkout: new Map<string, string | undefined>(),
    choices: new Map<string, string>(), proposals: new Map() as NonNullable<DefinitionStore['proposals']>,
    diagnostics: [] as Partial<WorkflowDiagnostic>[], run: undefined as Partial<WorkflowRun> | undefined, projectRun: undefined as Partial<NonNullable<Project['run']>> | undefined, stage: true,
    clock: Date.parse('2026-12-02T09:00:00Z'),
  };
  const settingsFeed = feed<object>();
  const view = () => ({ settings: state.settings, effectivePublicAddress: 'https://127.0.0.1:8443' });
  const definitions = definitionRoutes({ shipped: () => state.templates ?? create(WorkflowSchema, shipped), places: state.overrides, repositories: [repository], choices: state.choices, proposals: state.proposals, written: new Set(), checkout: state.checkout,
    now: () => state.clock += 60_000, diagnostics: () => state.diagnostics, run: () => state.run, called: record });
  function routes(router: ConnectRouter) {
    router.rpc(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', contract: WEB_CONTRACT, signedIn: true,
      services: [ProjectService.typeName, AgentService.typeName, WorkService.typeName, SettingsService.typeName, WorkflowService.typeName],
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
      yield { change: { case: 'all', value: { projects: [{ ...project, run: state.projectRun }] } } };
      await untilAborted(signal);
    });
    router.rpc(AgentService.method.watchAgents, async function* (_, { signal }) {
      yield { change: { case: 'all', value: { agents: [lead] } } };
      await untilAborted(signal);
    });
    for (const method of [WorkService.method.watchSprints, WorkService.method.watchTasks, WorkService.method.watchChannels, WorkService.method.watchPosts,
      WorkService.method.watchProjectStages, AgentService.method.watchThread, AgentService.method.watchHarnessChoices]) {
      controlledAgentWatch(method).register(router);
    }
    router.rpc(WorkService.method.getWorkflow, () => ({ workflow: shipped }));

    router.service(SettingsService, {
      watchServiceSettings: (_, { signal }) => settingsFeed.open(() => ({ change: { case: 'all', value: { views: [view()] } } }), signal),
      setServiceSettings: (request, context) => {
        record('setServiceSettings', context, { baseRevision: request.baseRevision, settings: request.settings });
        if (request.baseRevision !== state.settings.revision) throw new ConnectError('The settings changed since you opened them.', Code.Aborted);
        state.settings = { ...request.settings, revision: state.settings.revision + 1n } as typeof state.settings;
        settingsFeed.send({ change: { case: 'saved', value: view() } });
        return { settings: state.settings };
      },
    });

    definitions.register(router);
  }
  return {
    routes, calls, state,
    callsOf: (method: string) => calls.filter((c) => c.method === method),
    /** Another page saves a version of the place, as a second browser would. */
    saveElsewhere(place: string, edit: (w: Workflow) => void) {
      const kept = state.overrides.get(place)!, w = structuredClone(kept.at(-1)!.workflow!);
      edit(w);
      // Another tab's save replaces the proposal of a repository and leaves the other versions.
      const proposal = kept.find((k) => k.state === DefinitionState.PROPOSED);
      if (proposal) proposal.state = DefinitionState.REJECTED;
      state.overrides.set(place, [...kept, { version: kept.at(-1)!.version + 1, savedAt: state.clock, workflow: w, ...(proposal && { state: DefinitionState.PROPOSED }) }]);
    },
  };
}

export type Fixture = ReturnType<typeof fixture>;
export const workflowTest = test.extend<{ site: { origin: string; server: Fixture } }>({
  // The test server signs its own certificate. A `use` in a shared file would reach only the first spec that a worker loads.
  ignoreHTTPSErrors: true,
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      const server = fixture();
      const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
      try {
        const allowed = new Set([web.origin, peer.origin]);
        await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
        await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
        await use({ origin: web.origin, server });
      } finally {
        await peer.stop();
      }
    } finally {
      await web.stop();
    }
  },
});
