import { createContext, type ComponentChildren } from 'preact';
import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import type { VoiceProposal, VoiceOutput } from '@lgtm/api/voice_call';
import { ThreadItemKind, type ThreadItem } from '@lgtm/api/agents';
import { watchAddons, type Addon } from '../server/addons';
import { actionOptions, requestKey } from '../server/agent-actions';
import { VoiceCall } from '../server/lead-voice';
import type { SessionScope } from '../server/sync';
import type { Agent, State } from '../types';
import { Icon } from '../lib';
import { t } from '../texts';
import '../css/lead-voice.css';

function talk(addon: Addon) {
  return addon.manifest?.provides?.composer.find(c => c.does === 'talk' && c.speaks);
}

type Speaker = { id: string; name: string; voice: string };
type Props = {
  scope: SessionScope; agent: Agent; s: State; level: 'studio' | 'repository' | 'project'; viewport: { current: HTMLDivElement | null };
};
type Target = Omit<Props, 's'>;
const OpenVoice = createContext<((target: Target) => void) | undefined>(undefined);
// A lost voice connection must not turn a retry into a second instruction.
// Keep only unresolved keys for the lifetime of the signed-in page.
const unresolved = new WeakMap<AbortSignal, Map<string, string>>();

function providers() {
  return watchAddons()?.addons.filter(a => a.shipped && a.manifest?.kind === 'voice' &&
    talk(a) && a.installed?.effective === 'on') ?? [];
}

// The signed-in page owns one call. Navigating to another chat must neither
// close the microphone nor change which lead receives a spoken question.
export function VoiceHost({ s, children }: { s: State; children?: ComponentChildren }) {
  const [target, open] = useState<Target>();
  const offered = target ? providers() : [];
  useLayoutEffect(() => {
    if (target && !offered.length) open(undefined);
  }, [target, offered.length]);
  return <OpenVoice.Provider value={target ? undefined : open}>
    {children}
    {target && !!offered.length && <Controls {...target} s={s} offered={offered} dismiss={() => open(undefined)} />}
  </OpenVoice.Provider>;
}

export function VoicePanel({ scope, agent, level, viewport }: Target) {
  const open = useContext(OpenVoice);
  if (!open || !providers().length) return null;
  return <div class="lead-voice">
    <button type="button" class="btn sm" onClick={() => open({ scope, agent, level, viewport })}>
      <svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
        <path d="M2 7v2M5 4v8M8 2v12M11 5v6M14 7v2" />
      </svg>{t('voice.title')}
    </button>
  </div>;
}

