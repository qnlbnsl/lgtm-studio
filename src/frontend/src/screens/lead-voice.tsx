import { createContext, type ComponentChildren, type RefObject } from 'preact';
import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { VoiceProposal, VoiceOutput } from '@lgtm/api/voice_call';
import { ThreadItemKind, type ThreadItem } from '@lgtm/api/agents';
import { watchAddons, type Addon } from '../server/addons';
import { actionOptions, requestKey } from '../server/agent-actions';
import { VoiceCall } from '../server/lead-voice';
import type { SessionScope } from '../server/sync';
import { routeForAgent } from '../data';
import { Icon, cx, go, store } from '../lib';
import type { Agent, State } from '../types';
import { t } from '../texts';
import '../css/lead-voice.css';

function talk(addon: Addon) {
  return addon.manifest?.provides?.composer.find(c => c.does === 'talk' && c.speaks);
}

type Speaker = { id: string; name: string; voice: string };
type ChatLevel = 'studio' | 'repository' | 'project';
type Navigate = (lead: Agent, path: string) => void;
type Target = {
  scope: SessionScope; agent: Agent; level: ChatLevel | 'team'; viewport: { current: HTMLDivElement | null };
};
export function voiceLevelFor(role: Agent['role'], chatLevel?: ChatLevel): Target['level'] | undefined {
  switch (role) {
    case 'chat': return chatLevel;
    case 'repository-agent': return 'repository';
    case 'project-lead': return 'project';
    case 'team-lead': return 'team';
  }
}
type Voice = { target?: Target | undefined; live: boolean; open: (target: Target) => void; close: () => void };
const VoiceContext = createContext<Voice | undefined>(undefined);
// A lost voice connection must not turn a retry into a second instruction.
// Keep only unresolved keys for the lifetime of the signed-in page.
const unresolved = new WeakMap<AbortSignal, Map<string, string>>();

function providers() {
  return watchAddons()?.addons.filter(a => a.shipped && a.manifest?.kind === 'voice' &&
    talk(a) && a.installed?.effective === 'on') ?? [];
}

// The voice buttons of the message boxes on screen, with the agent of each.
// The call bar floats above the newest one that is shown.
const anchors = new Map<HTMLElement, string>();
const anchorWatchers = new Set<() => void>();
const anchorsChanged = () => { for (const watch of anchorWatchers) watch(); };
function shownAnchor() {
  return [...anchors.keys()].reverse().find(el => el.isConnected && el.getClientRects().length > 0);
}

// A request of the call that needs the owner waits with the other answers of the speaker's chat.
export type VoiceDecision = { id: string; agentId: string; title: string; vendor: string; answer: (allow: boolean) => void };
let decisions: VoiceDecision[] = [];
const decisionWatchers = new Set<() => void>();
function setDecisions(next: VoiceDecision[]) {
  decisions = next;
  for (const watch of decisionWatchers) watch();
}
export function useVoiceDecisions(agentId: string) {
  const [, tick] = useState(0);
  useEffect(() => {
    const watch = () => tick(n => n + 1);
    decisionWatchers.add(watch);
    return () => { decisionWatchers.delete(watch); };
  }, []);
  return decisions.filter(d => d.agentId === agentId);
}

// The signed-in page owns one call. Navigating to another chat must neither
// close the microphone nor change which lead receives a spoken question.
export function VoiceHost({ s, children, onNavigate }: { s: State; children?: ComponentChildren; onNavigate: Navigate }) {
  const [target, open] = useState<Target>();
  const [live, setLive] = useState(false);
  const offered = target ? providers() : [];
  const close = () => { open(undefined); setLive(false); };
  useLayoutEffect(() => {
    if (target && !offered.length) close();
  }, [target, offered.length]);
  return <VoiceContext.Provider value={{ target, live, open, close }}>
    {children}
    {target && !!offered.length && <Controls {...target} s={s} offered={offered} dismiss={close} setLive={setLive} onNavigate={onNavigate} />}
  </VoiceContext.Provider>;
}

