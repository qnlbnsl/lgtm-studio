import { create, type DescMessage, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient, createRouterTransport } from '@connectrpc/connect';
import { AgentService, WatchAgentsResponseSchema, WatchHarnessChoicesResponseSchema } from '@lgtm/api/agents';
import { ClientService } from '@lgtm/api/clients';
import { MapService } from '@lgtm/api/map';
import { PreviewService } from '@lgtm/api/preview';
import { ProjectService, RepositorySchema, WatchProjectsResponseSchema } from '@lgtm/api/projects';
import { SessionService } from '@lgtm/api/session';
import type { holdDelivery } from './agent-server';
import { emptyState } from '../../src/data';
import { store, update } from '../../src/lib';
import {
  currentChoices, currentLead, currentMachine, projectAwaitingJoin, projectReady, startAgentRecords,
  type WatchDelivery,
} from '../../src/server/agent-records';
import { captureSession, connect, refreshAgents, type SessionScope } from '../../src/server/sync';
import type { State } from '../../src/types';

function recordFeed<S extends DescMessage>(schema: S) {
  type Step = MessageInitShape<S> | Code;
  const attempts: { sent: number; consumed: number; send(step: Step): void }[] = [];
  return {
    attempts,
    async *watch(_request: object, { signal = new AbortController().signal }: { signal?: AbortSignal } = {}) {
      const queue: Step[] = [];
      let wake: (() => void) | undefined;
      const attempt = {
        sent: 0, consumed: 0,
        send(step: Step) { attempt.sent++; queue.push(step); wake?.(); },
      };
      attempts.push(attempt);
      const abort = () => wake?.();
      signal.addEventListener('abort', abort);
      try {
        while (!signal.aborted) {
          if (!queue.length) await new Promise<void>((done) => { wake = done; });
          if (signal.aborted) return;
          const step = queue.shift();
          if (typeof step === 'number') {
            attempt.consumed++;
            throw new ConnectError('The scripted stream ended.', step);
          }
          if (step) {
            yield create(schema, step);
            attempt.consumed++;
          }
        }
      } finally {
        signal.removeEventListener('abort', abort);
      }
    },
  };
}

function standalone(repository: MessageInitShape<typeof RepositorySchema>) {
  const projects = recordFeed(WatchProjectsResponseSchema);
  const agents = recordFeed(WatchAgentsResponseSchema);
  const choices = recordFeed(WatchHarnessChoicesResponseSchema);
  const controller = new AbortController();
  const unused = createRouterTransport(() => {});
  const scope: SessionScope = {
    url: location.origin,
    signal: controller.signal,
    isCurrent: () => !controller.signal.aborted,
    clients: {
      agents: { ...createClient(AgentService, unused), watchAgents: agents.watch, watchHarnessChoices: choices.watch },
      projects: { ...createClient(ProjectService, unused), watchProjects: projects.watch },
      clients: createClient(ClientService, unused),
      session: createClient(SessionService, unused),
      maps: createClient(MapService, unused),
      previews: createClient(PreviewService, unused),
    },
  };

  store.state = emptyState() as State;
  Object.assign(store.state.server, { agentMode: true, repositoryMode: true, synced: true });
  store.state.session.status = 'in';
  store.state.repos = [{ id: repository.id!, name: repository.name!, main: repository.mainBranch!, folders: {} }];

  let holdNext = false;
  let held: { release(): boolean } | undefined;
  const deliver: WatchDelivery = (apply, frame) => {
    if (holdNext) {
      holdNext = false;
      held = window.holdAgentRecordDelivery(apply, frame);
    } else {
      apply(frame);
    }
  };
  const stop = startAgentRecords(scope, deliver);
  let remembered: object | undefined;
  return {
    projects, agents, choices,
    hold() { holdNext = true; },
    held() { return held !== undefined; },
    release() { return held?.release(); },
    read(projectId: string, agentId: string) {
      const lead = currentLead(scope, agentId);
      return {
        ready: projectReady(projectId, agentId), awaiting: projectAwaitingJoin(projectId),
        project: store.state.projects.find((project) => project.id === projectId),
        subscription: store.state.agents.find((agent) => agent.id === agentId)?.subscription,
        agent: lead?.agent, initialized: lead !== undefined, sameAttempt: lead?.attempt === remembered,
        choices: currentChoices(scope),
      };
    },
    rememberAttempt(agentId: string) { remembered = currentLead(scope, agentId)?.attempt; },
    stop() { stop(); controller.abort(); },
  };
}

