import { ChatScope, ChatState, type Chat } from '@lgtm/api/chats';
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { agentWaitWord, agentStatus, routeForAgent, teamName, teamsOf } from '../data';
import { cx, href, Icon, swap, useMedia } from '../lib';
import { projectWorkers, workerStateWord } from '../server/agent-records';
import { createChat, useChats, type ChatParent, type ChatChoices } from '../server/chats';
import { captureSession, refreshAgents } from '../server/sync';
import { t } from '../texts';
import type { Agent, Project, Route, State } from '../types';
import { RealAgentThread } from './chat';
import { ChatHeader, RepositoryReadUp } from './chat-controls';
import '../css/scoped-chat.css';

// A chat's agent comes from WatchAgents. It stays out of the project workforce and the
// repository-agent lookup, even when it works in the same checkout as the lead.
function chatAgent(s: State, chat: Chat) {
  const agent = s.chatAgents?.get(chat.agentId);
  return agent?.chatId === chat.id ? agent : undefined;
}

export function chatStatus(s: State, chat: Chat): string {
  if (chat.state === ChatState.PROMOTING) return t('chats.promoting');
  if (chat.promotion) return t('chats.waiting');
  const agent = chatAgent(s, chat);
  if (agent?.state === 'failed') return workerStateWord(agent);
  if (chat.state === ChatState.CLOSED) return t('chats.closed');
  if (!agent) return '';
  return agentWaitWord(s, agent) ?? (agent.state === 'idle' ? '' : workerStateWord(agent));
}

export function ChatConversation({ s, chat, compact = false, focusId, hideComposer }: { s: State; chat: Chat; compact?: boolean; focusId?: string; hideComposer?: boolean }) {
  const scope = captureSession();
  const agent = chatAgent(s, chat);
  const [promoting, setPromoting] = useState(false);
  const chatLevel = chat.state !== ChatState.OPEN || chat.promotion || chat.skillsLevel || chat.pullReview || chat.architectureRepositoryId
    ? undefined : chat.scope === ChatScope.GLOBAL ? 'studio' : chat.scope === ChatScope.REPOSITORY ? 'repository' :
      chat.scope === ChatScope.PROJECT ? 'project' : undefined;
  return <section class={cx('chat-conversation', compact && 'compact')} aria-label={chat.title}>
    <ChatHeader key={chat.id} chat={chat} compact={compact} onPromoting={setPromoting} />
    {agent && scope
      ? <RealAgentThread key={agent.id} s={{ ...s, agents: [...s.agents, agent] }} agent={agent} scope={scope}
          focusId={focusId} hideComposer={hideComposer} chatLevel={chatLevel} readOnly={promoting || chat.state === ChatState.PROMOTING} />
      : <div class="empty" role="status">
        {t('mission.lead_rows.loading_thread')}
        {scope && <button type="button" class="btn" onClick={() => refreshAgents(scope)}>{t('action_runs.retry')}</button>}
      </div>}
  </section>;
}

// The creation reply and the agent snapshot can arrive in either order. Transfer focus
// once, to the composer for that agent only, without following later history switches.
export function useNewChatFocus(container: { current: HTMLElement | null }, selectedId: string | undefined) {
  const pending = useRef<Chat | undefined>(undefined);
  useLayoutEffect(() => {
    if (pending.current?.id !== selectedId) pending.current = undefined;
  }, [selectedId]);
  useLayoutEffect(() => {
    const root = container.current;
    if (!pending.current || !root) return;
    if (root.hidden) { pending.current = undefined; return; }
    const input = document.getElementById('composer-' + pending.current.agentId);
    if (!input || !root.contains(input)) return;
    pending.current = undefined;
    if (document.activeElement === document.body || document.activeElement === root) input.focus();
  });
  return (chat: Chat) => { pending.current = chat; };
}

export interface ChatOpening {
  starter?: boolean;
  initial: string;
  context: string;
  title: string;
  skillsLevel: string;
  pullReview?: string;
}

