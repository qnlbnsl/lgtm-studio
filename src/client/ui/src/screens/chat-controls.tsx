import { useId, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { ChatScope, ChatState, type Chat } from '@lgtm/api/chats';
import { openDialog, toast } from '../actions';
import { cx, go, href, Icon, store, uid, update } from '../lib';
import { answerPromotion, proposePromotion, renameChat, setReadUp, useReadUp } from '../server/chats';
import { t } from '../texts';
import { Dialog, Menu, Rich } from '../ui';
import '../css/chat-controls.css';

function rename(chat: Chat) {
  openDialog({
    type: 'rename', title: t('chat.controls.rename'), value: chat.title, waitForReply: true,
    onRename: (title: string) => {
      if ([...title].length > 100) {
        toast(t('chat.controls.long_title'), 'error');
        return false;
      }
      return renameChat(chat, title);
    },
  });
}

// A promotion can finish after the original chat has unmounted. Keep the current page
// in place and offer the same destination as a foreground approval.
function announceProject(path: string) {
  const id = uid('promotion');
  const workspace = store.state;
  const dismiss = () => {
    if (workspace === store.state) update((s) => { s.toasts = s.toasts.filter((item) => item.id !== id); });
  };
  const text = <>{t('chat.controls.created')}{' '}
    <a class="link" id={id} href={href(path)} onClick={dismiss}>{t('app.project_view.open_project')}</a>
  </>;
  update((s) => { s.toasts.push({ id, tone: 'ok', text }); });
  setTimeout(() => {
    const link = document.getElementById(id);
    if (link && link === document.activeElement) link.addEventListener('blur', dismiss, { once: true });
    else dismiss();
  }, 10_000);
}

type HeaderProps = { chat: Chat; compact: boolean; onPromoting?: (active: boolean) => void };

export function ChatHeader({ chat, compact, onPromoting }: HeaderProps) {
  const repository = chat.scope === ChatScope.REPOSITORY;
  const [creating, setCreating] = useState(false);
  const [pending, setPending] = useState<'accept' | 'deny'>();
  const promoting = chat.state === ChatState.PROMOTING;
  const header = useRef<HTMLElement>(null);
  const focusMenu = () => header.current?.querySelector('button')?.focus();
  const cancel = () => { setCreating(false); focusMenu(); };
  const wasPending = useRef(false);
  useLayoutEffect(() => {
    // Disabling the submit button releases keyboard focus. Return it after a refusal or denial.
    if (wasPending.current && !pending && document.activeElement === document.body) {
      const field = header.current?.querySelector('textarea');
      if (field) field.focus();
      else focusMenu();
    }
    wasPending.current = !!pending;
  }, [pending]);

  const answer = async (accept: boolean, goal: string) => {
    if (pending || promoting) return;
    const from = location.hash;
    setPending(accept ? 'accept' : 'deny');
    if (accept) onPromoting?.(true);
    try {
      // A proposal survives a failed conversion. A retry answers that same request.
      const request = chat.promotion ?? await proposePromotion(chat, goal);
      if (!request) return;
      setCreating(false);
      const result = await answerPromotion(chat, request.id, accept, accept ? goal : '');
      if (!result?.projectId || !result.agentId) return;
      const path = `/p/${result.projectId}/conversation/${result.agentId}`;
      if (location.hash === from) go(path);
      else announceProject(path);
    } finally {
      setPending(undefined);
      if (accept) onPromoting?.(false);
    }
  };

  return <header class={cx('chat-controls', compact && 'compact')} ref={header}>
    <div class="row">
      <h2 class="grow truncate" title={chat.title}>{chat.title}</h2>
      {promoting && <span role="status" class="muted">{t('chat.controls.creating')}</span>}
      {repository ? <Menu class="icon-btn" align="end" label={t('chat.controls.actions')}
        trigger={<Icon name="ellipsis" />} disabled={promoting || !!pending} items={[
          { label: t('chat.controls.rename'), icon: 'pencil', onSelect: () => { focusMenu(); rename(chat); } },
          { label: t('chat.controls.promote'), icon: 'git-branch', disabled: creating || !!chat.promotion,
            onSelect: () => setCreating(true) },
        ]} />
        : <button type="button" class="icon-btn" aria-label={t('chat.controls.rename')} title={t('chat.controls.rename')}
          onClick={() => rename(chat)}><Icon name="pencil" size={14} /></button>}
    </div>
    {repository && (chat.promotion || creating) && <PromotionForm key={chat.promotion?.id ?? 'new'}
      initialGoal={chat.promotion?.goal} pending={promoting ? 'accept' : pending} answer={answer} cancel={cancel} />}
  </header>;
}

type PromotionFormProps = {
  initialGoal?: string;
  pending?: 'accept' | 'deny';
  answer: (accept: boolean, goal: string) => void;
  cancel: () => void;
};

function PromotionForm({ initialGoal, pending, answer, cancel }: PromotionFormProps) {
  const request = initialGoal !== undefined;
  const [goal, setGoal] = useState(initialGoal ?? '');
  const input = useRef<HTMLTextAreaElement>(null);
  const id = useId();
  const long = new TextEncoder().encode(goal).length > 32768;
  const disabled = !!pending || !goal.trim() || long;
  useLayoutEffect(() => { if (!request) input.current?.focus(); }, [request]);

  return <form class="chat-promotion req card" aria-labelledby={id} aria-busy={!!pending}
    onKeyDown={(e) => {
      if (e.key === 'Escape' && !e.isComposing && !request && !pending) { e.stopPropagation(); cancel(); }
    }}
    onSubmit={(e) => { e.preventDefault(); if (!disabled) answer(true, goal); }}>
    <h4 id={id}>{request ? t('chat.controls.request') : t('chat.controls.promote')}</h4>
    <p class="muted">{t('chat.controls.conversion')}</p>
    <div class="field">
      <label for={id + '-goal'}>{t('chat.controls.goal')}</label>
      <textarea ref={input} id={id + '-goal'} class="textarea" rows={3} value={goal} disabled={!!pending}
        aria-invalid={long} onInput={(e) => setGoal(e.currentTarget.value)} />
      {long && <span role="alert" class="error">{t('chat.controls.long_goal')}</span>}
    </div>
    <div class="req-actions">
      <button type="submit" class="btn primary" disabled={disabled}>
        {pending === 'accept' ? t('chat.controls.creating') : request ? t('ui.request_block.accept') : t('chat.controls.create')}
      </button>
      <button type="button" class="btn" disabled={!!pending} onClick={() => request ? answer(false, '') : cancel()}>
        {pending === 'deny' ? t('chat.controls.denying') : request ? t('ui.request_actions.deny') : t('ui.confirm_dialog.cancel')}
      </button>
    </div>
  </form>;
}

export function RepositoryReadUp({ repositoryId }: { repositoryId: string }) {
  const { text, loading, error, refresh } = useReadUp(repositoryId);
  const [editing, setEditing] = useState<string>();
  const [expanded, setExpanded] = useState(false);
  const id = useId();
  return <section class="chat-read-up" aria-label={t('chat.controls.read_up')}>
    <div class="row">
      <button type="button" class="row grow" aria-expanded={expanded} aria-controls={id} onClick={() => setExpanded(!expanded)}>
        <Icon name={expanded ? 'chevron-down' : 'chevron-right'} size={14} />{t('chat.controls.read_up')}
      </button>
      <button type="button" class="btn sm ghost" disabled={loading || !!error}
        onClick={() => setEditing(repositoryId)}>{t('chat.controls.edit')}</button>
    </div>
    <div id={id} hidden={!expanded}>
      {loading ? <span role="status">{t('chat.controls.loading')}</span>
        : error ? <div class="col"><span class="error-text" role="alert">{error}</span>
          <button type="button" class="btn sm" onClick={refresh}>{t('chat.controls.retry')}</button></div>
        : text ? <div class="read-up-text"><Rich text={text} mode="inert" /></div>
        : <p class="muted">{t('chat.controls.no_read_up')}</p>}
    </div>
    {editing === repositoryId && <ReadUpEditor repositoryId={repositoryId} text={text} close={() => setEditing(undefined)} />}
  </section>;
}

function ReadUpEditor({ repositoryId, text, close }: { repositoryId: string; text: string; close: () => void }) {
  const [draft, setDraft] = useState(text);
  const [original] = useState(text);
  const [pending, setPending] = useState(false);
  const id = useId();
  const long = new TextEncoder().encode(draft).length > 16384;
  const disabled = pending || long || draft === text;
  const save = async () => {
    if (disabled) return;
    setPending(true);
    try { if (await setReadUp(repositoryId, draft, text)) close(); }
    finally { setPending(false); }
  };
  return <Dialog title={t('chat.controls.edit_read_up')} closeOnNavigation onClose={() => { if (!pending) close(); }}
    onSubmit={save} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('ui.confirm_dialog.cancel')}</button>
      <button type="submit" class="btn primary" disabled={disabled} aria-busy={pending}>
        {pending ? t('chat.controls.saving') : t('chat.controls.save')}
      </button>
    </>}>
    <div class="field">
      <label for={id}>{t('chat.controls.read_up')}</label>
      <p class="hint">{t('chat.controls.new_chats')}</p>
      <textarea id={id} class="textarea" rows={10} value={draft} aria-invalid={long}
        onInput={(e) => setDraft(e.currentTarget.value)} disabled={pending} />
      {long && <span role="alert" class="error">{t('chat.controls.long_read_up')}</span>}
      {text !== original && !pending && <p role="alert" class="warn-text">{t('chat.controls.changed_read_up')}</p>}
    </div>
  </Dialog>;
}
