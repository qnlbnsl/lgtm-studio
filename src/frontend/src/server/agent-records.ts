import type { Agent, HarnessChoice } from '@lgtm/api/agents';
import type { Client } from '@lgtm/api/clients';
import type { SessionScope } from './sync';

export type WatchDelivery = <T>(apply: (frame: T) => boolean, frame: T) => void;

// Stubs of the test writer for the item 2 record bindings.
export function startAgentRecords(_scope: SessionScope, _deliver?: WatchDelivery): () => void {
  return () => {};
}

export function projectReady(_projectId: string, _leadAgentId: string): boolean {
  return false;
}

export function projectAwaitingJoin(_projectId: string): boolean {
  return false;
}

export function currentLead(_scope: SessionScope, _agentId: string): { attempt: object; agent: Agent | undefined } | undefined {
  return undefined;
}

export function currentMachine(_scope: SessionScope, _clientId: string): Client | undefined {
  return undefined;
}

export function currentChoices(_scope: SessionScope): readonly HarnessChoice[] | undefined {
  return undefined;
}
