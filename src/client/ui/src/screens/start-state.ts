// What the greeting of a repository and its Command center share while the repository is not imported: the checkout that
// is selected, the one scan of it, the state that the scan means, and the lock that lets one start run at a time.
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ImportStatus } from '@lgtm/api/projects';
import { store } from '../lib';
import { observeWatchUpdates, type SessionScope } from '../server/sync';
import { projectStage } from '../server/work-records';
import { filesOffered } from '../server/checkouts';
import { currentProjectSnapshot, placeOf, repositoryAgentOf } from '../server/agent-records';
import { defaultFolderMachine } from '../server/folders';
import { startView, type StartView } from './repository-entry';
import { useDisplayedInventory, useInventory } from './repository-import';
import type { Repo, State } from '../types';
import type { Mapping } from './studio-triggers';

const listeners = new Set<() => void>();
const chosen = new Map<string, string>();
const held = new Map<string, () => void>();
const epochs = new Map<string, number>();
const imports = new Map<string, ImportChoices>();
const notify = () => listeners.forEach((listener) => listener());

function useStore(): void {
  const [, bump] = useState(0);
  useLayoutEffect(() => {
    const listener = () => bump((n) => n + 1);
    listeners.add(listener);
    return () => void listeners.delete(listener);
  }, []);
}

/** What the owner chose for the import of a checkout and that no accepted request has carried yet. */
export interface ImportChoices { harness?: string; triggers?: Mapping[]; parts?: string[]; summary?: string; design?: string; screens?: string[] }

/** The choices stay over a refused start, a new scan, a connection that comes back and another page. `done` ends them. */
export function useImportChoices(folder: string) {
  useStore();
  return {
    choices: imports.get(folder) ?? {},
    keep(patch: ImportChoices) { imports.set(folder, { ...imports.get(folder), ...patch }); notify(); },
    done() { if (imports.delete(folder)) notify(); },
  };
}

/** Selects the machine whose checkout the composer and the Start importing panel both use. */
export function chooseCheckout(repoId: string, runnerId: string): void {
  if (chosen.get(repoId) === runnerId) return;
  chosen.set(repoId, runnerId);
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
export function waitForRepositoryAgent(scope: SessionScope, repoId: string, projectId: string, agentId: string): Promise<boolean> {
  const acknowledged = performance.now();
  let seen = false;
  let firstSnapshot: number | undefined;
  return new Promise(resolve => {
    const done = (joined: boolean) => {
      clearTimeout(timer);
      unwatch();
      scope.signal.removeEventListener('abort', cancel);
      resolve(joined);
    };
    const cancel = () => done(false);
    const check = () => {
      if (scope.signal.aborted || !scope.isCurrent()) return cancel();
      const snapshot = currentProjectSnapshot(scope, projectId);
      if (snapshot) {
        // An older snapshot can still be catching up. The same watch can also send a fresh full list.
        firstSnapshot ??= snapshot.version;
        const fresh = snapshot.openedAt > acknowledged || snapshot.version !== firstSnapshot;
        if (snapshot.project?.archived || (!snapshot.project && (seen || fresh))) return cancel();
        if (snapshot.project) seen = true;
      }
      const agent = repositoryAgentOf(store.state, repoId);
      if (agent?.id === agentId && agent.project === projectId) done(true);
    };
    const timer = setTimeout(cancel, 30_000);
    const unwatch = observeWatchUpdates(scope, check);
    scope.signal.addEventListener('abort', cancel, { once: true });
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
  const machines = s.machines.filter((m) => records.some((f) => f.runnerId === m.id));
  const picked = chosen.get(repo.id);
  const client = agent ? placeOf(agent).runnerId
    : machines.some((m) => m.id === picked) ? picked! : defaultFolderMachine(machines) || machines[0]?.id || '';
  const folder = records.find((f) => f.runnerId === client) ?? records[0];
  return { agent, machines, client, folder, choose: (id: string) => chooseCheckout(repo.id, id) };
}

export type StartState = ReturnType<typeof useStartState>;

/**
 * The repository page owns both reads. Only a new or restorable checkout needs a full inventory in the center.
 * Every page reads the setup when it opens, because that read is what applies a committed setup.
 */
export function useStartState(s: State, repo: Repo, page: 'center' | 'setup' | 'other', tab: string = page) {
  const checkout = useCheckout(s, repo);
  const { agent, folder } = checkout;
  const real = filesOffered();
  const projects = real ? s.projects.filter(p => p.repo === repo.id && p.kind === 'import' && !p.archived) : [];
  const imports = projects.map(p => [p.id, p.importRequestId, p.importStatus, projectStage(p.id)?.phaseId]);
  // Refresh on the busy-to-idle transition. A second turn can finish during the first read.
  const busy = !!agent && AGENT_BUSY.includes(agent.state);
  const previous = useRef({ folder: folder?.id, busy, turns: 0 });
  const last = previous.current;
  const turns = last.turns + Number(last.folder === folder?.id && last.busy && !busy);
  useLayoutEffect(() => { previous.current = { folder: folder?.id, busy, turns }; }, [folder?.id, busy, turns]);
  const revision = JSON.stringify([epochs.get(repo.id), folder?.id, turns, imports, repo.records]);
  // Once requested, the full read (including a failure) stays authoritative across tabs for this checkout.
  const fullFor = useRef('');
  // Coming from another page, the last quick answer already says whether the center needs the full read.
  const unfinished = useRef('');
  const expanded = page === 'setup' || !!folder && (fullFor.current === folder.id || page === 'center' && unfinished.current === folder.id);
  const quick = useInventory(real && !expanded ? folder?.id ?? '' : '', true, JSON.stringify([revision, tab]));
  const initial = startView(useDisplayedInventory(quick));
  const incomplete = initial.kind === 'new' || initial.kind === 'restore' || initial.kind === 'resume';
  const needsFull = expanded || page === 'center' && incomplete;
  useLayoutEffect(() => { unfinished.current = incomplete && folder ? folder.id : ''; }, [incomplete, folder?.id]);
  useLayoutEffect(() => { fullFor.current = needsFull && folder ? folder.id : ''; }, [needsFull, folder?.id]);
  const full = useInventory(needsFull ? folder?.id ?? '' : '', false, revision);
  const scan = { ...useDisplayedInventory(needsFull ? full : quick), refresh: () => rescan(repo.id) };
  let view: StartView;
  if (!real || !folder) view = { kind: 'none' };
  else view = startView(scan);
  // A scan describes the instant it ran. A watched agent can already have finished that turn.
  const busyAgent = (scanned = scan.data?.agentState) => {
    const status = agent?.state ?? scanned;
    return status && AGENT_BUSY.includes(status) ? status : '';
  };
  return { ...checkout, scan, view, hasLiveImport: projects.some(p => p.importStatus !== ImportStatus.COMPLETE),
    hasCompletedImport: projects.some(p => p.importStatus === ImportStatus.COMPLETE), held: held.has(repo.id), busyAgent, revision };
}
