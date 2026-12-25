import { modelOptions } from '../model-options';
import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { ChatScope, type Chat } from '@lgtm/api/chats';
import { placeOf, repositoryAgentOf } from '../server/agent-records';
import { HARNESSES, PERMISSION_MODES } from '../data';
import { ago, href, Icon, persist, remember, swap, useMedia, useNow, useRoute } from '../lib';
import { realLeadChoiceOptions, resolveRealLeadChoice } from '../project-lead';
import { useChats, type ChatChoices } from '../server/chats';
import { ofHarness, preferredOn, signInsOffered, usableOn, useSignIns, verifiedAccountChoices } from '../server/signins';
import { captureSession } from '../server/sync';
import { useStanding } from '../server/sign-in-standing';
import { StandingNotice, standingWord, useHarnessesInNeed } from '../sign-in-notice';
import { runsAgents } from '../server/tests';
import { t } from '../texts';
import type { State } from '../types';
import { ChatConversation, chatStatus, NewChat, useNewChatFocus, type ChatOpening } from './scoped-chat';
import { terminalsOffered } from '../server/terminals';
import { useChatPosition } from './chat-position';
import { SuperChat } from './super-chat';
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
  const [selectedRepo, selectRepo] = useState('');
  // Skills and pull review openings always retain their read-only isolation.
  const repositoryId = opening ? '' : selectedRepo;
  const workspaces = s.repos.flatMap((repo) => {
    const agent = repositoryAgentOf(s, repo.id);
    if (!agent) return [];
    const id = placeOf(agent).runnerId;
    const machine = machines.find((m) => m.id === id);
    const writable = PERMISSION_MODES.indexOf(agent.permission) >= 2;
    return [{ id: repo.id, client: id, permission: agent.permission, label: [repo.name, machine?.name || t('chats.global.missing'), !writable && agent.permission].filter(Boolean).join(' · '),
      disabled: !writable || machine?.status !== 'online' }];
  });
  const workspace = workspaces.find((item) => item.id === repositoryId);
  const parentScope = repositoryId ? { scope: ChatScope.REPOSITORY, repositoryId } : parent;
  const workspaceValid = !repositoryId || (!!workspace && !workspace.disabled && workspace.client === pick.runnerId);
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
  const runnerId = pick.runnerId ?? (online.find((m) => available(m.id).length) ?? online[0])?.id ?? '';
  const harnesses = available(runnerId);
  // A harness whose sign-in does not work on the machine stays in the list with its state.
  const needy = useHarnessesInNeed(scope, s, runnerId, harnesses.map((c) => c.harness)).filter((c) => c.harness === 'claude' || c.harness === 'codex');
  const harness = pick.harness ?? harnesses[0]?.harness ?? needy[0]?.harness ?? '';
  const accounts = ofHarness(rows, harness).filter((a) => a.enabled && usableOn(a, runnerId));
  const signInId = pick.signInId ?? harnesses.find((c) => c.harness === harness)?.signInId;
  const standing = useStanding(scope, s, 'chat', harness || undefined, runnerId, signInId);
  const report = scope && signInId ? realLeadChoiceOptions(scope, runnerId, signInId).find((c) => c.harness === harness) : undefined;
  const description = report?.result.case === 'description' ? report.result.value : undefined;
  const models = modelOptions(description?.models ?? []);
  const efforts = pick.modelId ? models.find((m) => m.id === pick.modelId)?.efforts ?? [] : description?.defaultModelEfforts ?? [];
  const choices = { ...pick, runnerId, harness, signInId };
  const machine = machines.find((m) => m.id === runnerId);
  const valid = workspaceValid && scope && ready && !standing?.held && machine?.status === 'online' && harnesses.some((c) => c.harness === harness)
    && accounts.some((a) => a.id === signInId)
    && resolveRealLeadChoice(scope, runnerId, choices);

  // Pin the displayed defaults before the first input. A deferred effect could overwrite a manual selection.
  useLayoutEffect(() => {
    if (valid && !pick.signInId) setPick({ ...pick, runnerId, harness, signInId });
  }, [!!valid, runnerId, harness, signInId, pick.signInId]);

  const problem = !online.length ? t('chats.global.machine')
    : machine && machine.status !== 'online' ? t('repositories.page.machine_offline', { name: machine.name })
    : signInsOffered() && !ready ? t('app.app.loading')
    : standing && standing.kind !== 'works' && (standing.signIn || pick.harness) ? ''
    : !harnesses.length ? t('chats.global.account')
    : !valid ? t('chats.global.unavailable') : '';
  const fallback = t('repositories.page.harness_default');
  return <>
    <div class="studio-setup">
      {!opening && <>
        <h3>{t('chats.new')}</h3>
        <p class="muted">{workspace ? t('chats.global.write_hint', { permission: workspace.permission }) : t('chats.global.hint')}</p>
      </>}
      <fieldset disabled={pending}>
        {!opening && <StudioChoice label={t('chats.global.workspace')} value={repositoryId}
          options={workspaces} fallback={t('chats.global.scratch')} onPick={(id) => {
            selectRepo(id);
            const client = workspaces.find((item) => item.id === id)?.client;
            if (client && client !== pick.runnerId) setPick({ runnerId: client });
          }} />}
        {!repositoryId && <StudioChoice label={t('chat.aside.machine')} value={runnerId} onPick={(id) => setPick({ runnerId: id })}
          options={machines.map((m) => ({ id: m.id, label: m.status === 'online' ? m.name : m.name + ' ' + t('dialogs.real_new_project.offline'),
            disabled: m.status !== 'online' }))} />}
        <StudioChoice label={t('repositories.page.harness')} value={harness} onPick={(id) => setPick({ runnerId, harness: id })}
          options={[...harnesses.map((c) => ({ id: c.harness, label: HARNESSES[c.harness]?.name ?? c.harness })),
            ...needy.map((c) => ({ id: c.harness, label: (HARNESSES[c.harness]?.name ?? c.harness) + ' · ' + standingWord(c.kind) }))]} />
        <StudioChoice label={t('signins.lead_account')} value={signInId} onPick={(id) => setPick({ runnerId, harness, signInId: id })}
          options={accounts.map((a) => ({ id: a.id, label: a.name }))} />
        <StudioChoice label={t('repositories.page.model')} value={pick.modelId} options={models} fallback={fallback}
          onPick={(id) => setPick({ runnerId, harness, signInId, modelId: id || undefined })} />
        <StudioChoice label={t('repositories.page.effort')} value={pick.effortId} options={efforts} fallback={fallback}
          onPick={(id) => setPick({ ...choices, effortId: id || undefined })} />
      </fieldset>
      {problem && <p class="muted" role="status">{problem}{' '}
        {!online.length ? <a class="link" href={href('/machines')} onClick={close}>{t('ui.page_names.machines')}</a>
          : (!signInsOffered() || ready) && !harnesses.length && <a class="link" href={href('/harnesses')} onClick={close}>{t('ui.page_names.harnesses')}</a>}
      </p>}
    </div>
    {machine?.status === 'online' && (standing?.signIn || pick.harness) && <StandingNotice s={s} scope={scope} standing={standing} />}
    <NewChat parent={parentScope} opening={opening} choices={repositoryId ? { ...choices, studioWorkspace: true } : choices} disabled={!valid} onCreated={onCreated} onPending={onPending} />
  </>;
}