/** The voice button in a lead's message box. Without a voice add-on it stays on screen, greyed out. */
export function VoiceButton({ ready, ...target }: Target & { ready: boolean }) {
  const voice = useContext(VoiceContext);
  const ref = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    anchors.set(el, target.agent.id);
    anchorsChanged();
    return () => { anchors.delete(el); anchorsChanged(); };
  }, [target.agent.id]);
  const none = !voice || !providers().length;
  const mine = voice?.target?.agent.id === target.agent.id;
  const label = none ? t('voice.none') : voice.live ? t('voice.on') : t('voice.title');
  const off = none || voice.live || (!ready && !mine);
  return <button ref={ref} type="button" class="pick voice-pick" aria-label={label} data-tip={label} data-tip-side="top"
    aria-pressed={!none && (voice.live || mine)} aria-disabled={off || undefined}
    onClick={() => {
      if (off) return;
      if (mine) voice.close();
      else voice.open(target);
    }}>
    <Icon name="audio-lines" size={15} />
  </button>;
}

/** An approval the call waits for, drawn as a question card in the waiting answers. */
export function VoiceDecisionCard({ d }: { d: VoiceDecision }) {
  const about = 'voice-ask-' + d.id;
  const title = t('voice.share_title', { vendor: d.vendor });
  return <section class="req qc srq approval" tabindex={-1}
    aria-label={t('thread.request.accessible_title', { kind: t('permissions.card.approval'), title })}>
    <div class="qc-top"><b class="qc-q" id={about}>{title}</b></div>
    <p class="qc-meta"><span>{t('voice.share_details', { name: d.title })}</span></p>
    <div class="req-actions qc-actions">
      <button type="button" class="btn" aria-describedby={about} onClick={() => d.answer(true)}>
        <Icon name="check" size={14} />{t('permissions.answer.allow')}
      </button>
      <button type="button" class="btn" aria-describedby={about} onClick={() => d.answer(false)}>
        <Icon name="x" size={14} />{t('permissions.answer.deny')}
      </button>
    </div>
  </section>;
}

function agentById(id: string) {
  const s = store.state;
  return s.chatAgents?.get(id) ?? s.agents.find(a => a.id === id);
}

// The page follows the lead that speaks.
function showLead(id: string, onNavigate: Navigate) {
  const shown = shownAnchor();
  if (shown && anchors.get(shown) === id) return;
  const lead = agentById(id);
  if (!lead) return;
  const path = routeForAgent(store.state, lead);
  onNavigate(lead, path);
  // The speaker determines the agent. A pinned team from the old view cannot override it.
  go(path, { preserveLead: false });
}

