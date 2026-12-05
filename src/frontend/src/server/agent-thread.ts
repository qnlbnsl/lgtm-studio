import { equals } from '@bufbuild/protobuf';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentSchema, ThreadItemKind, type Agent, type GetToolOutputResponse, type ThreadItem } from '@lgtm/api/agents';
import { notify } from '../lib';
import type { ThreadItem as DisplayThreadItem } from '../types';
import { currentLead, type WatchDelivery } from './agent-records';
import { captureSession, expireSession, followWatch, observeWatchUpdates, refreshAgents, type SessionScope, type WatchFeed } from './sync';
import { t } from '../texts';

/**
 * The card of a request in a thread from the server, as the item that the thread of the screens draws. The item
 * holds only its place; the card reads the request from `s.requests`, which the request watch fills. Any other
 * item is undefined.
 */
export function requestThreadItem(item: ThreadItem): DisplayThreadItem | undefined {
  if (item.kind !== ThreadItemKind.REQUEST || !item.requestId) return undefined;
  return { id: String(item.number), type: 'request', ts: item.beganAt ? timestampMs(item.beganAt) : 0, requestId: item.requestId };
}

/** A task, statement or checkout file that a message names. */
export type MessageReferenceView =
  | { kind: 'task'; taskId: string }
  | { kind: 'statement'; number: number }
  | { kind: 'file'; checkoutAgentId: string; path: string };

/** Reads the message references in the order the server sent them. */
export function messageReferences(item: ThreadItem): MessageReferenceView[] {
  return item.references.flatMap(({ target }): MessageReferenceView[] => {
    if (target.case === 'taskId' && target.value) return [{ kind: 'task', taskId: target.value }];
    if (target.case === 'statementNumber' && target.value > 0) return [{ kind: 'statement', number: target.value }];
    if (target.case === 'file' && target.value.checkoutAgentId && target.value.path) {
      return [{ kind: 'file', checkoutAgentId: target.value.checkoutAgentId, path: target.value.path }];
    }
    return [];
  });
}

/** Checks the saved pointer through the same file read that the Files page uses. */
export async function resolvesMessageFile(agentId: string, path: string, signal: AbortSignal): Promise<boolean> {
  const scope = captureSession();
  if (!scope || signal.aborted) return false;
  try {
    const reply = await scope.clients.files.readFile({ checkout: { place: { case: 'agentId', value: agentId } }, path },
      { signal: AbortSignal.any([scope.signal, signal]) });
    return !!reply.details && scope.isCurrent() && !signal.aborted;
  } catch (error) {
    if (!signal.aborted) expireSession(scope, error);
    return false;
  }
}

export interface LeadThreadView {
  items: readonly ThreadItem[];
  revision: bigint;
  hasOlderItems: boolean;
  olderFailed: boolean;
  eligibleAgent: Agent | undefined;
  ready: boolean;
  /** The watch attempt whose snapshot the items come from. A new snapshot replaces it. */
  attempt: object | undefined;
}

const emptyView: LeadThreadView = {
  items: [], revision: 0n, hasOlderItems: false, olderFailed: false, eligibleAgent: undefined, ready: false, attempt: undefined,
};

export interface LeadThread {
  read(): LeadThreadView;
  readonly historySignal: AbortSignal;
  loadOlder(beforePrepend: () => void): Promise<void>;
  getToolOutput(item: bigint, signal: AbortSignal): Promise<GetToolOutputResponse>;
  close(): void;
}

// The open threads by agent. A view that shows an agent's state, such as the sidebar, reads the state of the open
// thread, so it waits for the same thread evidence as the column. It opens no watch of its own.
const openThreads = new Map<string, Set<() => LeadThreadView>>();

/** The view of an open thread of the agent, or undefined while no column shows that thread. */
export function openThreadView(agentId: string): LeadThreadView | undefined {
  const reads = openThreads.get(agentId);
  if (!reads) return undefined;
  for (const read of reads) return read();
  return undefined;
}

