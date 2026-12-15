import { modelOptions } from '../model-options';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import { HARNESSES } from '../data';
import { ago, href, Icon, swap, useMedia, useNow, useRoute } from '../lib';
import { realLeadChoiceOptions, resolveRealLeadChoice } from '../project-lead';
import { useChats, type ChatChoices } from '../server/chats';
import { ofHarness, preferredOn, signInsOffered, usableOn, useSignIns, verifiedAccountChoices } from '../server/signins';
import { captureSession } from '../server/sync';
import { runsAgents } from '../server/tests';
import { t } from '../texts';
import type { State } from '../types';
import { ChatConversation, chatStatus, NewChat, useNewChatFocus, type ChatOpening } from './scoped-chat';
import '../css/global-chat.css';

// The floating chat never takes a parent, machine or account from the page behind it.
const parent = { scope: ChatScope.GLOBAL };

interface Option { id: string; label: string; disabled?: boolean }
function StudioChoice({ label, options, value = '', onPick, fallback }: {
  label: string; options: Option[]; value?: string; onPick: (id: string) => void; fallback?: string;
}) {
  const missing = !options.some((option) => option.id === value) && (!!value || !fallback);
  return <label class="field">
    <span class="label">{label}</span>
    <select class="select" value={value} disabled={!options.length && !(fallback && value)}
      onChange={(e) => onPick(e.currentTarget.value)}>
      {missing && <option disabled value={value}>{t('chats.global.missing')}</option>}
      {fallback && <option value="">{fallback}</option>}
      {options.map((o) => <option key={o.id} value={o.id} disabled={o.disabled}>{o.label || o.id}</option>)}
    </select>
  </label>;
}

export function StudioSetup({ s, active, pending, onPending, onCreated, close, opening }: {
  opening?: ChatOpening;
  s: State; active: boolean; pending: boolean; onPending: (value: boolean) => void; onCreated: (chat: Chat) => void; close: () => void;
}) {
  const scope = active ? captureSession() : null;
  const { rows, ready } = useSignIns(scope);
  const [pick, setPick] = useState<ChatChoices>({});
  const machines = s.machines.filter(runsAgents);
  const available = (id: string) => {
    if (!scope) return [];
    const verified = new Set(verifiedAccountChoices(scope, id).map((a) => a.account));
    return realLeadChoiceOptions(scope, id).flatMap(({ harness, signInId }) => {
      if (harness !== 'claude' && harness !== 'codex') return [];
      // Only the named account can use the machine report. Other accounts need their own description.
      const described = rows.filter((a) => a.id === signInId || verified.has(a.id));
      const account = preferredOn(described, harness, id);
      return account ? [{ harness, signInId: account.id }] : [];
    });
  };
  const online = machines.filter((m) => m.status === 'online');
  const clientId = pick.clientId ?? (online.find((m) => available(m.id).length) ?? online[0])?.id ?? '';
  const harnesses = available(clientId);
  const harness = pick.harness ?? harnesses[0]?.harness ?? '';
  const accounts = ofHarness(rows, harness).filter((a) => a.enabled && usableOn(a, clientId));
  const signInId = pick.signInId ?? harnesses.find((c) => c.harness === harness)?.signInId;
  const report = scope && signInId ? realLeadChoiceOptions(scope, clientId, signInId).find((c) => c.harness === harness) : undefined;
  const description = report?.result.case === 'description' ? report.result.value : undefined;
  const models = modelOptions(description?.models ?? []);
  const efforts = pick.modelId ? models.find((m) => m.id === pick.modelId)?.efforts ?? [] : description?.defaultModelEfforts ?? [];
  const choices = { ...pick, clientId, harness, signInId };
  const machine = machines.find((m) => m.id === clientId);
  const valid = scope && ready && machine?.status === 'online' && harnesses.some((c) => c.harness === harness)
    && accounts.some((a) => a.id === signInId)
    && resolveRealLeadChoice(scope, clientId, choices);

  // Pin the displayed defaults before the first input. A deferred effect could overwrite a manual selection.
  useLayoutEffect(() => {
    if (valid && !pick.signInId) setPick({ ...pick, clientId, harness, signInId });
  }, [!!valid, clientId, harness, signInId, pick.signInId]);

  const problem = !online.length ? t('chats.global.machine')
    : machine && machine.status !== 'online' ? t('repositories.page.machine_offline', { name: machine.name })
    : signInsOffered() && !ready ? t('app.app.loading')
    : !harnesses.length ? t('chats.global.account')
    : !valid ? t('chats.global.unavailable') : '';
  const fallback = t('repositories.page.harness_default');
  return <>
    <div class="studio-setup">
      {!opening && <>
        <h3>{t('chats.new')}</h3>
        <p class="muted">{t('chats.global.hint')}</p>
      </>}
      <fieldset disabled={pending}>
        <StudioChoice label={t('chat.aside.machine')} value={clientId} onPick={(id) => setPick({ clientId: id })}
          options={machines.map((m) => ({ id: m.id, label: m.status === 'online' ? m.name : m.name + ' ' + t('dialogs.real_new_project.offline'),
            disabled: m.status !== 'online' }))} />
        <StudioChoice label={t('repositories.page.harness')} value={harness} onPick={(id) => setPick({ clientId, harness: id })}
          options={harnesses.map((c) => ({ id: c.harness, label: HARNESSES[c.harness]?.name ?? c.harness }))} />
        <StudioChoice label={t('signins.lead_account')} value={signInId} onPick={(id) => setPick({ clientId, harness, signInId: id })}
          options={accounts.map((a) => ({ id: a.id, label: a.name }))} />
        <StudioChoice label={t('repositories.page.model')} value={pick.modelId} options={models} fallback={fallback}
          onPick={(id) => setPick({ clientId, harness, signInId, modelId: id || undefined })} />
        <StudioChoice label={t('repositories.page.effort')} value={pick.effortId} options={efforts} fallback={fallback}
          onPick={(id) => setPick({ ...choices, effortId: id || undefined })} />
      </fieldset>
      {problem && <p class="muted" role="status">{problem}{' '}
        {!online.length ? <a class="link" href={href('/machines')} onClick={close}>{t('ui.page_names.machines')}</a>
          : (!signInsOffered() || ready) && !harnesses.length && <a class="link" href={href('/harnesses')} onClick={close}>{t('ui.page_names.harnesses')}</a>}
      </p>}
    </div>
    <NewChat parent={parent} opening={opening} choices={choices} disabled={!valid} onCreated={onCreated} onPending={onPending} />
  </>;
}

