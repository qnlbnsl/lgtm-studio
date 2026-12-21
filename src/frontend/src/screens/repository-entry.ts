import { RepositorySetupRead as Read, type RepositorySetupResponse } from '@lgtm/api/checkouts';

export type Entry =
  | { kind: 'importing'; project: string }
  | { kind: 'blocked'; reason: string }
  | { kind: 'finish' | 'import' }
  | { kind: 'restore' | 'ready'; summary: string };

const blocked = (reason: string): Entry => ({ kind: 'blocked', reason });

// The inventory may be partial or include staged changes. Only the separate
// committed setup read can establish that this is a new checkout.
export function repositoryEntry(data: RepositorySetupResponse): Entry {
  // An import that runs has a project, and a repository whose import is recorded without one is importing as well.
  if (data.activeImportProjectId) return { kind: 'importing', project: data.activeImportProjectId };
  if (data.state === 'importing') return { kind: 'importing', project: '' };
  if (data.proposalOpen) return blocked('The repository conversation holds an open import question.');
  const inv = data.inventory;
  if (!inv) return blocked('The scan did not return a setup check.');
  switch (inv.setupRead) {
    case Read.NO_COMMIT: return blocked('This checkout has no commit yet, so the setup cannot start.');
    case Read.UNREADABLE: return blocked('Studio could not read .lgtm/studio.json from this commit.');
    case Read.UNSUPPORTED: return blocked('This .lgtm/studio.json was written by a newer version of Studio.');
    case Read.INVALID: return blocked('The committed .lgtm/studio.json is invalid.');
    case Read.VALID:
    case Read.MISSING: break;
    default: return blocked('The setup check returned a result that this version of Studio does not know.');
  }
  if (inv.invalid || !inv.head || (inv.setupRead === Read.VALID) !== !!inv.summary) {
    return blocked('The setup check returned inconsistent results.');
  }
  if (data.commit && inv.setupRead === Read.MISSING) {
    return blocked('This checkout is missing the saved setup that its branch and commit should hold.');
  }
  if (data.state === 'committed') return { kind: 'finish' };
  if (inv.setupRead === Read.VALID) {
    return { kind: data.state === 'ready' && data.commit ? 'ready' : 'restore', summary: inv.summary };
  }
  if (data.state === 'ready') return { kind: 'ready', summary: data.summary };
  if (!inv.branch) return blocked('This checkout is on no branch, so there is no base branch to import into.');
  if (!data.directImport) return blocked('The server cannot import this checkout directly.');
  return { kind: 'import' };
}

/** What the repository page knows about the import of a repository, in the words that its greeting and Command center share. */
export type StartView =
  | { kind: 'loading' | 'new' | 'restore' | 'finish' | 'imported' | 'none' }
  | { kind: 'failed'; reason: string }
  | { kind: 'importing'; project: string };

/** Maps one scan to the state of the repository. A scan that is loading or failed never reads as not imported. */
export function startView(scan: { loading: boolean; error?: string | undefined; data?: RepositorySetupResponse | undefined }): StartView {
  if (scan.loading) return { kind: 'loading' };
  if (scan.error) return { kind: 'failed', reason: scan.error };
  if (!scan.data) return { kind: 'failed', reason: '' };
  const entry = repositoryEntry(scan.data);
  switch (entry.kind) {
    case 'importing': return entry;
    case 'blocked': return { kind: 'failed', reason: entry.reason };
    case 'ready': return { kind: 'imported' };
    case 'import': return { kind: 'new' };
    default: return { kind: entry.kind };
  }
}
