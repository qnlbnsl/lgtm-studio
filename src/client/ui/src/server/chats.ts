import type { MessageInitShape } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError, type CallOptions } from '@connectrpc/connect';
import type { Agent } from '@lgtm/api/agents';
import {
  ChatScope, ChatService, type AnswerPromotionResponse, type Chat, type ChatPromotion, type CreateChatRequestSchema,
} from '@lgtm/api/chats';
import { useLayoutEffect, useMemo, useReducer } from 'preact/hooks';
import { toast } from '../actions';
import { store } from '../lib';
import { actionOptions, requestKey, withinReplayWindow } from './agent-actions';
import { agentActionFailure, agentActionUnresolved } from './agent-copy';
import { currentLead, projectReady, repositoryAgentOf, retainedAgent } from './agent-records';
import { offers } from './api';
import { captureSession, expireSession, observeWatchUpdates, reason, refreshAgents, type SessionScope } from './sync';

export type ChatParent = { scope: ChatScope; repositoryId?: string; projectId?: string; includeRepositoryChats?: boolean };
export type ChatChoices = Pick<MessageInitShape<typeof CreateChatRequestSchema>, 'runnerId' | 'harness' | 'signInId' | 'modelId' | 'effortId' | 'skillsLevel' | 'pullReview' | 'title' | 'starter' | 'studioWorkspace'>;
export const chatsOffered = () => offers(ChatService.typeName);

// A Chat is also a ChatParent. Send only the identifier that belongs to the requested scope.
function target({ scope, repositoryId, projectId, includeRepositoryChats }: ChatParent): ChatParent {
  if (scope === ChatScope.REPOSITORY) return { scope, repositoryId };
  if (scope === ChatScope.PROJECT) return { scope, projectId };
  return includeRepositoryChats ? { scope, includeRepositoryChats } : { scope };
}
const listKey = (parent: ChatParent) => JSON.stringify(target(parent));

interface Query<T> {
  value?: T;
  error: string;
  readers: Set<() => void>;
  refresh(): void;
  recheck(): Promise<T | undefined>;
  invalidate(): void;
  replace(value: T): void;
  close(): void;
}

interface Intent { key: string; firstWall: number; firstElapsed: number; pending: boolean }
interface Records {
  session: SessionScope;
  supportsSkills?: boolean;
  lists: Map<string, Query<Chat[]>>;
  summaries: Map<string, Query<string>>;
  intents: Map<string, Intent>;
  promotions: Map<string, string>;
}

const sessions = new WeakMap<SessionScope, Records>();
function currentRecords(): Records | undefined {
  const session = captureSession();
  if (!session || !chatsOffered() || store.state.session.status !== 'in') return;
  const current = sessions.get(session);
  if (current) return current;
  const records: Records = {
    session, lists: new Map(), summaries: new Map(), intents: new Map(), promotions: new Map(),
  };
  sessions.set(session, records);
  const release = observeWatchUpdates(session, () => {
    for (const [project, lead] of records.promotions) {
      if (projectReady(project, lead)) records.promotions.delete(project);
    }
  });
  session.signal.addEventListener('abort', () => {
    release();
    for (const query of records.lists.values()) query.close();
    for (const query of records.summaries.values()) query.close();
    sessions.delete(session);
  }, { once: true });
  return records;
}

/** The two watch frames can arrive in either order, including after the answer to the owner. */
export function promotionAwaitingJoin(projectId: string): boolean {
  const session = captureSession();
  return !!session && !!sessions.get(session)?.promotions.has(projectId);
}

// Only working repository chats can write a read-up or propose a promotion. The
// watch can know about the chat before the list arrives, or vice versa.
function repositoryWorking(records: Records, repositoryId: string | undefined) {
  if (!repositoryId) return false;
  const { chatAgents } = store.state;
  const project = repositoryAgentOf(store.state, repositoryId)?.project;
  if (project) {
    for (const agent of chatAgents?.values() ?? []) {
      if (agent.project === project && agent.state === 'working') return true;
    }
  }
  const list = records.lists.get(listKey({ scope: ChatScope.REPOSITORY, repositoryId }));
  return list?.value?.some((chat) => chatAgents?.get(chat.agentId)?.state === 'working');
}