const heldReads = new Map<string, {
  captured: boolean;
  released: boolean;
  wait: Promise<void>;
  release(): void;
}>();
const readCounts = new Map<string, number>();

function observeStreamReads() {
  const send = window.fetch.bind(window);
  window.fetch = async (input, init) => {
    const response = await send(input, init);
    const url = new URL(input instanceof Request ? input.url : String(input), location.href);
    if (!url.pathname.startsWith('/lgtm.v1.') || !url.pathname.includes('/Watch') || !response.body) return response;
    const reader = response.body.getReader();
    let canceled = false;
    const stream = new ReadableStream<Uint8Array>({
      async pull(sink) {
        readCounts.set(url.href, (readCounts.get(url.href) ?? 0) + 1);
        const { value, done } = await reader.read();
        const hold = heldReads.get(url.href);
        if (hold && !hold.captured && !done) {
          hold.captured = true;
          await hold.wait;
          hold.released = true;
        }
        if (canceled) return;
        if (done) sink.close();
        else sink.enqueue(value);
      },
      cancel() { canceled = true; return reader.cancel(); },
    }, { highWaterMark: 0 });
    return new Response(stream, { headers: response.headers, status: response.status, statusText: response.statusText });
  };
}

const probe = {
  standalone,
  records: undefined as ReturnType<typeof standalone> | undefined,
  connect,
  unmount: undefined as (() => void) | undefined,
  rememberScope() { rememberedScope = captureSession(); },
  refresh() {
    const scope = captureSession();
    if (scope) refreshAgents(scope);
  },
  seedSessionData(suffix = '') {
    update((state) => {
      state.threads['fixture-thread' + suffix] = [];
      state.drafts['fixture-draft' + suffix] = 'Unsent fixture text';
      state.pending['fixture-pending' + suffix] = true;
    });
  },
  workspace(clientId: string, projectId: string, leadId: string) {
    const scope = captureSession();
    const { server, session, conn, projects, agents, repos, machines, drafts, threads, pending } = store.state;
    const lead = scope && currentLead(scope, leadId);
    const machine = scope && currentMachine(scope, clientId);
    return {
      sync: server.synced, status: session.status, connection: conn.status,
      projects: projects.map(({ name }) => name), agents: agents.map(({ id }) => id),
      repos: repos.map(({ name, folderRecords }) => ({ name, folders: folderRecords?.map(({ id }) => id) })),
      machines: machines.map(({ name }) => name),
      drafts: Object.keys(drafts), threads: Object.keys(threads), pending: Object.keys(pending),
      lead: lead?.agent?.name ?? null, leadFailure: lead?.agent?.failure?.reason ?? null,
      leadInitialized: !!lead, machine: machine?.state ?? null,
      choices: scope ? currentChoices(scope)?.map(({ id }) => id) ?? null : null,
      retired: rememberedScope ? [
        rememberedScope.isCurrent(), !!currentLead(rememberedScope, leadId), !!currentMachine(rememberedScope, clientId),
        !!currentChoices(rememberedScope),
      ] : null,
      ready: projectReady(projectId, leadId), awaiting: projectAwaitingJoin(projectId),
    };
  },
  holds: heldReads,
  reads(url: string) { return readCounts.get(url) ?? 0; },
  holdRead(url: string) {
    let release!: () => void;
    const wait = new Promise<void>((done) => { release = done; });
    heldReads.set(url, { captured: false, released: false, wait, release });
  },
};
let rememberedScope: SessionScope | null = null;
declare global {
  interface Window {
    agentRecordsProbe: typeof probe;
    holdAgentRecordDelivery: typeof holdDelivery;
  }
}
window.agentRecordsProbe = probe;

if (new URLSearchParams(location.search).has('workspace')) {
  observeStreamReads();
  const el = document.createElement('div');
  el.id = 'app';
  document.body.append(el);
  await import('../../src/main');
  const { unmount } = await import('../../src/app');
  probe.unmount = () => unmount(el);
}
