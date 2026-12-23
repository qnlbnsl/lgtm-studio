import { createElement, render } from 'preact';
import { emptyState } from '../../src/data';
import { store, useStore } from '../../src/lib';
import { currentLead, type WatchDelivery } from '../../src/server/agent-records';
import { followLeadThread } from '../../src/server/agent-thread';
import { captureSession, changeServer, connect, start, stop } from '../../src/server/sync';
import type { State } from '../../src/types';
import type { holdDelivery } from './agent-server';

let thread: ReturnType<typeof followLeadThread> | undefined;
let holdNext = false;
let held: ReturnType<typeof holdDelivery> | undefined;
let deliveries = 0;
const observer = document.createElement('div');

function read() {
  const view = thread?.read();
  const agent = view?.eligibleAgent;
  return view && {
    revision: view.revision,
    hasOlderItems: view.hasOlderItems,
    items: view.items.map(({ number, turn, threadRevision, kind, content, beganAt }) =>
      ({ number, turn, threadRevision, kind, content, beganAt })),
    agent: agent && { ...agent, activeTurn: agent.activeTurn, failure: agent.failure },
    ready: view.ready,
  };
}

const observations: ReturnType<typeof read>[] = [];
const agentOmissions: ReturnType<typeof read>[] = [];

function ObserveThread({ agentId }: { agentId: string }) {
  useStore();
  const view = read();
  observations.push(view);
  const scope = captureSession();
  const lead = scope && currentLead(scope, agentId);
  if (lead && !lead.agent) agentOmissions.push(view);
  return null;
}

const deliver: WatchDelivery = (apply, frame) => {
  if (holdNext) {
    holdNext = false;
    held = window.holdAgentThreadDelivery(apply, frame);
  } else {
    apply(frame);
  }
  deliveries++;
};

const probe = {
  async connectTo(address: string) {
    store.state = Object.assign(emptyState(), { terminal: { byProject: {}, fontSize: 13 } }) as State;
    changeServer();
    start(() => {});
    await connect(address);
  },
  open(agentId: string) {
    const scope = captureSession();
    if (!scope) throw new Error('The fixture has no current session.');
    thread = followLeadThread(scope, agentId, deliver);
    render(createElement(ObserveThread, { agentId }), observer);
  },
  read,
  observations,
  agentOmissions,
  currentAgent(agentId: string) {
    const scope = captureSession();
    return scope ? currentLead(scope, agentId)?.agent : undefined;
  },
  delivered: () => deliveries,
  hold() { holdNext = true; held = undefined; },
  captured: () => held !== undefined,
  release: () => held?.release(),
  close() { thread?.close(); thread = undefined; render(null, observer); },
  stop() { probe.close(); stop(); },
};

declare global {
  interface Window {
    agentThreadProbe: typeof probe;
    holdAgentThreadDelivery: typeof holdDelivery;
  }
}

window.agentThreadProbe = probe;