function StudioChats({ s, selected, history, choose, requested, focusId }: {
  s: State; selected?: Chat; history: boolean; choose: (chat: Chat) => void; requested: string | null; focusId?: string;
}) {
  const { chats: all, loading, error, refresh } = useChats({ ...parent, includeRepositoryChats: true });
  const locationLabel = (chat: Chat) => chat.scope === ChatScope.REPOSITORY
    ? [s.repos.find((r) => r.id === chat.repositoryId)?.name ?? t('chats.global.missing'),
      s.machines.find((m) => m.id === chat.runnerId)?.name, s.chatAgents?.get(chat.agentId)?.permission].filter(Boolean).join(' · ')
    : '';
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
  if (!history && current) return <>
    {current.scope === ChatScope.REPOSITORY && <div class="studio-workspace truncate" title={locationLabel(current)}>{locationLabel(current)}</div>}
    <ChatConversation key={current.id} s={s} chat={current} focusId={focusId} compact />
  </>;
  return <div class="studio-history">
    {error && <div class="row error-text" role="alert"><span class="grow">{error}</span>
      <button type="button" class="btn sm" onClick={refresh}>{t('action_runs.retry')}</button></div>}
    {!error && !chats.length && <p role="status" class="muted">{loading ? t('app.app.loading') : t('chats.global.empty')}</p>}
    {chats.map((chat) => <button key={chat.id} class="studio-history-row" type="button" aria-current={selected?.id === chat.id}
      onClick={() => choose(chat)}>
      <Icon name="message-square" size={15} class="muted" />
      <span class="grow col">
        <span class="truncate" title={chat.title}>{chat.title}</span>
        <span class="muted truncate">{[locationLabel(chat), chatStatus(s, chat)].filter(Boolean).join(' · ')}</span>
      </span>
      {chat.updatedAt && <span class="faint">{ago(timestampMs(chat.updatedAt), now)}</span>}
    </button>)}
  </div>;
}