// ListChats and GetReadUp have no streams. Share one read and one poll timer per visible parent.
// A write supersedes any older read, even if its response has already reached the browser.
function openQuery<T>(
  records: Records, repositoryId: string | undefined,
  read: (options: CallOptions) => Promise<T>, onClose?: () => void,
): Query<T> {
  const { session } = records;
  let request: AbortController | undefined;
  let timer: ReturnType<typeof setTimeout>;
  let dirty = false;
  const notify = () => query.readers.forEach((render) => render());
  const query: Query<T> = {
    error: '', readers: new Set(),
    refresh() { void load(); },
    recheck() {
      request?.abort();
      request = undefined;
      return load();
    },
    invalidate() {
      if (dirty) return;
      dirty = true;
      if (!request) schedule();
    },
    replace(value) {
      query.value = value;
      query.error = '';
      notify();
      void query.recheck();
    },
    close() {
      onClose?.();
      query.readers.clear();
      request?.abort();
      clearTimeout(timer);
    },
  };
  function schedule() {
    clearTimeout(timer);
    // Tool writes need not produce any watch event. Poll on a fixed cadence
    // during a turn, independent of the number or timing of output revisions.
    const delay = dirty ? 350 : repositoryWorking(records, repositoryId) ? 2500 : 15_000;
    timer = setTimeout(query.refresh, delay);
  }
  async function load() {
    if (!session.isCurrent() || request || !query.readers.size) return;
    clearTimeout(timer);
    dirty = false;
    request = new AbortController();
    const signal = AbortSignal.any([session.signal, request.signal]);
    let next: T | undefined;
    try {
      next = await read({ signal, timeoutMs: 15_000 });
      if (signal.aborted) return;
      query.value = next;
      query.error = '';
    } catch (error) {
      if (signal.aborted || expireSession(session, error)) return;
      query.error = reason(error);
    }
    request = undefined;
    notify();
    schedule();
    return next;
  }
  return query;
}

function useQuery<T>(queries: Map<string, Query<T>> | undefined, key: string, open: () => Query<T>) {
  const [, render] = useReducer((n: number, _: void) => n + 1, 0);
  useLayoutEffect(() => {
    if (!queries || !key) return;
    const query = queries.get(key) ?? open();
    queries.set(key, query);
    query.readers.add(render);
    if (query.readers.size === 1) query.refresh();
    return () => {
      query.readers.delete(render);
      if (!query.readers.size) {
        query.close();
        queries.delete(key);
      }
    };
  }, [queries, key]);
  const query = queries?.get(key);
  const loading = !!queries && !!key && query?.value === undefined && !query?.error;
  return { value: query?.value, loading, error: query?.error ?? '', refresh: () => queries?.get(key)?.refresh() };
}

function sameChatState(a: Agent | undefined, b: Agent | undefined) {
  return a === b || (!!a && !!b && a.chatId === b.chatId && a.projectId === b.projectId &&
    a.state === b.state && a.failure?.reason === b.failure?.reason && a.failure?.beforeStart === b.failure?.beforeStart);
}

