// What the greeting of a repository and its Command center share while the repository is not imported: the checkout that
// is selected, the one scan of it, the state that the scan means, and the lock that lets one start run at a time.
import { useLayoutEffect, useState } from 'preact/hooks';
import { store } from '../lib';
import { observeWatchUpdates, type SessionScope } from '../server/sync';
import { projectStage } from '../server/work-records';
import { filesOffered } from '../server/checkouts';
import { placeOf, repositoryAgentOf } from '../server/agent-records';
import { defaultFolderMachine } from '../server/folders';
import { startView, type StartView } from './repository-entry';
import { useInventory } from './repository-import';
import type { Repo, State } from '../types';

const listeners = new Set<() => void>();
const chosen = new Map<string, string>();
const held = new Map<string, () => void>();
const epochs = new Map<string, number>();
const notify = () => listeners.forEach((listener) => listener());

function useStore(): void {
  const [, bump] = useState(0);
  useLayoutEffect(() => {
    const listener = () => bump((n) => n + 1);
    listeners.add(listener);
    return () => void listeners.delete(listener);
  }, []);
}

/** Selects the machine whose checkout the composer and the Start importing panel both use. */
export function chooseCheckout(repoId: string, clientId: string): void {
  if (chosen.get(repoId) === clientId) return;
  chosen.set(repoId, clientId);
  notify();
}

/** Takes the one start of a repository, or answers nothing while another start holds it. The caller releases it when its request ends. */
export function holdStart(repoId: string): (() => void) | undefined {
  if (held.has(repoId)) return undefined;
  const release = () => {
    if (held.get(repoId) !== release) return;
    held.delete(repoId);
    notify();
  };
  held.set(repoId, release);
  notify();
  return release;
}

/** The reply and the joined project and agent watches can arrive in either order, even with the column closed. */
export function waitForRepositoryAgent(scope: SessionScope, repoId: string, agentId: string): Promise<void> {
  return new Promise(resolve => {
    const done = () => {
      unwatch();
      scope.signal.removeEventListener('abort', done);
      resolve();
    };
    const check = () => {
      if (scope.signal.aborted || !scope.isCurrent() || repositoryAgentOf(store.state, repoId)?.id === agentId) done();
    };
    const unwatch = observeWatchUpdates(scope, check);
    scope.signal.addEventListener('abort', done, { once: true });
    check();
  });
}

/** Makes the greeting and the panel of a repository scan its checkout again. */
function rescan(repoId: string): void {
  epochs.set(repoId, (epochs.get(repoId) ?? 0) + 1);
  notify();
}

/** The agent states in which the server refuses a start of the import. */
const AGENT_BUSY = ['starting', 'working', 'waiting'];

/** The checkout that the repository page works on. The agent's machine wins, then the selected one, then the default. */
function useCheckout(s: State, repo: Repo) {
  useStore();
  const agent = repositoryAgentOf(s, repo.id);
  const records = repo.folderRecords ?? [];
  const machines = s.machines.filter((m) => records.some((f) => f.clientId === m.id));
  const picked = chosen.get(repo.id);
  const client = agent ? placeOf(agent).clientId
    : machines.some((m) => m.id === picked) ? picked! : defaultFolderMachine(machines) || machines[0]?.id || '';
  const folder = records.find((f) => f.clientId === client) ?? records[0];
  return { agent, machines, client, folder, choose: (id: string) => chooseCheckout(repo.id, id) };
}

export type StartState = ReturnType<typeof useStartState>;

/** The repository page owns both reads. Only a new or restorable checkout needs a full inventory in the center. */
export function useStartState(s: State, repo: Repo, page: 'center' | 'setup' | 'other') {
  const checkout = useCheckout(s, repo);
  const { agent, folder } = checkout;
  const real = s.server.repositoryMode && s.server.agentMode && filesOffered();
  const imports = real ? s.projects.filter(p => p.repo === repo.id && p.importRequestId && !p.archived)
    .map(p => [p.id, p.importRequestId, projectStage(p.id)?.phaseId]) : [];
  const revision = JSON.stringify([epochs.get(repo.id), page, agent?.id, agent && AGENT_BUSY.includes(agent.state), imports]);
  const quick = useInventory(real && page !== 'setup' && (page === 'center' || !agent) ? folder?.id ?? '' : '', true, revision);
  const initial = startView(quick);
  const needsFacts = page === 'center' && (initial.kind === 'new' || initial.kind === 'restore');
  const needsFull = needsFacts || page === 'setup';
  const full = useInventory(needsFull ? folder?.id ?? '' : '', false, revision);
  const scan = { ...(needsFull ? full : quick), refresh: () => rescan(repo.id) };
  let view: StartView;
  if (!s.server.repositoryMode) {
    const sample = repo.sampleImport ?? { state: 'imported' as const };
    view = sample.state === 'importing' ? { kind: 'importing', project: sample.project ?? '' } : { kind: sample.state };
  } else if (!real || !folder) view = { kind: 'none' };
  else view = startView(scan);
  // A scan describes the instant it ran. A watched agent can already have finished that turn.
  const busyAgent = (scanned = scan.data?.agentState) => {
    const status = agent?.state ?? scanned;
    return status && AGENT_BUSY.includes(status) ? status : '';
  };
  return { ...checkout, scan, view, held: held.has(repo.id), busyAgent, revision };
}