function Controls({ s, scope, agent, level, viewport, offered, dismiss, setLive, onNavigate }: Target & {
  s: State; offered: Addon[]; dismiss: () => void; setLive: (live: boolean) => void; onNavigate: Navigate;
}) {
  const team = level === 'team' && s.teams.find(t => t.project === agent.project && t.lead === agent.id);
  const name = team ? [team.name || agent.name, s.projects.find(p => p.id === agent.project)?.name].filter(Boolean).join(' · ') : agent.name;
  const [expanded, expand] = useState(false);
  const [selected, select] = useState(offered[0]!.id);
  const provider = offered.find(a => a.id === selected) ?? offered[0]!;
  const vendor = provider.manifest!.key?.vendor ?? provider.manifest!.name;
  const [voice, choose] = useState('');
  const [connecting, pending] = useState(false);
  const [error, warn] = useState('');
  const [muted, mute] = useState(false);
  const [speaker, speak] = useState<Speaker>();
  const [queue, setQueue] = useState<VoiceProposal[]>([]);
  const proposal = queue[0];
  const finish = (p: VoiceProposal) => setQueue(q => q.filter(item => item !== p));
  const [evidence, show] = useState<VoiceProposal>();
  const [sending, send] = useState(false);
  const [previous, history] = useState<Speaker[]>([]);
  const currentSpeaker = useRef<Speaker | undefined>(undefined);
  const call = useRef<VoiceCall | undefined>(undefined);
  const next = useRef<{ person: Speaker; stack: Speaker[] } | undefined>(undefined);
  const delivering = useRef(false);
  const seen = useRef(new Set<string>());
  const box = useRef<HTMLDivElement>(null);
  const mic = useRef<HTMLButtonElement>(null);
  const busy = connecting || !!speaker;

  useEffect(() => { setLive(busy); }, [busy]);
  // The end of every thread scrolls clear of the bar.
  useEffect(() => {
    document.documentElement.classList.add('voice-on');
    return () => document.documentElement.classList.remove('voice-on');
  }, []);
  usePlacement(box, busy, dismiss);

  function reset() {
    call.current?.close();
    call.current = next.current = undefined;
    show(undefined);
    seen.current.clear();
    currentSpeaker.current = undefined;
    speak(undefined);
    history([]);
    mute(false);
    pending(false);
    send(false);
    delivering.current = false;
    setQueue([]);
    setDecisions([]);
  }
  useLayoutEffect(() => {
    const stop = () => { reset(); dismiss(); };
    if (scope.signal.aborted || selected !== provider.id) return stop();
    window.addEventListener('pagehide', stop);
    scope.signal.addEventListener('abort', stop);
    return () => {
      window.removeEventListener('pagehide', stop);
      scope.signal.removeEventListener('abort', stop);
      reset();
    };
  }, [scope, provider.id]);

  // The bars follow the lead's voice. A ring round the microphone shows that the call hears the owner.
  useEffect(() => {
    if (!speaker) return undefined;
    let frame = 0;
    let heard = -Infinity;
    const draw = (now: number) => {
      const levels = call.current?.levels() ?? { owner: 0, lead: 0 };
      box.current?.style.setProperty('--lead', levels.lead.toFixed(3));
      if (levels.owner > 0.08) heard = now;
      mic.current?.classList.toggle('hears', now - heard < 300);
      frame = requestAnimationFrame(draw);
    };
    frame = requestAnimationFrame(draw);
    return () => cancelAnimationFrame(frame);
  }, [speaker]);

  function update(event: VoiceOutput['payload']) {
    if (event.case === 'error') {
      if (!call.current?.live) reset();
      pending(false);
      next.current = undefined;
      warn(event.value);
    } else if (event.case === 'ready' && next.current) {
      const { person, stack } = next.current;
      next.current = undefined;
      history(stack);
      currentSpeaker.current = { ...person, voice: event.value.voice };
      speak(currentSpeaker.current);
      choose('');
      setQueue([]);
      setDecisions([]);
      show(undefined);
      pending(false);
      showLead(person.id, onNavigate);
    } else if (event.case === 'proposal') {
      const p = event.value;
      if (seen.current.has(p.proposalId) || !p.proposalId) return;
      seen.current.add(p.proposalId);
      const current = call.current;
      if (p.kind === 'end_call') {
        reset();
        dismiss();
      } else if (p.kind === 'ask_lead' || p.kind === 'dispatch_work') {
        if (!current?.live || !currentSpeaker.current || !p.agentId ||
            (p.kind === 'ask_lead' && currentSpeaker.current.id !== p.agentId) ||
            next.current || !scope.isCurrent() || !p.text.trim() || delivering.current) {
          current?.receipt(p.proposalId, false);
          return;
        }
        void deliver(p, current);
      } else if (p.kind === 'share_messages' && current && currentSpeaker.current) {
        const answer = (allow: boolean) => {
          if (current === call.current) current.receipt(p.proposalId, allow);
          setDecisions(decisions.filter(d => d.id !== p.proposalId));
        };
        const name = p.title || agentById(p.agentId)?.name || p.agentId;
        setDecisions([...decisions, { id: p.proposalId, agentId: currentSpeaker.current.id, title: name, vendor, answer }]);
      } else if (p.kind === 'show_message' || p.kind === 'switch_handoff' || p.kind === 'switch_return_to_lead') {
        setQueue(q => p.kind.startsWith('switch_') ? [p, ...q] : [...q, p]);
      } else {
        current?.receipt(p.proposalId, false);
      }
    }
  }
  function start(person: Speaker, stack: Speaker[]) {
    if (next.current || !scope.isCurrent()) return;
    call.current ??= new VoiceCall(scope.url, scope.signal, update);
    pending(true);
    warn('');
    next.current = { person, stack };
    call.current.start({ agentId: person.id, provider: provider.id, voice: speaker ? '' : voice,
      handsFree: true, previousVoice: speaker?.voice, previousAgentId: stack.at(-1)?.id });
  }

  async function deliver(p: VoiceProposal, current: VoiceCall) {
    delivering.current = true;
    send(true);
    // Use the regular SendMessage request without clearing a separate typed draft.
    const keys = unresolved.get(scope.signal) ?? new Map<string, string>();
    unresolved.set(scope.signal, keys);
    const instruction = JSON.stringify([p.agentId, p.text]);
    const key = keys.get(instruction) ?? requestKey();
    keys.set(instruction, key);
    try {
      const result = await scope.clients.agents.sendMessage({ agentId: p.agentId, text: p.text },
        { ...actionOptions(scope, key, scope.signal), timeoutMs: 30000 });
      keys.delete(instruction);
      if (current === call.current) current.receipt(p.proposalId, true, p.kind === 'ask_lead' ? result.item : undefined);
    } catch {
      if (current === call.current) {
        current.receipt(p.proposalId, false);
        warn(t('voice.check_delivery'));
      }
    } finally {
      if (current === call.current) {
        delivering.current = false;
        send(false);
      }
    }
  }

  // Switching leads and showing a message need no answer from the owner.
  useLayoutEffect(() => {
    if (!proposal || !speaker || sending || connecting) return;
    finish(proposal);
    if (!call.current?.live || !scope.isCurrent() || next.current) return;
    if (proposal.kind === 'switch_handoff' && proposal.agentId && proposal.agentId !== speaker.id) {
      start({ id: proposal.agentId, name: proposal.title || agentById(proposal.agentId)?.name || proposal.agentId, voice: '' }, [...previous, speaker]);
    } else if (proposal.kind === 'switch_return_to_lead' && previous.length) {
      start(previous[previous.length - 1]!, previous.slice(0, -1));
    } else if (proposal.kind === 'show_message' && /^\d+$/.test(proposal.messageNumber)) {
      const msg = proposal.agentId === agent.id && viewport.current?.querySelector<HTMLElement>('[data-message-item="' + proposal.messageNumber + '"]');
      if (msg && msg.isConnected && !msg.closest('[hidden]') && msg.getClientRects().length) {
        msg.scrollIntoView({ block: 'center' });
        msg.focus({ preventScroll: true });
        msg.classList.add('mc-flash');
        msg.addEventListener('animationend', () => msg.classList.remove('mc-flash'), { once: true });
      } else {
        show(proposal);
      }
    }
  }, [proposal, speaker, sending, connecting]);

  const status = connecting ? t('voice.connect') : muted ? t('voice.muted') : t('voice.listening');
  return <div ref={box} class="voice-float" role="region" aria-label={t('voice.title')}
    onKeyDown={(e) => { if (e.key === 'Escape' && !busy) dismiss(); }}>
    {evidence && <Evidence key={evidence.proposalId} scope={scope} source={evidence} close={() => show(undefined)} />}
    {error && <div class="voice-note" role="alert">
      <span>{error}</span>
      <button type="button" class="icon-btn sm" aria-label={t('voice.dismiss_error')} onClick={() => warn('')}>
        <Icon name="x" size={14} />
      </button>
    </div>}
    {busy ? <div class={cx('voice-bar', connecting && 'connecting')}>
      <span class="voice-wave" aria-hidden="true"><i /><i /><i /><i /><i /></span>
      <button type="button" class="voice-who truncate" onClick={() => speaker && showLead(speaker.id, onNavigate)}>{speaker?.name ?? name}</button>
      <span class="voice-status" role="status">{status}</span>
      <button ref={mic} type="button" class="voice-round" aria-pressed={muted} disabled={connecting}
        aria-label={muted ? t('voice.unmute') : t('voice.mute')} data-tip={muted ? t('voice.unmute') : t('voice.mute')} data-tip-side="top"
        onClick={() => { call.current?.mute(!muted); mute(!muted); }}>
        <Icon name={muted ? 'mic-off' : 'mic'} size={15} />
      </button>
      <button type="button" class="voice-round end" aria-label={t('voice.end')} data-tip={t('voice.end')} data-tip-side="top"
        onClick={() => { reset(); dismiss(); }}>
        <Icon name="phone-off" size={15} />
      </button>
    </div> : <div class="voice-bar">
      <Icon name="audio-lines" size={15} class="voice-mark" />
      <span class="voice-who truncate">{name}</span>
      {expanded && <>
        <select class="select" aria-label={t('voice.provider')} value={provider.id}
          onChange={e => { select(e.currentTarget.value); choose(''); warn(''); }}>
          {offered.map(a => <option key={a.id} value={a.id}>{a.manifest!.name}</option>)}
        </select>
        <select class="select" aria-label={t('voice.saved')} value={voice} onChange={e => choose(e.currentTarget.value)}>
          <option value="">{t('voice.auto')}</option>
          {talk(provider)!.voices.map(v => <option key={v} value={v}>{v}</option>)}
        </select>
      </>}
      <button type="button" class="btn primary" onClick={() => start({ id: agent.id, name, voice: '' }, [])}>
        <Icon name="mic" size={14} />{t('voice.start')}
      </button>
      <button type="button" class="btn icon ghost voice-more" aria-expanded={expanded} aria-label={t('voice.settings')}
        data-tip={t('voice.settings')} data-tip-side="top" onClick={() => expand(!expanded)}>
        <Icon name={expanded ? 'chevron-left' : 'chevron-right'} size={15} />
      </button>
    </div>}
  </div>;
}

