import type { Agent, ThreadItem } from '@lgtm/api/agents';
import type { WatchDelivery } from './agent-records';
import type { SessionScope } from './sync';

export interface LeadThreadView {
  items: readonly ThreadItem[];
  revision: bigint;
  hasOlderItems: boolean;
  eligibleAgent: Agent | undefined;
  ready: boolean;
}

// This is a stub of the test writer.
export function followLeadThread(_scope: SessionScope, _agentId: string, _deliver?: WatchDelivery): {
  read(): LeadThreadView;
  close(): void;
} {
  return {
    read: () => ({ items: [], revision: 0n, hasOlderItems: false, eligibleAgent: undefined, ready: false }),
    close: () => {},
  };
}