interface NewChatProps {
  opening?: ChatOpening;
  parent: ChatParent;
  choices?: ChatChoices;
  disabled?: boolean;
  onPending?: (pending: boolean) => void;
  onCreated: (chat: Chat) => void;
}

// Before the first message there is no agent to bind the regular composer to.
export function NewChat({ parent, choices, disabled, onPending, onCreated, opening }: NewChatProps) {
  const [text, setText] = useState(opening?.initial ?? '');
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  const input = useRef<HTMLTextAreaElement>(null);
  const mounted = useRef(true);
  useEffect(() => () => { mounted.current = false; }, []);
  const message = opening ? text + '\n\n' + opening.context : text;
  // The first turn also includes the server's read-only Skills introduction.
  const tooLong = new TextEncoder().encode(message).length > (opening ? 31744 : 32768);
  const ready = !disabled && !pending && !tooLong && !!text.trim() && (!opening || !!opening.context);
  async function send() {
    if (!ready) return;
    setPending(true);
    onPending?.(true);
    setFailed(false);
    const chat = await createChat(parent, message, opening
      ? { ...choices, starter: opening.starter, title: opening.title, skillsLevel: opening.skillsLevel, pullReview: opening.pullReview ?? '' } : choices);
    if (!mounted.current) return;
    setPending(false);
    onPending?.(false);
    if (chat) {
      setText('');
      onCreated(chat);
    } else {
      setFailed(true);
      input.current?.focus();
    }
  }
  return <form class="composer-wrap chat-opening" aria-busy={pending} onSubmit={(event) => { event.preventDefault(); void send(); }}>
    {tooLong && <p role="alert">{t(opening?.skillsLevel ? 'chats.skills.too_long' : 'chats.too_long')}</p>}
    {failed && <p role="alert">{t('chats.failed')}</p>}
    <div class="composer">
      <textarea ref={input} rows={3} readOnly={pending} aria-label={t('ui.composer.message')} placeholder={t('ui.composer.message')}
        value={text} onInput={(event) => { setText(event.currentTarget.value); setFailed(false); }}
        onKeyDown={(event) => {
          if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); void send(); }
        }} />
      <div class="tools-row">
        {pending && <span role="status">{t('chats.starting')}</span>}
        <button type="submit" class="send" aria-label={t('ui.composer.send')} disabled={!ready}><Icon name="arrow-up" size={15} /></button>
      </div>
    </div>
  </form>;
}

function ProjectTeams({ s, project }: { s: State; project: Project }) {
  const workers = projectWorkers(s, project);
  const teams = teamsOf(s, project.id);
  const groups = teams.map((team) => ({
    id: team.id, label: teamName(team), agents: workers.filter((a) => a.team === team.id),
  }));
  const others = workers.filter((a) => !teams.some((team) => a.team === team.id));
  if (others.length) groups.push({ id: '', label: t('chats.others'), agents: others });
  return <>{groups.map(({ id, label, agents }) => <details key={id}>
    <summary><Icon name="users" size={14} />{label}</summary>
    {id && <a href={href(`/p/${project.id}/team/${id}`)}>{t('board.team.agents_of_the_team')}</a>}
    {agents.map((agent) => <a key={agent.id} href={href(routeForAgent(s, agent))}>
      <span>{agent.name}</span><small>{agentWaitWord(s, agent) ?? workerStateWord(agent)}</small>
    </a>)}
  </details>)}</>;
}

interface ChatsPageProps {
  s: State;
  lead: Agent;
  parent: ChatParent;
  project?: Project;
  route: Route;
}

