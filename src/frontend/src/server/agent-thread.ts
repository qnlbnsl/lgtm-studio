import type { Agent, ThreadItem } from '@lgtm/api/agents';
import { currentLead, type WatchDelivery } from './agent-records';
import { followWatch, observeWatchUpdates, refreshAgents, type SessionScope, type WatchFeed } from './sync';

export interface LeadThreadView {
  items: readonly ThreadItem[];
  revision: bigint;
  hasOlderItems: boolean;
  eligibleAgent: Agent | undefined;
  ready: boolean;
}

const emptyView: LeadThreadView = {
  items: [], revision: 0n, hasOlderItems: false, eligibleAgent: undefined, ready: false,
};

export function followLeadThread(scope: SessionScope, agentId: string, deliver?: WatchDelivery): {
  read(): LeadThreadView;
  close(): void;
} {
  if (!scope.isCurrent() || scope.signal.aborted) return { read: () => emptyView, close() {} };

  const feed: WatchFeed = { controller: new AbortController() };
  let view = emptyView;
  let snapshotAttempt: WatchFeed['attempt'];
  let windowAgentAttempt: object | undefined;
  let retiredAgentAttempt: object | undefined;
  let agentEvidence: { attempt: object; revision: bigint } | undefined;
  let awaitingThreadReplacement = false;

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
    // A lower Agent revision from a new attempt needs a replacement thread snapshot.
    if (snapshotAttempt && agentEvidence && attempt !== agentEvidence.attempt &&
        agent.threadRevision < agentEvidence.revision) {
      awaitingThreadReplacement = true;
    }
    if (awaitingThreadReplacement) {
      present(view.eligibleAgent, false);
      return;
    }

    agentEvidence = { attempt, revision: agent.threadRevision };
    if (snapshotAttempt) windowAgentAttempt ??= attempt;
    if (feed.attempt?.initialized && agent.threadRevision <= view.revision) present(agent, true);
    else present(view.eligibleAgent, false);
  }

  const unobserve = observeWatchUpdates(scope, reconcileAgent);
  function close(): void {
    unobserve();
    scope.signal.removeEventListener('abort', close);
    feed.controller.abort();
    view = emptyView;
  }
  scope.signal.addEventListener('abort', close, { once: true });

  void followWatch(scope, feed, (signal) => scope.clients.agents.watchThread({ agentId }, { signal }), (_s, { change }) => {
    if (change.case === 'all' && snapshotAttempt !== feed.attempt) {
      const { items, threadRevision, hasOlderItems } = change.value;
      const rolledBack = snapshotAttempt !== undefined && threadRevision < view.revision;
      snapshotAttempt = feed.attempt;
      view = {
        ...view, revision: threadRevision, hasOlderItems,
        items: [...items].sort((a, b) => a.number < b.number ? -1 : a.number > b.number ? 1 : 0),
      };

      if (rolledBack) {
        // The Agent attempt that backed the old window cannot back the restored one.
        const lead = currentLead(scope, agentId);
        const canReuse = lead?.agent && lead.attempt !== windowAgentAttempt &&
          lead.attempt !== retiredAgentAttempt && lead.agent.threadRevision <= threadRevision;
        present(undefined, false);
        agentEvidence = undefined;
        if (!canReuse) {
          retiredAgentAttempt = lead?.attempt ?? windowAgentAttempt;
          refreshAgents(scope);
        }
      } else if (awaitingThreadReplacement) {
        agentEvidence = undefined;
      }
      awaitingThreadReplacement = false;
      windowAgentAttempt = agentEvidence?.attempt;
    } else if (change.case === 'saved' && snapshotAttempt === feed.attempt) {
      const item = change.value;
      if (item.threadRevision < view.revision) return;
      const index = view.items.findIndex(({ number }) => number >= item.number);
      const items = [...view.items];
      if (index === -1) items.push(item);
      else items.splice(index, items[index]?.number === item.number ? 1 : 0, item);
      view = { ...view, items, revision: item.threadRevision };
      if (!awaitingThreadReplacement) windowAgentAttempt = agentEvidence?.attempt;
    }
  }, deliver, ({ change }) => change.case === 'removedId');

  return {
    read: () => scope.isCurrent() && !feed.controller.signal.aborted ? view : emptyView,
    close,
  };
}