function StudioChats({ s, selected, history, choose, requested, focusId }: {
  s: State; selected?: Chat; history: boolean; choose: (chat: Chat) => void; requested: string | null; focusId?: string;
}) {
  const { chats: all, loading, error, refresh } = useChats(parent);
  const chats = all.filter((chat) => !chat.skillsLevel);
  const now = useNow();
  const linked = requested && all.find((chat) => chat.id === requested);
  useLayoutEffect(() => { if (linked) choose(linked); }, [linked]);
  if (requested) return <div class="studio-history" role="status">
    {loading || linked ? t('app.app.loading') : <>
      {error || t('chats.not_found')} <button type="button" class="link" onClick={refresh}>{t('action_runs.retry')}</button>
    </>}
  </div>;
  // The creation response can arrive before the list knows about the new conversation.
  const current = selected && (chats.find((chat) => chat.id === selected.id) ?? selected);
  if (!history && current) return <ChatConversation key={current.id} s={s} chat={current} focusId={focusId} compact />;
  return <div class="studio-history">
    {error && <div class="row error-text" role="alert"><span class="grow">{error}</span>
      <button type="button" class="btn sm" onClick={refresh}>{t('action_runs.retry')}</button></div>}
    {!error && !chats.length && <p role="status" class="muted">{loading ? t('app.app.loading') : t('chats.global.empty')}</p>}
    {chats.map((chat) => <button key={chat.id} class="studio-history-row" type="button" aria-current={selected?.id === chat.id}
      onClick={() => choose(chat)}>
      <Icon name="message-square" size={15} class="muted" />
      <span class="grow col">
        <span class="truncate" title={chat.title}>{chat.title}</span>
        <span class="muted truncate">{chatStatus(s, chat)}</span>
      </span>
      {chat.updatedAt && <span class="faint">{ago(timestampMs(chat.updatedAt), now)}</span>}
    </button>)}
  </div>;
}