type ChatSize = { width: number; height: number };
const sizeKey = 'superChatSize';

// The bottom right corner stays anchored. Measure the visible rectangle at
// drag start, since the viewport may be smaller than the saved preference.
function ResizeHandles({ resize }: { resize: (size: ChatSize | null) => void }) {
  const drag = useRef<{ id: number; x: number; y: number; rect: DOMRect } | null>(null);
  return <>{(['corner', 'top', 'left'] as const).map(edge => {
    const adjust = (rect: DOMRect, dx: number, dy: number) => {
      resize({
        width: Math.round(Math.min(rect.right, Math.max(400, rect.width - (edge === 'top' ? 0 : dx)))),
        height: Math.round(Math.min(rect.bottom, Math.max(320, rect.height - (edge === 'left' ? 0 : dy)))),
      });
    };
    return <button key={edge} type="button" class={'super-grip ' + edge} aria-label={t(`super.resize.${edge}`)}
      title={t('super.resize.hint')} onPointerDown={e => {
        if (!e.isPrimary || e.button !== 0) return;
        e.preventDefault();
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, rect: e.currentTarget.parentElement!.getBoundingClientRect() };
      }}
      onPointerMove={e => {
        const start = drag.current;
        if (start?.id === e.pointerId) adjust(start.rect, e.clientX - start.x, e.clientY - start.y);
      }}
      onLostPointerCapture={() => { drag.current = null; }}
      onDblClick={() => resize(null)}
      onKeyDown={e => {
        if (e.key === 'Home' || e.key === 'Enter') { e.preventDefault(); resize(null); return; }
        const step = e.shiftKey ? 64 : 16;
        const dx = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0;
        const dy = e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0;
        if (!dx && !dy) return;
        e.preventDefault();
        e.stopPropagation();
        adjust(e.currentTarget.parentElement!.getBoundingClientRect(), dx, dy);
      }} />;
  })}</>;
}