function openList(records: Records, parent: ChatParent) {
  const { session } = records;
  function snapshot(chats: Chat[]) {
    const ids = new Set(chats.map((chat) => chat.agentId));
    const canonical = parent.repositoryId && repositoryAgentOf(store.state, parent.repositoryId);
    if (canonical) ids.add(canonical.id);
    // A chat created in another window can reach WatchAgents before the next ListChats.
    const project = parent.scope === ChatScope.GLOBAL ? '' : parent.projectId ?? (canonical && canonical.project);
    for (const agent of store.state.chatAgents?.values() ?? []) {
      if (agent.project === project || parent.includeRepositoryChats) ids.add(agent.id);
    }
    return new Map([...ids].map((id) => [id, currentLead(session, id)]));
  }
  let agents = store.state.agents;
  let seen = snapshot([]);
  const query = openQuery(records, parent.repositoryId, async (options) => {
    const { chats, supportsSkills } = await session.clients.chats.listChats(parent, options);
    if (!options.signal?.aborted) {
      if (parent.scope === ChatScope.GLOBAL) records.supportsSkills = supportsSkills;
      seen = snapshot(chats);
    }
    return chats;
  }, () => release());
  const release = observeWatchUpdates(session, () => {
    if (agents === store.state.agents) return;
    agents = store.state.agents;
    const next = snapshot(query.value ?? []);
    // A fresh watch can have identical agents even though chat data changed in the gap.
    if (seen.size !== next.size || [...next].some(([id, current]) => {
      const previous = seen.get(id);
      return !seen.has(id) || current?.attempt !== previous?.attempt || !sameChatState(current?.agent, previous?.agent);
    })) {
      query.invalidate();
      if (parent.repositoryId) records.summaries.get(parent.repositoryId)?.invalidate();
    }
    seen = next;
  });
  return query;
}

// ListChats includes the latest stored item time. While a reply streams, the agent
// watch also supplies output times. Keep history current between polls without
// fetching either the list or the read-up for each thread revision.
function recentChats(session: SessionScope, chats: Chat[]) {
  const updated = (chat: Chat) => chat.updatedAt ? timestampMs(chat.updatedAt) : 0;
  let changed = false;
  const rows = chats.map((chat) => {
    const agent = retainedAgent(session, chat.agentId)?.agent;
    if (!agent || agent.chatId !== chat.id) return chat;
    const latest = agent.startedAt && (!agent.lastOutputAt || timestampMs(agent.startedAt) > timestampMs(agent.lastOutputAt))
      ? agent.startedAt : agent.lastOutputAt;
    if (!latest || timestampMs(latest) <= updated(chat)) return chat;
    changed = true;
    return { ...chat, updatedAt: latest };
  });
  return changed ? rows.sort((a, b) => updated(b) - updated(a)) : chats;
}

export function useChats(parent: ChatParent) {
  const records = currentRecords();
  const { value, ...status } = useQuery(records?.lists, listKey(parent), () => openList(records!, target(parent)));
  const chats = useMemo(() => records && value ? recentChats(records.session, value) : [],
    [records, value, store.state.chatAgents]);
  return { chats, supportsSkills: records?.supportsSkills, ...status };
}

export function useReadUp(repositoryId: string) {
  const records = currentRecords();
  const { value, ...status } = useQuery(records?.summaries, repositoryId, () =>
    openQuery(records!, repositoryId, async (options) => (await records!.session.clients.chats.getReadUp({ repositoryId }, options)).text));
  return { text: value ?? '', ...status };
}

// Keep an unresolved write's key for an identical retry, including after the dialog is reopened.
// A different body or a definitive answer starts another intent.
async function write<T>(
  procedure: string, body: object,
  call: (client: SessionScope['clients']['chats'], options: CallOptions) => Promise<T>,
  apply: (records: Records, reply: T) => void,
): Promise<T | undefined> {
  const records = currentRecords();
  if (!records) return;
  const { session, intents } = records;
  const id = JSON.stringify([procedure, body]);
  let intent = intents.get(id);
  if (intent?.pending) return;
  if (!intent || !withinReplayWindow(intent)) {
    intent = { key: requestKey(), firstWall: Date.now(), firstElapsed: performance.now(), pending: false };
    intents.set(id, intent);
  }
  intent.pending = true;
  let reply: T;
  try {
    // Promotion can spend 130 seconds on the machine. Allow another 20 for transport and commit.
    const timeoutMs = procedure === 'AnswerPromotion' ? 150_000 : 30_000;
    reply = await call(session.clients.chats, { ...actionOptions(session, intent.key, session.signal), timeoutMs });
  } catch (error) {
    if (!session.isCurrent() || expireSession(session, error)) return;
    intent.pending = false;
    const code = ConnectError.from(error).code;
    const unresolved = agentActionUnresolved(error) || [Code.Canceled, Code.Unknown, Code.Internal, Code.DataLoss].includes(code);
    if (!unresolved) intents.delete(id);
    toast(unresolved ? agentActionFailure(error) : reason(error), 'error');
    return;
  }
  if (!session.isCurrent()) return;
  intents.delete(id);
  apply(records, reply);
  return reply;
}