// The bar sits centred above the message box and the decisions waiting over it,
// or at the foot of a page without one. A bar with no call closes with its message box.
function usePlacement(box: RefObject<HTMLDivElement | null>, busy: boolean, dismiss: () => void) {
  const [, tick] = useState(0);
  useEffect(() => {
    const watch = () => tick(n => n + 1);
    anchorWatchers.add(watch);
    return () => { anchorWatchers.delete(watch); };
  }, []);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return undefined;
    const wrap = shownAnchor()?.closest<HTMLElement>('.composer-wrap');
    if (!wrap && !busy) {
      dismiss();
      return undefined;
    }
    const place = () => {
      if (!wrap) {
        el.style.left = '50%';
        el.style.bottom = 'calc(var(--space-4) + env(safe-area-inset-bottom))';
        return;
      }
      let top = wrap.getBoundingClientRect().top;
      for (let prev = wrap.previousElementSibling; prev instanceof HTMLElement; prev = prev.previousElementSibling) {
        if (getComputedStyle(prev).flexGrow !== '0') break;
        if (prev.getClientRects().length) top = Math.min(top, prev.getBoundingClientRect().top);
      }
      const r = wrap.getBoundingClientRect();
      el.style.left = (r.left + r.width / 2) + 'px';
      el.style.bottom = (window.innerHeight - top + 8) + 'px';
    };
    place();
    // The thread above shrinks when answers or decisions appear over the message box.
    const observer = new ResizeObserver(place);
    for (let el: Element | null = wrap ?? null; el; el = el.previousElementSibling) {
      observer.observe(el);
      if (el !== wrap && getComputedStyle(el).flexGrow !== '0') break;
    }
    window.addEventListener('resize', place);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', place);
    };
  });
}