export function GlobalChat({ s }: { s: State }) {
  const route = useRoute();
  const phone = useMedia('(max-width: 500px)');
  const [view, setView] = useState<'chat' | 'history' | 'closed'>();
  const [selected, setSelected] = useState<Chat>();
  const [focusId, setFocusId] = useState<string>();
  const [pending, setPending] = useState(false);
  const launcher = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const requested = pending ? null : route.query.get('studioChat');
  const open = !!requested || view === 'chat' || view === 'history';
  const history = !requested && view === 'history';
  const leaveLink = () => {
    if (!requested) return;
    const [path, query] = location.hash.slice(1).split('?');
    const params = new URLSearchParams(query);
    if (params.get('studioChat') !== requested) return;
    params.delete('studioChat');
    params.delete('req');
    swap(path + (params.size ? '?' + params : ''));
  };
  const choose = (chat?: Chat) => {
    const request = requested && route.query.get('req');
    setFocusId(request ? 'req-' + request : undefined);
    setSelected(chat);
    setView((current) => !requested && current === 'closed' ? current : 'chat');
    leaveLink();
  };
  const close = () => { leaveLink(); setFocusId(undefined); setView('closed'); };
  useLayoutEffect(() => {
    if (open) panel.current?.focus();
    else if (view === 'closed') launcher.current?.focus();
  }, [open, view, selected?.id]);
  const focusCreated = useNewChatFocus(panel, open && !history && !requested ? selected?.id : undefined);

  // The on-screen keyboard reduces the visual viewport without changing the layout viewport.
  useLayoutEffect(() => {
    const viewport = window.visualViewport;
    const el = panel.current;
    if (!open || !phone || !viewport || !el) return;
    const fit = () => {
      el.style.top = viewport.offsetTop + 'px';
      el.style.height = viewport.height + 'px';
    };
    fit();
    viewport.addEventListener('resize', fit);
    viewport.addEventListener('scroll', fit);
    return () => {
      viewport.removeEventListener('resize', fit);
      viewport.removeEventListener('scroll', fit);
      el.style.top = el.style.height = '';
    };
  }, [open, phone]);

  return <>
    {!open && <button class="studio-launch" type="button" ref={launcher} aria-label={t('chats.global.open')}
      title={t('chats.global.open')} aria-haspopup="dialog" onClick={() => setView('chat')}>
      <Icon name="message-square" size={22} />
    </button>}
    {(view || requested) && <div role="dialog" class="studio-chat" aria-modal={phone} aria-label={t('chats.global.title')} tabIndex={-1} ref={panel} hidden={!open}
      onKeyDown={(e) => {
        if (phone && e.key === 'Tab') {
          const fields = [...e.currentTarget.querySelectorAll<HTMLElement>('button, a[href], textarea, input, select, summary, [tabindex="0"]')]
            .filter((el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length);
          const first = fields[0], last = fields.at(-1);
          if (e.shiftKey && (e.target === first || e.target === e.currentTarget)) { e.preventDefault(); last?.focus(); }
          if (!e.shiftKey && e.target === last) { e.preventDefault(); first?.focus(); }
        }
        if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing) return;
        e.stopPropagation();
        if (history) setView('chat'); else close();
      }}>
      <header class="row studio-bar">
        {history ? <button type="button" class="icon-btn" aria-label={t('chats.global.back')} title={t('chats.global.back')}
          onClick={() => setView('chat')}><Icon name="arrow-left" size={18} /></button> : <Icon name="message-square" size={17} />}
        <h2 class="grow truncate">{history ? t('chats.global.history') : t('chats.global.title')}</h2>
        {!history && <button type="button" class="icon-btn" aria-label={t('chats.global.history')} title={t('chats.global.history')}
          disabled={pending} onClick={() => { leaveLink(); setView('history'); }}><Icon name="history" size={18} /></button>}
        {(history || selected) && <button type="button" class="icon-btn" aria-label={t('chats.new')} title={t('chats.new')}
          onClick={() => choose()}><Icon name="plus" size={18} /></button>}
        <button type="button" class="icon-btn" aria-label={t('chats.global.close')} title={t('chats.global.close')}
          onClick={close}><Icon name="x" size={18} /></button>
      </header>
      {/* Keep the opening draft while browsing history or minimizing the widget. */}
      {!selected && <div class="studio-new" hidden={history || !!requested}>
        <StudioSetup s={s} active={!requested && view === 'chat' || pending} pending={pending} onPending={setPending}
          onCreated={(chat) => { focusCreated(chat); choose(chat); }} close={close} />
      </div>}
      {open && (history || selected || requested) && <StudioChats s={s} history={history} selected={selected} choose={choose}
        requested={requested} focusId={focusId} />}
    </div>}
  </>;
}
