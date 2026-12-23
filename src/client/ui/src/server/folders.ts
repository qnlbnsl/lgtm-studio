import { Code, ConnectError, type CallOptions, type Client } from '@connectrpc/connect';
import { FolderScanRefusal, type AddRepositoryResponse, type InspectFolderResponse, type ListFoldersResponse, type ProjectService, type ScanFoldersResponse } from '@lgtm/api/projects';
import type { DialogState, Machine } from '../types';
import { t } from '../texts';

/** Prefers the registered opener, then the first online machine. */
export function defaultFolderMachine(machines: readonly Machine[], opener?: string): string {
  return machines.find((m) => m.id === opener)?.id ?? machines.find((m) => m.status === 'online')?.id ?? '';
}

/** A saved folder continues the dialog that asked for it. Without one, the repository page shows the new repository. */
export function addedFolderDialog({ repo, machine, back }: { repo: string; machine: string; back?: DialogState }): DialogState | null {
  return back ? { ...back, repo, machine } : null;
}

export const folderMachineRemoved = t('server.folders.folder_machine_removed');
export const folderRepositoryMissing = t('server.folders.folder_repository_missing');
export const folderRejected = t('server.folders.folder_rejected');
export const folderNetwork = t('server.folders.folder_network');
const folderWait = 'The machine did not answer the folder request.';
// The server can wait 25 seconds for the machine. Allow five more seconds for transport.
const folderAttemptTimeout = 30_000;

// The build contract pairs each public sentence with its Connect code.
const folderRefusals: Partial<Record<Code, readonly string[]>> = {
  [Code.Unavailable]: [t('server.folders.unavailable.the_machine_is_not_connected')],
  [Code.InvalidArgument]: [
    t('server.folders.invalid_argument.the_machine_repository_or_folder_path'), t('server.folders.invalid_argument.the_request_key_is_invalid'), t('server.folders.invalid_argument.the_request_body_is_invalid'),
  ],
  [Code.AlreadyExists]: [
    t('server.folders.already_exists.that_request_key_was_already_used'), t('server.folders.already_exists.the_folder_is_already_saved_for'),
  ],
  [Code.NotFound]: [t('server.folders.folder_refusals.the_machine_was_not_found'), folderRepositoryMissing, folderMachineRemoved],
  [Code.FailedPrecondition]: [
    t('server.folders.failed_precondition.not_found'),
    t('server.folders.failed_precondition.the_path_is_not_a_folder'), t('server.folders.failed_precondition.the_folder_is_not_a_git'), t('server.folders.failed_precondition.the_folder_cannot_be_read'),
    t('server.folders.failed_precondition.the_folder_path_cannot_be_used'), t('server.folders.failed_precondition.the_folder_does_not_belong_to'),
    t('server.folders.failed_precondition.the_folder_at_this_path_holds'),
  ],
  [Code.DeadlineExceeded]: [
    folderWait, t('server.folders.folder_refusals.the_machine_did_not_take_the'), t('server.folders.folder_refusals.the_outcome_of_the_folder_request'),
  ],
};

/** Displays only contract sentences or the existing generic feedback. */
export function folderFailure(error: unknown): { text: string; retry: boolean } {
  if (error instanceof ConnectError) {
    const { code, rawMessage } = error;
    if (folderRefusals[code]?.includes(rawMessage)) return { text: rawMessage, retry: rawMessage === folderWait };
    if (code === Code.DeadlineExceeded || code === Code.Unavailable ||
        (code === Code.Unknown && error.cause instanceof TypeError)) {
      return { text: folderNetwork, retry: true };
    }
    return { text: folderRejected, retry: false };
  }
  return { text: folderNetwork, retry: true };
}

type FolderInput = { procedure: 'inspect' | 'add'; runnerId: string; path: string; repositoryId?: string };
export type FolderIntent = Readonly<FolderInput & { key: string }>;

type FolderAttempt = {
  client: Pick<Client<typeof ProjectService>, 'inspectFolder' | 'addRepository'>;
  signal: AbortSignal;
  isCurrent: () => boolean;
};

export function folderIntent({ procedure, runnerId, path, repositoryId }: FolderInput): FolderIntent {
  const key = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) =>
    byte.toString(16).padStart(2, '0'),
  ).join('');
  const target = procedure === 'add' && repositoryId !== undefined ? { repositoryId } : {};
  return Object.freeze({ procedure, runnerId, path, ...target, key });
}

async function callFolder<T>(
  intent: FolderIntent,
  { signal, isCurrent }: FolderAttempt,
  call: (options: CallOptions) => Promise<T>,
): Promise<T | undefined> {
  if (!isCurrent()) return undefined;
  let reply: T;
  try {
    reply = await call({ signal, timeoutMs: folderAttemptTimeout, headers: { 'Lgtm-Request-Key': intent.key } });
  } catch (error) {
    if (!isCurrent()) return undefined;
    throw error;
  }
  return isCurrent() ? reply : undefined;
}

export function inspectFolder(intent: FolderIntent, attempt: FolderAttempt): Promise<InspectFolderResponse | undefined> {
  const { runnerId, path } = intent;
  return callFolder(intent, attempt, (options) => attempt.client.inspectFolder({ runnerId, path }, options));
}

export function addRepository(intent: FolderIntent, attempt: FolderAttempt): Promise<AddRepositoryResponse | undefined> {
  const { runnerId, path, repositoryId } = intent;
  const target = repositoryId === undefined ? {} : { repositoryId };
  return callFolder(intent, attempt, (options) => attempt.client.addRepository({ runnerId, path, ...target }, options));
}

// ---- scanning folders and listing a folder's children, for the first run ----------------------------
type FolderReader = { client: Pick<Client<typeof ProjectService>, 'scanFolders' | 'listFolders'>; signal: AbortSignal };

/** Looks for Git repositories in named folders of one machine. The call is read-only and needs no request key. */
export function scanFolders(runnerId: string, folders: string[], { client, signal }: FolderReader): Promise<ScanFoldersResponse> {
  return client.scanFolders({ runnerId, folders }, { signal, timeoutMs: folderAttemptTimeout });
}

/** Lists the child folders of one folder of a machine. */
export function listFolders(runnerId: string, path: string, { client, signal }: FolderReader): Promise<ListFoldersResponse> {
  return client.listFolders({ runnerId, path }, { signal, timeoutMs: folderAttemptTimeout });
}

/** The sentence of a folder that could not be scanned or listed. */
export function folderScanRefusal(refusal: FolderScanRefusal, path: string, machine: string): string {
  switch (refusal) {
    case FolderScanRefusal.NOT_FOUND: return t('server.folders.scan.not_found', { path, machine });
    case FolderScanRefusal.NOT_A_FOLDER: return t('server.folders.scan.not_a_folder', { path, machine });
    case FolderScanRefusal.NOT_READABLE: return t('server.folders.scan.not_readable', { path, machine });
    default: return t('server.folders.scan.path_not_usable', { path });
  }
}