export function GlobalChat({ s, hideForVoice }: { s: State; hideForVoice: { current: (() => void) | null } }) {
  const route = useRoute();
  const [hostMode, setHostMode] = useState(false);
  const [size, resize] = useState(() => {
    const saved = persist<ChatSize | null>(sizeKey, null);
    return saved && Number.isFinite(saved.width) && Number.isFinite(saved.height) ? saved : null;
  });
  useLayoutEffect(() => {
    const timer = setTimeout(() => remember(sizeKey, size), 120);
    return () => clearTimeout(timer);
  }, [size]);
  const phone = useMedia('(max-width: 500px)');
  const [view, setView] = useState<'chat' | 'history' | 'closed' | 'minimized'>();
  const [selected, setSelected] = useState<Chat>();
  const [focusId, setFocusId] = useState<string>();
  const [pending, setPending] = useState(false);
  const launcher = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const requested = pending ? null : route.query.get('studioChat');
  const open = !!requested || view === 'chat' || view === 'history';
  const host = hostMode && !requested && terminalsOffered();
  const minimized = host && view === 'minimized';
  const moveLauncher = useChatPosition(launcher, 'studioLauncherPosition', !open);
  const movePanel = useChatPosition(panel, 'studioChatPosition', open && !phone);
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
    setHostMode(false);
    setSelected(chat);
    setView((current) => !requested && current === 'closed' ? current : 'chat');
    leaveLink();
  };
  const close = () => { leaveLink(); setFocusId(undefined); setView('closed'); };
  // A voice transfer opens the destination conversation behind this floating panel.
  useLayoutEffect(() => {
    if (!open) return;
    hideForVoice.current = host ? () => setView('minimized') : close;
    return () => { hideForVoice.current = null; };
  }, [open, host, requested]);
  useLayoutEffect(() => {
    if (open) panel.current?.focus();
    else if (view === 'closed' || view === 'minimized') launcher.current?.focus();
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
    {!open && <button class={minimized ? 'studio-launch super-restore' : 'studio-launch'} type="button" ref={launcher}
      aria-label={minimized ? t('super.restore') : t('chats.global.open')} aria-haspopup="dialog"
      title={[minimized ? t('super.restore') : t('chats.global.open'), t('chats.global.move')].join(' · ')}
      {...moveLauncher} onClick={() => setView('chat')}>
      {minimized ? <><Icon name="square-terminal" size={18} />{t('super.title')}</> : <Icon name="message-square" size={22} />}
    </button>}
    {(view || requested) && <div role="dialog" class={host ? "studio-chat super-session" : "studio-chat"} aria-modal={phone} aria-label={t('chats.global.title')} tabIndex={-1} ref={panel} hidden={!open}
      style={host && !phone && size ? { '--super-width': size.width + 'px', '--super-height': size.height + 'px' } : undefined}
      onKeyDown={(e) => {
        if (phone && e.key === 'Tab' && !host) {
          const fields = [...e.currentTarget.querySelectorAll<HTMLElement>('button, a[href], textarea, input, select, summary, [tabindex="0"]')]
            .filter((el) => el.tabIndex >= 0 && !el.matches(':disabled') && el.getClientRects().length);
          const first = fields[0], last = fields.at(-1);
          if (e.shiftKey && (e.target === first || e.target === e.currentTarget)) { e.preventDefault(); last?.focus(); }
          if (!e.shiftKey && e.target === last) { e.preventDefault(); first?.focus(); }
        }
        if (host && (e.target as HTMLElement).closest('.term')) return;
        if (e.key !== 'Escape' || e.defaultPrevented || e.isComposing) return;
        e.stopPropagation();
        if (history) setView('chat'); else close();
      }}>
      <header class="row studio-bar" {...movePanel} tabIndex={phone ? undefined : 0}
        title={phone ? undefined : t('chats.global.move')}>
        {host ? <button type="button" class="icon-btn" aria-label={t('chats.global.back')} onClick={() => setHostMode(false)}>
          <Icon name="arrow-left" size={18} /></button> : history ? <button type="button" class="icon-btn" aria-label={t('chats.global.back')} title={t('chats.global.back')}
          onClick={() => setView('chat')}><Icon name="arrow-left" size={18} /></button> : <Icon name="message-square" size={17} />}
        <h2 class="grow truncate">{host ? t('super.title') : history ? t('chats.global.history') : t('chats.global.title')}</h2>
        {!host && !history && !requested && terminalsOffered() && <button type="button" class="btn sm" disabled={pending}
          onClick={() => setHostMode(true)}><Icon name="square-terminal" size={15} />{t('super.title')}</button>}
        {!host && !history && <button type="button" class="icon-btn" aria-label={t('chats.global.history')} title={t('chats.global.history')}
          disabled={pending} onClick={() => { leaveLink(); setView('history'); }}><Icon name="history" size={18} /></button>}
        {!host && (history || selected) && <button type="button" class="icon-btn" aria-label={t('chats.new')} title={t('chats.new')}
          onClick={() => choose()}><Icon name="plus" size={18} /></button>}
        {host && <button type="button" class="icon-btn" aria-label={t('super.minimize')} title={t('super.minimize')}
          onClick={() => setView('minimized')}><Icon name="minus" size={18} /></button>}
        <button type="button" class="icon-btn" aria-label={t('chats.global.close')} title={t('chats.global.close')}
          onClick={close}><Icon name="x" size={18} /></button>
      </header>
      {/* Keep the opening draft while browsing history or minimizing the widget. */}
      {host && <SuperChat s={s} active={open || minimized} visible={open} />}
      {host && !phone && <ResizeHandles resize={resize} />}
      {!selected && <div class="studio-new" hidden={host || history || !!requested}>
        <StudioSetup s={s} active={!host && !requested && view === 'chat' || pending} pending={pending} onPending={setPending}
          onCreated={(chat) => { focusCreated(chat); choose(chat); }} close={close} />
      </div>}
      {!host && open && (history || selected || requested) && <StudioChats s={s} history={history} selected={selected} choose={choose}
        requested={requested} focusId={focusId} />}
    </div>}
  </>;
}
