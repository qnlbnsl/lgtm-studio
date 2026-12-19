import { RepositorySetupRead as Read, type RepositorySetupResponse } from '@lgtm/api/checkouts';

type Entry =
  | { kind: 'basic'; pending: boolean }
  | { kind: 'active'; project: string }
  | { kind: 'blocked'; reason: string }
  | { kind: 'finish' | 'import' }
  | { kind: 'restore' | 'ready'; summary: string };

const blocked = (reason: string): Entry => ({ kind: 'blocked', reason });

// The inventory may be partial or include staged changes. Only the separate
// committed setup read can establish that this is a new checkout.
export function repositoryEntry(data: RepositorySetupResponse): Entry {
  if (data.activeImportProjectId) return { kind: 'active', project: data.activeImportProjectId };
  if (data.proposalOpen) return blocked('Answer the open import question in the repository conversation.');
  const inv = data.inventory;
  if (!inv) return blocked('Studio could not check the repository setup. Retry the scan.');
  switch (inv.setupRead) {
    case Read.NO_COMMIT: return blocked('Create the first commit before starting the repository setup.');
    case Read.UNREADABLE: return blocked('Studio could not read .lgtm/studio.json from this commit. Check the checkout and retry.');
    case Read.UNSUPPORTED: return blocked('This .lgtm/studio.json needs a newer version of Studio.');
    case Read.INVALID: return blocked('The committed .lgtm/studio.json is invalid. Review the file before continuing.');
    case Read.VALID:
    case Read.MISSING: break;
    default: return blocked('Update the Studio client and retry the setup check.');
  }
  if (inv.invalid || !inv.head || (inv.setupRead === Read.VALID) !== !!inv.summary) {
    return blocked('The setup check returned inconsistent results. Retry the scan.');
  }
  if (data.directImport && (inv.basicSetup || (data.basicBase && inv.setupRead === Read.MISSING))) {
    return { kind: 'basic', pending: !inv.basicSetup && !data.commit };
  }
  if (data.commit && inv.setupRead === Read.MISSING) {
    return blocked('This checkout is missing the saved setup. Check the branch and commit before continuing.');
  }
  if (data.state === 'committed') return { kind: 'finish' };
  if (inv.setupRead === Read.VALID) {
    return { kind: data.state === 'ready' && data.commit && !data.basicBase ? 'ready' : 'restore', summary: inv.summary };
  }
  if (data.state === 'ready') return { kind: 'ready', summary: data.summary };
  if (!inv.branch) return blocked('Select a base branch before starting an import.');
  return { kind: 'import' };
}
