// Asking the Architecture agent: the dedicated conversation, with its question field at the foot.
//
// A repository has one Architecture conversation. The server creates it on the first question, and for that it needs
// an account, so the panel asks for the harness and the sign-in once. Only this question field
// carries the selected graph and items. A generic chat composer would bypass that routing.
// On a wide window the conversation opens in the column beside the views, where the repository agent talks.
import { useEffect, useRef, useState } from 'preact/hooks';
import type { Chat } from '@lgtm/api/chats';
import { cx, Icon } from '../../lib';
import { architectureChat, QUESTION_BYTES } from '../../server/architecture';
import { reason, refreshAgents, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import type { State } from '../../types';
import { ChatConversation } from '../scoped-chat';
import { AccountFields, type AccountView } from './account';

/** One item that a question is about. */
export interface About { id: string; label: string }

const bytes = (text: string) => new TextEncoder().encode(text).length;

interface AskBarProps {
  about: readonly About[];
  /** True while a question is on its way. */
  busy: boolean;
  error: string;
  onAsk: (text: string) => Promise<boolean> | boolean;
  onForget: (id: string) => void;
}

/** The question field at the foot of the conversation. It says which items the question is about. */
export function AskBar({ about, busy, error, onAsk, onForget }: AskBarProps) {
  const [text, setText] = useState('');
  const tooLong = bytes(text) > QUESTION_BYTES;
  const ready = !!text.trim() && !tooLong && !busy;
  return <form class="arch-ask" aria-label={t('architecture.ask.title')} onSubmit={(e) => {
    e.preventDefault();
    if (!ready) return;
    void Promise.resolve(onAsk(text.trim())).then((sent) => { if (sent) setText(''); });
  }}>
    {about.length > 0 && <div class="arch-ask-about">
      <span class="muted">{t('architecture.ask.about')}</span>
      {about.map((item) => <span key={item.id} class="chip">{item.label}
        <button type="button" aria-label={t('architecture.ask.forget', { name: item.label })} onClick={() => onForget(item.id)}><Icon name="x" size={11} /></button>
      </span>)}
    </div>}
    <div class="arch-ask-row">
      <Icon name="sparkles" size={14} class="faint" />
      <input id="arch-ask-field" class="input" type="text" value={text} aria-label={t('architecture.ask.field')} placeholder={t('architecture.ask.placeholder')}
        aria-invalid={tooLong} onInput={(e) => setText(e.currentTarget.value)} />
      <button type="submit" class="btn primary" disabled={!ready}>{busy ? t('architecture.ask.sending') : t('architecture.ask.ask')}</button>
    </div>
    {tooLong && <p class="arch-note error" role="alert">{t('architecture.ask.too_long')}</p>}
    {error && <p class="arch-note error" role="alert">{error}</p>}
  </form>;
}

interface ChatPanelProps {
  s: State;
  scope: SessionScope | null;
  repositoryId: string;
  /** The dedicated conversation. Empty before the first agent step or question. */
  chatId: string;
  /** The runner that runs the agent: the runner of the graph's checkout. */
  runnerName: string;
  account: AccountView;
  /** The question that waits for an account, before the conversation exists. */
  draft: string;
  busy: boolean;
  error: string;
  onFirst: (text: string) => void;
  onClose: () => void;
  /** The items that the next question is about. */
  about: readonly About[];
  onAsk: (text: string) => Promise<boolean> | boolean;
  onForget: (id: string) => void;
}

/** The dedicated conversation with its question field, or the account choice before it exists. */
export function ChatPanel({ s, scope, repositoryId, chatId, runnerName, account, draft, busy, error, onFirst, onClose, about, onAsk, onForget }: ChatPanelProps) {
  const [chat, setChat] = useState<Chat>();
  const [failed, setFailed] = useState('');
  const [turn, setTurn] = useState(0);
  const asked = useRef('');
  useEffect(() => {
    if (!scope || !chatId) { setChat(undefined); return undefined; }
    const stop = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    setFailed('');
    // The answer to the question can arrive before the list knows the new conversation, so the read is tried again.
    const read = (left: number) => architectureChat(scope, repositoryId, chatId, stop.signal).then((found) => {
      if (stop.signal.aborted) return;
      if (found) setChat(found);
      else if (left > 0) timer = setTimeout(() => void read(left - 1), 1200);
      else setFailed(t('architecture.ask.chat_missing'));
    }, (e) => { if (!stop.signal.aborted) setFailed(reason(e)); });
    void read(4);
    return () => { stop.abort(); clearTimeout(timer); };
  }, [scope, repositoryId, chatId, turn]);
  // The agent of a new conversation reaches the page on the agent watch. One fresh read covers a watch that missed it.
  useEffect(() => {
    if (!scope || !chat || s.chatAgents?.get(chat.agentId) || asked.current === chat.agentId) return;
    asked.current = chat.agentId;
    refreshAgents(scope);
  }, [scope, chat, s.chatAgents]);
  const head = <header class="arch-list-head">
    <Icon name="message-square" size={14} class="faint" />
    <h3>{t('architecture.ask.chat_title')}</h3>
    <button type="button" class="btn sm ghost icon" aria-label={t('architecture.ask.hide_chat')} onClick={onClose}><Icon name="x" size={14} /></button>
  </header>;
  if (!chatId) return <aside class="arch-chat" aria-label={t('architecture.ask.chat_title')}>
    {head}
    <FirstQuestion runnerName={runnerName} account={account} draft={draft} busy={busy} error={error} onFirst={onFirst} />
  </aside>;
  return <aside class="arch-chat" aria-label={t('architecture.ask.chat_title')}>
    {head}
    {chat?.id === chatId ? <ChatConversation key={chat.id} s={s} chat={chat} compact hideComposer />
      : failed ? <p class="arch-note error" role="alert">{failed} <button type="button" class="link" onClick={() => setTurn(turn + 1)}>{t('action_runs.retry')}</button></p>
      : <p class="arch-list-empty muted" role="status">{t('app.app.loading')}</p>}
    <AskBar about={about} busy={busy} error={error} onAsk={onAsk} onForget={onForget} />
  </aside>;
}

function FirstQuestion({ runnerName, account, draft, busy, error, onFirst }: Pick<ChatPanelProps, 'runnerName' | 'account' | 'draft' | 'busy' | 'error' | 'onFirst'>) {
  const [text, setText] = useState(draft);
  useEffect(() => { if (draft) setText(draft); }, [draft]);
  const tooLong = bytes(text) > QUESTION_BYTES;
  const ready = account.valid && !!text.trim() && !tooLong && !busy;
  return <form class="arch-first" onSubmit={(e) => { e.preventDefault(); if (ready) onFirst(text.trim()); }}>
    <p>{t('architecture.ask.first_what', { runner: runnerName || t('architecture.words.the_runner') })}</p>
    <p class="muted">{t('architecture.ask.first_cost')}</p>
    <AccountFields view={account} disabled={busy} />
    <label class="field">
      <span class="label">{t('architecture.ask.field')}</span>
      <textarea id="arch-ask-field" class={cx('textarea', tooLong && 'invalid')} rows={3} value={text} placeholder={t('architecture.ask.placeholder')} onInput={(e) => setText(e.currentTarget.value)} />
    </label>
    {tooLong && <p class="arch-note error" role="alert">{t('architecture.ask.too_long')}</p>}
    {error && <p class="arch-note error" role="alert">{error}</p>}
    <div class="arch-actions">
      <button type="submit" class="btn primary" disabled={!ready}>{busy ? t('architecture.ask.sending') : t('architecture.ask.ask')}</button>
    </div>
  </form>;
}