function Controls({ scope, agent, s, level, viewport, offered, dismiss }: Props & { offered: Addon[]; dismiss: () => void }) {
  const [compact, fold] = useState(false);
  const [selected, select] = useState(offered[0]!.id);
  const provider = offered.find(a => a.id === selected) ?? offered[0]!;
  const [voice, choose] = useState('');
  const [connecting, pending] = useState(false);
  const [error, warn] = useState('');
  const [muted, mute] = useState(false);
  const [speaker, speak] = useState<Speaker>();
  const [caption, say] = useState('');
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
  const busy = connecting || !!speaker;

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
    say('');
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
      show(undefined);
      pending(false);
      say('');
    } else if (event.case === 'caption') {
      say(event.value.text);
    } else if (event.case === 'proposal') {
      const p = event.value;
      if (seen.current.has(p.proposalId) || !p.proposalId) return;
      seen.current.add(p.proposalId);
      if (p.kind === 'end_call') {
        reset();
        dismiss();
        return;
      }
      if (p.kind === 'ask_lead' || p.kind === 'dispatch_work') {
        const current = call.current;
        if (!current?.live || !currentSpeaker.current || !p.agentId ||
            (p.kind === 'ask_lead' && currentSpeaker.current.id !== p.agentId) ||
            next.current || !scope.isCurrent() || !p.text.trim() || delivering.current) {
          current?.receipt(p.proposalId, false);
          return;
        }
        void deliver(p, current);
        return;
      }
      fold(false);
      setQueue(q => p.kind.startsWith('switch_') ? [p, ...q] : [...q, p]);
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
      if (current === call.current) {
        current.receipt(p.proposalId, true, p.kind === 'ask_lead' ? result.item : undefined);
        finish(p);
      }
    } catch {
      if (current === call.current) {
        if (p.kind !== 'send_instruction') current.receipt(p.proposalId, false);
        warn(t('voice.check_delivery'));
      }
    } finally {
      if (current === call.current) {
        delivering.current = false;
        send(false);
      }
    }
  }

  async function approve(p: VoiceProposal) {
    const current = call.current;
    if (!current?.live || delivering.current || !scope.isCurrent() || next.current || !speaker) return;
    warn('');
    if (p.kind === 'send_instruction' && p.agentId && p.text.trim()) {
      await deliver(p, current);
    } else if (p.kind === 'share_messages') {
      current.receipt(p.proposalId, true);
      finish(p);
    } else if (p.kind === 'handoff' && p.agentId && p.agentId !== speaker.id) {
      start({ id: p.agentId, name: p.title, voice: '' }, [...previous, speaker]);
    } else if (p.kind === 'return_to_lead' && previous.length) {
      start(previous[previous.length - 1]!, previous.slice(0, -1));
    } else if (p.kind === 'show_message' && /^\d+$/.test(p.messageNumber)) {
      const msg = p.agentId === agent.id && viewport.current?.querySelector<HTMLElement>('[data-message-item="' + p.messageNumber + '"]');
      if (msg && msg.isConnected && !msg.closest('[hidden]') && msg.getClientRects().length) {
        msg.scrollIntoView({ block: 'center' });
        msg.focus({ preventScroll: true });
        msg.classList.add('mc-flash');
        msg.addEventListener('animationend', () => msg.classList.remove('mc-flash'), { once: true });
        finish(p);
      } else {
        show(p);
        finish(p);
      }
    }
  }

  useLayoutEffect(() => {
    if (!proposal || !speaker || sending || connecting) return;
    if (proposal.kind === 'show_message') {
      void approve(proposal);
    } else if (proposal.kind === 'switch_handoff' || proposal.kind === 'switch_return_to_lead') {
      finish(proposal);
      void approve({ ...proposal, kind: proposal.kind.slice('switch_'.length) });
    }
  }, [proposal, speaker, sending, connecting]);

  const target = proposal && (s.chatAgents?.get(proposal.agentId) ?? s.agents.find(a => a.id === proposal.agentId));
  const button = proposal?.kind === 'send_instruction' && proposal.agentId && proposal.text.trim() ? t('voice.send')
    : proposal?.kind === 'share_messages' ? t('voice.share')
    : proposal?.kind === 'show_message' ? t('voice.show')
    : proposal?.kind === 'handoff' && proposal.agentId !== speaker?.id ? t('voice.switch')
    : proposal?.kind === 'return_to_lead' && previous.length ? t('voice.back') : '';
  const label = level === 'repository' ? t('voice.repository') : level === 'project' ? t('voice.project') : t('voice.studio');
  return <div class="lead-voice voice-dock">
    <section aria-label={t('voice.title')}>
      <div class="row">
        <strong class="grow truncate">{speaker ? speaker.name + ' · ' + speaker.voice : label + ' · ' + agent.name}</strong>
        {speaker && <button type="button" class="btn sm" aria-expanded={!compact} onClick={() => fold(!compact)}>
          {compact ? t('voice.expand') : t('voice.collapse')}
        </button>}
        {speaker && <button type="button" class="btn sm" aria-pressed={muted} onClick={() => {
          call.current?.mute(!muted); mute(!muted);
        }}>{muted ? t('voice.unmute') : t('voice.mute')}</button>}
        <button type="button" class="btn sm" onClick={() => { reset(); dismiss(); }}>{busy ? t('voice.end') : t('voice.cancel')}</button>
      </div>
      {busy ? <>
        <div class="row">
          <span class="grow" role="status">{connecting ? t('voice.connect') : muted ? t('voice.muted') : t('voice.listening')} · {provider.manifest!.name}</span>
          {!!previous.length && <button type="button" class="link" disabled={connecting || sending}
            onClick={() => start(previous[previous.length - 1]!, previous.slice(0, -1))}>{t('voice.back')}</button>}
        </div>
        {!compact && caption && <div class="voice-caption">{caption}</div>}
        {!compact && evidence && <Evidence key={evidence.proposalId} scope={scope} source={evidence} close={() => show(undefined)} />}
        {proposal && !connecting && <div class="voice-proposal">
          <strong>{proposal.kind === 'return_to_lead' ? previous.at(-1)?.name : proposal.title || target?.name || proposal.agentId}</strong>
          {proposal.kind === 'share_messages' && <div>{t('voice.share_details', { vendor: provider.manifest!.name })}</div>}
          <div class="voice-details">{proposal.text}</div>
          <div class="row">
            {button && <button class="btn sm primary" type="button" disabled={sending} onClick={() => void approve(proposal)}>{button}</button>}
            <button class="btn sm" type="button" disabled={sending} onClick={() => {
              call.current?.receipt(proposal.proposalId, false); finish(proposal);
            }}>{t('voice.dismiss')}</button>
          </div>
        </div>}
      </> : <>
        <div class="row">
          <select aria-label={t('voice.provider')} value={provider.id} onChange={e => { select(e.currentTarget.value); choose(''); warn(''); }}>
            {offered.map(a => <option key={a.id} value={a.id}>{a.manifest!.name}</option>)}
          </select>
          <select aria-label={t('voice.saved')} value={voice} onChange={e => choose(e.currentTarget.value)}>
            <option value="">{t('voice.auto')}</option>
            {talk(provider)!.voices.map(v => <option key={v} value={v}>{v}</option>)}
          </select>
        </div>
        <div>{t('voice.disclosure', { vendor: provider.manifest!.key?.vendor ?? provider.manifest!.name })}</div>
        {!!voice && <div>{t('voice.save')}</div>}
        <button class="btn sm primary" type="button" onClick={() => start({ id: agent.id, name: label + ' · ' + agent.name, voice: '' }, [])}>{t('voice.start')}</button>
      </>}
      {error && <div role="alert">
        <span>{error}</span>
        <button type="button" class="icon-btn sm" aria-label={t('voice.dismiss_error')} onClick={() => warn('')}>
          <Icon name="x" size={14} />
        </button>
      </div>}
    </section>
  </div>;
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
  return <div class="voice-proposal">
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
