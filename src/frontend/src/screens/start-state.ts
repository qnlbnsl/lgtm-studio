// What the greeting of a repository and its Command center share while the repository is not imported: the checkout that
// is selected, the one scan of it, the state that the scan means, and the lock that lets one start run at a time.
import { useEffect, useState } from 'preact/hooks';
import { filesOffered } from '../server/checkouts';
import { placeOf, repositoryAgentOf } from '../server/agent-records';
import { defaultFolderMachine } from '../server/folders';
import { startView, type StartView } from './repository-entry';
import { useInventory } from './repository-import';
import type { Repo, State } from '../types';

const listeners = new Set<() => void>();
const chosen = new Map<string, string>();
const held = new Set<string>();
const epochs = new Map<string, number>();
const notify = () => listeners.forEach((listener) => listener());

function useStore(): void {
  const [, bump] = useState(0);
  useEffect(() => {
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
  held.add(repoId);
  notify();
  return () => { held.delete(repoId); notify(); };
}

export function useStartHeld(repoId: string): boolean {
  useStore();
  return held.has(repoId);
}

/** Makes the greeting and the panel of a repository scan its checkout again. */
export function rescan(repoId: string): void {
  epochs.set(repoId, (epochs.get(repoId) ?? 0) + 1);
  notify();
}

export function useScanEpoch(repoId: string): number {
  useStore();
  return epochs.get(repoId) ?? 0;
}

/** The agent states in which the server refuses a start of the import. */
export const AGENT_BUSY = ['starting', 'working', 'waiting'];

/** The checkout that the repository page works on. The agent's machine wins, then the selected one, then the default. */
export function useCheckout(s: State, repo: Repo) {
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

/** The state of a repository that is not imported, from its sample record or from the saved-setup read of its checkout. */
export function useStartState(s: State, repo: Repo) {
  const checkout = useCheckout(s, repo);
  const real = s.server.repositoryMode && s.server.agentMode;
  // Reading only the saved setup is quick. The full scan runs in the panel of a repository that is not imported.
  const scan = { ...useInventory(real && checkout.folder ? checkout.folder.id : '', true, useScanEpoch(repo.id)), refresh: () => rescan(repo.id) };
  let view: StartView;
  if (!s.server.repositoryMode) {
    const sample = repo.sampleImport ?? { state: 'imported' as const };
    view = sample.state === 'importing' ? { kind: 'importing', project: sample.project ?? '' } : { kind: sample.state };
  } else if (!real || !checkout.folder || !filesOffered()) view = { kind: 'none' };
  else view = startView(scan);
  return { ...checkout, scan, view };
}
