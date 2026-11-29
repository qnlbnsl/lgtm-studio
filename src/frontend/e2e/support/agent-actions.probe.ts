import { createElement, render } from 'preact';
import { emptyState } from '../../src/data';
import { store, update, useStore } from '../../src/lib';
import { bindRealLeadActions, type LeadActions } from '../../src/server/agent-actions';
import { currentLead, currentMachine } from '../../src/server/agent-records';
import { followLeadThread } from '../../src/server/agent-thread';
import { captureSession, changeServer, connect, signIn, signOut, start, stop, type SessionScope } from '../../src/server/sync';
import type { State } from '../../src/types';
import { useRealLeadActions } from '../../src/ui';

// The test controls each unary reply after it reached the browser, so the server's connection is free again.
interface HeldReply { path: string; drop: boolean; release?: () => void }
const network = {
  held: [] as HeldReply[],
  armed: [] as HeldReply[],
  delivered: {} as Record<string, number>,
  dropped: {} as Record<string, number>,
};
const baseFetch = window.fetch.bind(window);
window.fetch = async (input, init) => {
  const path = new URL(input instanceof Request ? input.url : String(input), location.href).pathname;
  const response = await baseFetch(input, init);
  if (path.includes('/Watch')) return response;
  const index = network.armed.findIndex((held) => held.path === path);
  const held = index === -1 ? undefined : network.armed.splice(index, 1)[0];
  const body = await response.arrayBuffer();
  if (held) {
    await new Promise<void>((done) => {
      held.release = done;
      network.held.push(held);
    });
  }
  if (held?.drop) {
    network.dropped[path] = (network.dropped[path] ?? 0) + 1;
    throw new TypeError('The scripted reply was lost.');
  }
  network.delivered[path] = (network.delivered[path] ?? 0) + 1;
  return new Response(body, { status: response.status, statusText: response.statusText, headers: response.headers });
};

let thread: ReturnType<typeof followLeadThread> | undefined;
let binding: (() => LeadActions) | undefined;
let visible = false;
let mounted: LeadActions | undefined;
let mounts = 0;
const host = document.createElement('div');

function Mounted({ scope, agentId }: { scope: SessionScope; agentId: string }) {
  useStore();
  mounted = useRealLeadActions(scope, agentId, thread!.read());
  return null;
}

function actions(): LeadActions {
  const current = mounts > 0 && mounted ? mounted : binding?.();
  if (!current) throw new Error('The fixture has no lead actions.');
  return current;
}

function session(): SessionScope {
  const scope = captureSession();
  if (!scope) throw new Error('The fixture has no current session.');
  return scope;
}

type Method = 'setDraft' | 'send' | 'cancel' | 'stop' | 'replay';

const probe = {
  async connectTo(address: string) {
    store.state = Object.assign(emptyState(), { terminal: { byProject: {}, fontSize: 13 } }) as State;
    changeServer();
    start(() => {});
    await connect(address);
  },
  async reconnect(address: string) {
    changeServer();
    await connect(address);
  },
  async signOut() { await signOut(() => {}); },
  async signIn() {
    return signIn('browser fixture input', (status) => update((s) => { s.session.status = status === 'in' ? 'in' : 'out'; }));
  },
  /** Opens the production thread handle of one lead. */
  open(agentId: string) {
    thread = followLeadThread(session(), agentId);
  },
  /** Binds the production actions to the open thread, without a mounted composer. */
  bind(agentId: string) {
    const handle = thread;
    if (!handle) throw new Error('The fixture has no open thread.');
    visible = true;
    binding = bindRealLeadActions(session(), agentId, () => handle.read(), () => visible);
  },
  hide() { visible = false; },
  /** Mounts the production hook, as one composer of the lead would. */
  mount(agentId: string) {
    mounts++;
    render(createElement(Mounted, { scope: session(), agentId, key: mounts }), host);
  },
  unmount() {
    render(null, host);
    mounted = undefined;
  },
  closeThread() {
    thread?.close();
    thread = undefined;
  },
  state() {
    const a = actions();
    return {
      draft: a.draft, canSend: a.canSend, cancelTurn: a.cancelTurn, canCancel: a.canCancel, showStop: a.showStop,
      canStop: a.canStop, replay: { send: a.canReplay('send'), cancel: a.canReplay('cancel'), stop: a.canReplay('stop') },
    };
  },
  draftIs: (text: string) => actions().draft === text,
  /** Calls one method of the same returned object `times` times in one task. */
  act(method: Method, argument?: string | bigint, times = 1) {
    const a = actions();
    for (let i = 0; i < times; i++) {
      if (method === 'setDraft') a.setDraft(argument as string);
      else if (method === 'cancel') a.cancel(argument as bigint);
      else if (method === 'replay') a.replay(argument as 'send' | 'cancel' | 'stop');
      else a[method]();
    }
  },
  view() {
    const view = thread?.read();
    return view && { ready: view.ready, revision: view.revision };
  },
  currentAgent: (agentId: string) => currentLead(session(), agentId)?.agent,
  machineState: (clientId: string) => {
    const scope = captureSession();
    return scope ? currentMachine(scope, clientId)?.state ?? null : null;
  },
  shownState: (agentId: string) => store.state.agents.find((agent) => agent.id === agentId)?.state ?? null,
  toasts: () => store.state.toasts.map(({ text }) => text),
  session: () => ({ status: store.state.session.status, current: captureSession() !== null }),
  hash: () => location.hash,
  /** The next reply of this procedure is held after it reached the browser. A dropped reply then fails as a lost connection. */
  hold(path: string, drop = false) { network.armed.push({ path, drop }); },
  heldCount: () => network.held.length,
  release() {
    const held = network.held.shift();
    if (!held) return false;
    held.release!();
    return true;
  },
  delivered: (path: string) => network.delivered[path] ?? 0,
  dropped: (path: string) => network.dropped[path] ?? 0,
  /** Lets pending tasks finish, then sends one ordinary call to the same server and waits for its answer. */
  async settle(origin: string) {
    for (let i = 0; i < 2; i++) {
      await new Promise<void>((done) => {
        const channel = new MessageChannel();
        channel.port1.onmessage = () => done();
        channel.port2.postMessage(0);
      });
    }
    await baseFetch(origin + '/lgtm.v1.SessionService/GetServer', {
      method: 'POST', headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' }, body: '{}',
    }).then((response) => response.arrayBuffer()).catch(() => undefined);
  },
  stop() {
    probe.unmount();
    mounts = 0;
    probe.closeThread();
    binding = undefined;
    visible = false;
    network.armed.length = 0;
    for (const held of network.held.splice(0)) held.release?.();
    stop();
  },
};

declare global {
  interface Window {
    agentActionsProbe: typeof probe;
  }
}

window.agentActionsProbe = probe;
