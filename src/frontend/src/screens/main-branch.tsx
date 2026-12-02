// A repository's main branch on a server, and the owner's change of it (issue 1885). A checkout
// that was added while a working branch was checked out can report that branch as the main
// branch. A merge into the main branch waits for the owner, so the owner can name the right one.
// The control holds no form of its own, because Repository setup puts it inside its form.
import { useState } from 'preact/hooks';
import * as act from '../actions';
import type { Repo } from '../types';
import { t } from '../texts';
import { setMainBranch } from '../server/repositories';
import { captureSession, expireSession, reason } from '../server/sync';
import { agentActionFailure, agentActionUnresolved } from '../server/agent-copy';

/** The longest branch name that the server takes, in bytes. */
const BRANCH_BYTES = 255;
const failureText = (e: unknown): string => agentActionUnresolved(e) ? agentActionFailure(e) : reason(e);

/** The main branch of a repository, with a change that the server stores. */
export function MainBranch({ r, disabled = false }: { r: Repo; disabled?: boolean }) {
  const [scope] = useState(captureSession);
  const [draft, setDraft] = useState<string | null>(null);
  const [sending, setSending] = useState(false);
  const [feedback, setFeedback] = useState('');
  const branch = draft?.trim() ?? '';
  const usable = !!branch && branch !== r.main && new TextEncoder().encode(branch).length <= BRANCH_BYTES;

  const save = async () => {
    if (!scope || sending || !usable) return;
    setSending(true); setFeedback('');
    try {
      await setMainBranch(scope, r.id, branch);
      if (!scope.isCurrent()) return;
      setSending(false); setDraft(null);
      act.toast(t('repositories.page.main_branch_is', { branch }));
    } catch (e) {
      if (!scope.isCurrent() || expireSession(scope, e)) return;
      setSending(false);
      setFeedback(failureText(e));
    }
  };

  if (draft === null) {
    return <span class="row" style="gap:var(--space-2);align-items:center;flex-wrap:wrap;min-width:0" data-main-branch>
      <b class="mono" style="overflow-wrap:anywhere">{r.main || '—'}</b>
      <button type="button" class="btn ghost sm" disabled={disabled || !scope} onClick={() => { setFeedback(''); setDraft(r.main); }}>
        {t('repositories.page.change_the_main_branch')}
      </button>
    </span>;
  }
  return <span class="col" style="gap:var(--space-2);min-width:0" role="group" aria-label={t('repositories.page.main_branch')} aria-busy={sending} data-main-branch>
    <span class="row" style="gap:var(--space-2);align-items:center;flex-wrap:wrap;min-width:0">
      <input class="input mono" style="min-width:0;flex:1 1 160px" aria-label={t('repositories.page.new_main_branch')} value={draft} disabled={sending}
        maxLength={BRANCH_BYTES} spellcheck={false} autocomplete="off" autoFocus
        onInput={(e) => { setFeedback(''); setDraft(e.currentTarget.value); }}
        onKeyDown={(e) => {
          // Enter changes the branch here, and never submits a form around the control.
          if (e.key === 'Enter') { e.preventDefault(); void save(); }
          if (e.key === 'Escape') { e.preventDefault(); setDraft(null); setFeedback(''); }
        }} />
      <button type="button" class="btn primary sm" disabled={sending || !usable} aria-busy={sending} onClick={() => void save()}>
        {t('repositories.page.make_branch_the_main_branch', { branch: branch || '—' })}
      </button>
      <button type="button" class="btn ghost sm" disabled={sending} onClick={() => { setDraft(null); setFeedback(''); }}>{t('repositories.page.cancel')}</button>
    </span>
    {feedback && <span class="error-text" role="alert" style="overflow-wrap:anywhere">{feedback}</span>}
  </span>;
}
