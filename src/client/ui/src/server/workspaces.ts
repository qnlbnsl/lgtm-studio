// The workspaces of the server: named groups of repositories with one shared instruction text.
import { WorkspaceService, type Workspace } from '@lgtm/api/workspaces';
import { offers } from './api';
import { keyed, useFeed } from './agent-files';
import type { SessionScope } from './sync';

export type { Workspace };

/** True when the connected server stores workspaces. */
export const workspacesOffered = (): boolean => offers(WorkspaceService.typeName);

/** The most repositories that a workspace holds, and the longest name in bytes. The instructions have the limit of a guardrail text. */
export const WORKSPACE_REPOSITORIES = 8;
export const WORKSPACE_NAME_BYTES = 128;

type Frame = { change: { case: 'all'; value: { workspaces: Workspace[] } } | { case: 'saved'; value: Workspace } | { case: 'removedId'; value: string } | { case: undefined; value?: undefined } };
const spec = {
  key: 'workspaces',
  empty: () => new Map<string, Workspace>(),
  open: (scope: SessionScope, signal: AbortSignal) => scope.clients.workspaces.watchWorkspaces({}, { signal }),
  apply: (value: Map<string, Workspace>, { change }: Frame) => {
    const next = new Map(value);
    if (change.case === 'all') for (const x of change.value.workspaces) next.set(x.id, x);
    else if (change.case === 'saved') next.set(change.value.id, change.value);
    else if (change.case === 'removedId') next.delete(change.value);
    return next;
  },
};
/** Follows the workspaces while a component that shows them is mounted, by name. */
export function useWorkspaces(scope: SessionScope | null): { workspaces: Workspace[]; ready: boolean } {
  const { value, ready } = useFeed(scope, spec, workspacesOffered());
  return { workspaces: [...value.values()].sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id)), ready };
}

export interface WorkspaceDraft { name: string; repositoryIds: string[]; instructions: string }
/** Creates a workspace, or replaces the one that the owner changed. */
export async function saveWorkspace(scope: SessionScope, from: Workspace | undefined, draft: WorkspaceDraft): Promise<void> {
  const body = { workspaceId: from?.id ?? '', baseRevision: from?.revision ?? 0n, ...draft };
  await keyed(scope, ['workspace', body], (options) => scope.clients.workspaces.saveWorkspace(body, options));
}

/** Deletes a workspace at the revision that the owner saw. */
export async function deleteWorkspace(scope: SessionScope, { id, revision }: Workspace): Promise<void> {
  await keyed(scope, ['delete-workspace', id, revision], (options) =>
    scope.clients.workspaces.deleteWorkspace({ workspaceId: id, baseRevision: revision }, options));
}