function changeChat(records: Records, chat: Chat, change: (current: Chat) => Chat | undefined) {
  records.lists.get(listKey({ scope: ChatScope.GLOBAL, includeRepositoryChats: true }))?.invalidate();
  const list = records.lists.get(listKey(chat));
  if (list?.value) list.replace(list.value.flatMap((item) => item.id === chat.id ? change(item) ?? [] : item));
  else list?.invalidate();
}

export async function createChat(parent: ChatParent, text: string, choices?: ChatChoices): Promise<Chat | undefined> {
  const body = { ...target(parent), text, ...((parent.scope === ChatScope.GLOBAL || choices?.studioWorkspace) && choices) };
  const reply = await write('CreateChat', body, (client, options) => client.createChat(body, options), (records, { chat }) => {
    if (!chat) return;
    records.lists.get(listKey({ scope: ChatScope.GLOBAL, includeRepositoryChats: true }))?.invalidate();
    const list = records.lists.get(listKey(parent));
    list?.replace([chat, ...(list.value ?? []).filter((item) => item.id !== chat.id)]);
    if (!retainedAgent(records.session, chat.agentId)?.agent) refreshAgents(records.session);
  });
  return reply?.chat;
}

export async function renameChat(chat: Chat, title: string): Promise<boolean> {
  const body = { chatId: chat.id, title };
  const reply = await write('RenameChat', body, (client, options) => client.renameChat(body, options),
    (records, reply) => changeChat(records, chat, (current) => ({ ...current, title: reply.chat?.title ?? title })));
  return !!reply;
}

export async function setReadUp(repositoryId: string, text: string, expected: string): Promise<boolean> {
  const records = currentRecords();
  const summary = records?.summaries.get(repositoryId);
  if (!records || !summary) return false;
  // SetReadUp has no revision condition. Check again at submission and let
  // the editor show its warning before the owner chooses to overwrite a change.
  const latest = await summary.recheck();
  if (!records.session.isCurrent() || records.summaries.get(repositoryId) !== summary) return false;
  if (latest === undefined) {
    if (summary.error) toast(summary.error, 'error');
    return false;
  }
  if (latest === text) return true;
  if (latest !== expected) return false;
  const body = { repositoryId, text };
  return !!await write('SetReadUp', body, (client, options) => client.setReadUp(body, options),
    (records) => records.summaries.get(repositoryId)?.replace(text));
}

export async function proposePromotion(chat: Chat, goal: string): Promise<ChatPromotion | undefined> {
  const body = { chatId: chat.id, goal };
  const reply = await write('ProposePromotion', body, (client, options) => client.proposePromotion(body, options),
    (records, { promotion }) => changeChat(records, chat, (current) => ({ ...current, promotion })));
  return reply?.promotion;
}

export function answerPromotion(chat: Chat, promotionId: string, accept: boolean, goal: string): Promise<AnswerPromotionResponse | undefined> {
  const body = { chatId: chat.id, promotionId, accept, goal };
  return write('AnswerPromotion', body, (client, options) => client.answerPromotion(body, options), (records, { projectId, agentId }) => {
    if (projectId && agentId && !projectReady(projectId, agentId)) {
      records.promotions.set(projectId, agentId);
      if (retainedAgent(records.session, agentId)?.agent?.projectId !== projectId) refreshAgents(records.session);
    }
    changeChat(records, chat, (current) => projectId ? undefined : { ...current, promotion: undefined });
  });
}