// An inline, read-only slice keeps the speaker and the typed draft in place.
// Fetch the original from Studio even if the provider has only an excerpt.
function Evidence({ scope, source, close }: { scope: SessionScope; source: VoiceProposal; close: () => void }) {
  const [items, setItems] = useState<ThreadItem[]>();
  const target = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const cancel = new AbortController();
    const signal = AbortSignal.any([scope.signal, cancel.signal]);
    const before = BigInt(source.messageNumber) + 1n;
    void scope.clients.agents.listThreadItems({ agentId: source.agentId, before }, { signal, timeoutMs: 15000 }).then(page => {
      if (signal.aborted) return;
      const rows = page.items.filter(i => i.content.case === 'text').slice(-8);
      setItems(rows.at(-1)?.number === before - 1n ? rows : []);
    }, () => { if (!signal.aborted) setItems([]); });
    return () => cancel.abort();
  }, [scope, source]);
  useLayoutEffect(() => {
    target.current?.scrollIntoView({ block: 'center' });
    target.current?.focus({ preventScroll: true });
  }, [items]);
  return <div class="voice-note voice-proposal">
    <div class="row">
      <strong class="grow">{source.title}</strong>
      <button type="button" class="btn sm" onClick={close}>{t('voice.dismiss')}</button>
    </div>
    <div class="voice-evidence">
      {!items ? t('mission.lead_rows.loading_thread') : !items.length ? t('voice.missing') :
        items.map(row => <div key={String(row.number)} tabindex={-1}
          ref={String(row.number) === source.messageNumber ? target : undefined}>
          <strong>{row.kind === ThreadItemKind.USER ? t('voice.user') : source.title}</strong>
          <div>{row.content.case === 'text' && row.content.value}</div>
        </div>)}
    </div>
  </div>;
}