export function ChatsPage({ s, parent, lead, project, route }: ChatsPageProps) {
  const { chats, loading, error, refresh } = useChats(parent);
  const scope = captureSession();
  const base = project ? '/p/' + project.id + '/chats' : '/r/' + parent.repositoryId + '/chats';
  const selected = route.parts[3];
  const chat = chats.find((row) => row.id === selected);
  const narrow = useMedia('(max-width: 760px)');
  const [list, setList] = useState(false);
  const earlier = chats.filter((row) => row.state === ChatState.CLOSED);
  const leadTitle = project ? t('app.project_tree.project_lead') : t('app.project_tree.repository_agent');
  const leadStatus = agentStatus(s, lead);
  const showRow = (row: Chat) => <a key={row.id} href={href(base + '/' + encodeURIComponent(row.id))}
    aria-current={row === chat ? 'page' : undefined}>
    <Icon name="message-square" size={14} /><span>{row.title}</span>
    <small class={row.promotion ? 'warn-text' : ''}>{chatStatus(s, row)}</small>
  </a>;
  const toggle = useRef<HTMLButtonElement>(null);
  const pane = useRef<HTMLDivElement>(null);
  const focusCreated = useNewChatFocus(pane, selected);
  useEffect(() => { setList(false); }, [route.path]);
  return <div class="scoped-chats" onKeyDown={(event) => {
    if (event.key === 'Escape' && list) { setList(false); toggle.current?.focus(); }
  }}>
    {narrow && <div class="row chat-switch">
      <button type="button" class="btn" ref={toggle} aria-expanded={list} onClick={() => setList(!list)}>
        <Icon name="messages-square" size={14} />{t('chats.switch')}<Icon name="chevron-down" size={14} />
      </button>
      {!list && selected !== 'new' && <a class="btn ghost" href={href(base + '/new')}><Icon name="plus" size={14} />{t('chats.new')}</a>}
    </div>}
    {(!narrow || list) && <nav class="chat-list" aria-label={t('chats.tab')} onClick={(event) => {
      if (narrow && (event.target as Element).closest('a')) { setList(false); toggle.current?.focus(); }
    }}>
      <a href={href(base)} aria-current={!selected ? 'page' : undefined}>
        <Icon name={project ? 'flag' : 'network'} size={14} /><span>{leadTitle}</span>
        {leadStatus.tone && <small>{leadStatus.word}</small>}
      </a>
      <a href={href(base + '/new')} class="start-chat" aria-current={selected === 'new' ? 'page' : undefined}>
        <Icon name="plus" size={14} />{t('chats.new')}
      </a>
      {loading && !chats.length && <p role="status">{t('app.app.loading')}</p>}
      {error && <p role="alert">{error} <button type="button" class="link" onClick={refresh}>{t('action_runs.retry')}</button></p>}
      {chats.filter((row) => row.state !== ChatState.CLOSED).map(showRow)}
      {earlier.length > 0 && <details open={chat?.state === ChatState.CLOSED}>
        <summary><Icon name="history" size={14} />{t('chats.earlier')} ({earlier.length})</summary>
        {earlier.map(showRow)}
      </details>}
      {project ? <ProjectTeams s={s} project={project} /> : <RepositoryReadUp repositoryId={parent.repositoryId!} />}
    </nav>}
    <div ref={pane} class="chat-pane" hidden={narrow && list}>
      {!selected ? scope && <RealAgentThread key={lead.id} s={s} scope={scope} agent={lead} />
        : selected === 'new' ? <div class="chat-start">
          <h2>{t('chats.new')}</h2>
          <p>{project ? t('chats.project_hint') : t('chats.repo_hint')}</p>
          <NewChat parent={parent} onCreated={(created) => {
            focusCreated(created);
            swap(base + '/' + encodeURIComponent(created.id));
          }} />
        </div>
        : chat ? <ChatConversation key={chat.id} s={s} chat={chat} />
        : <div class="empty" role="status">
          {error || (loading ? t('app.app.loading') : t('chats.not_found'))}
          <button type="button" class="btn" onClick={refresh}>{t('action_runs.retry')}</button>
        </div>}
    </div>
  </div>;
}