export function followLeadThread(scope: SessionScope, agentId: string, deliver?: WatchDelivery): LeadThread {
  const feed: WatchFeed = { controller: new AbortController() };
  const lifetime = AbortSignal.any([scope.signal, feed.controller.signal]);
  const isOpen = () => scope.isCurrent() && !lifetime.aborted;
  let history = new AbortController();
  let paging: AbortSignal | undefined;
  let view = emptyView;
  let snapshotAttempt: WatchFeed['attempt'];
  let windowAgentAttempt: object | undefined;
  let retiredAgentAttempt: object | undefined;
  let agentEvidence: { attempt: object; agent: Agent } | undefined;
  let awaitingThreadReplacement = false;
  // The oldest item of the last window when it omitted older items. The server also sends saves of older items;
  // the thread takes only their revision, so a page loaded later stays as it was read.
  let windowFirst: bigint | undefined;

  function present(eligibleAgent: Agent | undefined, ready: boolean): void {
    if (view.eligibleAgent !== eligibleAgent || view.ready !== ready) {
      view = { ...view, eligibleAgent, ready };
    }
  }

  function reconcileAgent(): void {
    const lead = currentLead(scope, agentId);
    if (!lead || lead.attempt === retiredAgentAttempt) {
      present(view.eligibleAgent, false);
      return;
    }
    const { agent, attempt } = lead;
    if (!agent) {
      present(undefined, false);
      return;
    }
    // A changed Agent below the retained window can come from a restored history.
    if (snapshotAttempt && agentEvidence && attempt !== agentEvidence.attempt &&
        (agent.threadRevision < agentEvidence.agent.threadRevision ||
          (agent.threadRevision < view.revision && !equals(AgentSchema, agent, agentEvidence.agent)))) {
      awaitingThreadReplacement = true;
      if (feed.attempt === snapshotAttempt) snapshotAttempt.restart();
    }
    if (awaitingThreadReplacement) {
      present(view.eligibleAgent, false);
      return;
    }

    agentEvidence = { attempt, agent };
    if (feed.attempt?.initialized && agent.threadRevision <= view.revision) {
      windowAgentAttempt = attempt;
      present(agent, true);
    } else {
      present(view.eligibleAgent, false);
    }
  }

  const unobserve = isOpen() ? observeWatchUpdates(scope, reconcileAgent) : () => {};
  const readView = (): LeadThreadView => isOpen() ? view : emptyView;
  function close(): void {
    const reads = openThreads.get(agentId);
    reads?.delete(readView);
    if (reads && !reads.size) openThreads.delete(agentId);
    unobserve();
    scope.signal.removeEventListener('abort', close);
    feed.controller.abort();
    history.abort();
    view = emptyView;
  }
  if (isOpen()) scope.signal.addEventListener('abort', close, { once: true });

  async function loadOlder(beforePrepend: () => void): Promise<void> {
    const before = view.items[0]?.number;
    if (!isOpen() || !view.hasOlderItems || before === undefined || paging === history.signal) return;
    const pageHistory = history.signal;
    const signal = AbortSignal.any([lifetime, pageHistory]);
    paging = pageHistory;
    try {
      const page = await scope.clients.agents.listThreadItems({ agentId, before }, { signal });
      if (!isOpen() || signal.aborted) return;
      if (page.items.length) beforePrepend();
      view = {
        ...view, items: [...page.items, ...view.items],
        hasOlderItems: page.hasOlderItems && page.items.length > 0, olderFailed: false,
      };
      notify();
    } catch (error) {
      if (!isOpen() || signal.aborted || expireSession(scope, error)) return;
      view = { ...view, olderFailed: true };
      notify();
    } finally {
      if (paging === pageHistory) paging = undefined;
    }
  }

  async function getToolOutput(item: bigint, panelSignal: AbortSignal): Promise<GetToolOutputResponse> {
    const signal = AbortSignal.any([lifetime, history.signal, panelSignal]);
    if (!isOpen()) throw new DOMException(t('server.agent_thread.follow_lead_thread.the_thread_has_closed'), 'AbortError');
    signal.throwIfAborted();
    try {
      const output = await scope.clients.agents.getToolOutput({ agentId, item }, { signal });
      signal.throwIfAborted();
      return output;
    } catch (error) {
      if (!signal.aborted) expireSession(scope, error);
      throw error;
    }
  }

  void followWatch(scope, feed, (signal) => scope.clients.agents.watchThread({ agentId }, { signal }), (_s, { change }) => {
    if (change.case === 'all' && snapshotAttempt !== feed.attempt) {
      const { items, threadRevision, hasOlderItems } = change.value;
      const rolledBack = snapshotAttempt !== undefined && threadRevision < view.revision;
      snapshotAttempt = feed.attempt;
      history.abort();
      history = new AbortController();
      view = {
        ...view, revision: threadRevision, hasOlderItems, olderFailed: false, attempt: feed.attempt,
        items: [...items].sort((a, b) => a.number < b.number ? -1 : a.number > b.number ? 1 : 0),
      };
      windowFirst = hasOlderItems ? view.items[0]?.number : undefined;

      if (rolledBack) {
        // The Agent attempt that backed the old window cannot back the restored one.
        const lead = currentLead(scope, agentId);
        const previousWindowAgentAttempt = windowAgentAttempt;
        const canReuse = lead?.agent && lead.attempt !== previousWindowAgentAttempt &&
          lead.attempt !== retiredAgentAttempt && lead.agent.threadRevision <= threadRevision;
        windowAgentAttempt = undefined;
        present(undefined, false);
        agentEvidence = undefined;
        if (!canReuse) {
          retiredAgentAttempt = lead?.attempt ?? previousWindowAgentAttempt;
          refreshAgents(scope);
        }
      } else if (awaitingThreadReplacement) {
        agentEvidence = undefined;
      }
      awaitingThreadReplacement = false;
    } else if (change.case === 'saved' && snapshotAttempt === feed.attempt) {
      const item = change.value;
      if (item.threadRevision < view.revision) return;
      // An update to an item older than the window must not advance the cursor past its neighbours.
      if (windowFirst !== undefined && item.number < windowFirst) {
        view = { ...view, revision: item.threadRevision };
        return;
      }
      const index = view.items.findIndex(({ number }) => number >= item.number);
      const items = [...view.items];
      if (index === -1) items.push(item);
      else items.splice(index, items[index]?.number === item.number ? 1 : 0, item);
      view = { ...view, items, revision: item.threadRevision };
    }
  }, deliver, ({ change }) => change.case === 'removedId');

  if (isOpen()) {
    const reads = openThreads.get(agentId) ?? new Set();
    reads.add(readView);
    openThreads.set(agentId, reads);
  }
  return {
    read: readView,
    get historySignal() { return history.signal; },
    loadOlder,
    getToolOutput,
    close,
  };
}
