import { RepositorySetupRead as Read, type RepositorySetupResponse } from '@lgtm/api/checkouts';
import { t } from '../texts';

export type Entry =
  | { kind: 'importing'; project: string }
  | { kind: 'blocked'; reason: string }
  | { kind: 'finish' | 'import' | 'resume' }
  | { kind: 'restore' | 'ready'; summary: string };

const blocked = (reason: string): Entry => ({ kind: 'blocked', reason });

// The inventory may be partial or include staged changes. Only the separate
// committed setup read can establish that this is a new checkout.
export function repositoryEntry(data: RepositorySetupResponse): Entry {
  // An import that runs has a project, and a repository whose import is recorded without one is importing as well.
  if (data.activeImportProjectId) return { kind: 'importing', project: data.activeImportProjectId };
  if (data.state === 'importing') return { kind: 'importing', project: '' };
  const inv = data.inventory;
  if (!inv) return blocked(t('repository_entry.repository_entry.the_scan_did_not_return_a'));
  switch (inv.setupRead) {
    case Read.NO_COMMIT: return blocked(t('repository_entry.repository_entry.this_checkout_has_no_commit_yet'));
    case Read.UNREADABLE: return blocked(t('repository_entry.repository_entry.studio_could_not_read_lgtm_studio'));
    case Read.UNSUPPORTED: return blocked(t('repository_entry.repository_entry.this_lgtm_studio_json_was_written'));
    case Read.INVALID: return blocked(t('repository_entry.repository_entry.the_committed_lgtm_studio_json_is'));
    case Read.VALID:
    case Read.MISSING: break;
    default: return blocked(t('repository_entry.repository_entry.the_setup_check_returned_a_result'));
  }
  if (inv.invalid || !inv.head || (inv.setupRead === Read.VALID) !== !!inv.summary) {
    return blocked(t('repository_entry.repository_entry.the_setup_check_returned_inconsistent_results'));
  }
  if (data.resumableImportProjectId && inv.branch) return { kind: 'resume' };
  if (data.commit && inv.setupRead === Read.MISSING) {
    return blocked(t('repository_entry.repository_entry.this_checkout_is_missing_the_saved'));
  }
  if (data.state === 'committed') return { kind: 'finish' };
  if (inv.setupRead === Read.VALID) {
    return { kind: data.state === 'ready' && data.commit ? 'ready' : 'restore', summary: inv.summary };
  }
  if (data.state === 'ready') return { kind: 'ready', summary: data.summary };
  if (!inv.branch) return blocked(t('repository_entry.repository_entry.this_checkout_is_on_no_branch'));
  if (!data.directImport) return blocked(t('repository_entry.repository_entry.the_server_cannot_import_this_checkout'));
  return { kind: 'import' };
}

/** What the repository page knows about the import of a repository, in the words that its greeting and Command center share. */
export type StartView =
  | { kind: 'loading' | 'new' | 'resume' | 'restore' | 'finish' | 'imported' | 'none' }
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
