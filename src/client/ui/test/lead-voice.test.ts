import { afterEach, expect, it, vi } from 'vitest';
import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { VoiceInputSchema, VoiceOutputSchema, type VoiceOutput } from '@lgtm/api/voice_call';
import { store } from '../src/lib';
import { VoiceCall } from '../src/server/lead-voice';
import { h, render } from 'preact';
import { VoiceButton, VoiceDecisionCard, VoiceHost, useVoiceDecisions, voiceLevelFor } from '../src/screens/lead-voice';
import { watchAddons } from '../src/server/addons';
vi.mock('../src/server/addons', () => ({ watchAddons: vi.fn() }));

class FakeSocket {
  static OPEN = 1;
  static connections: FakeSocket[] = [];
  readyState = 1;
  bufferedAmount = 0;
  sent: ReturnType<typeof fromBinary<typeof VoiceInputSchema>>[] = [];
  constructor(public url: string) { FakeSocket.connections.push(this); }
  onopen = () => {};
  onclose = () => {};
  onmessage = (_e: { data: ArrayBuffer }) => {};
  send(bytes: Uint8Array) { this.sent.push(fromBinary(VoiceInputSchema, bytes)); }
  close() { this.readyState = 3; this.onclose(); }
  receive(payload: VoiceOutput['payload']) {
    this.onmessage({ data: toBinary(VoiceOutputSchema, create(VoiceOutputSchema, { payload })).slice().buffer });
  }
}
// The connection to the provider. Its data channel is open from the start.
class FakePeer extends EventTarget {
  static peers: FakePeer[] = [];
  iceGatheringState = 'complete';
  connectionState = 'new';
  localDescription?: { sdp: string };
  answer?: string;
  sender = { replaceTrack: vi.fn(async (_track: unknown) => {}) };
  channel = Object.assign(new EventTarget(), { readyState: 'open', send: vi.fn((_text: string) => {}) });
  close = vi.fn();
  constructor() { super(); FakePeer.peers.push(this); }
  addTransceiver() { return { sender: this.sender }; }
  createDataChannel() { return this.channel; }
  async createOffer() { return { type: 'offer', sdp: 'v=0 offer' }; }
  async setLocalDescription(offer: { sdp: string }) { this.localDescription = offer; }
  async setRemoteDescription(answer: { sdp: string }) { this.answer = answer.sdp; }
  provider(event: object | string) {
    this.channel.dispatchEvent(new MessageEvent('message', { data: typeof event === 'string' ? event : JSON.stringify(event) }));
  }
}
const ready = (voice = 'marin') => create(VoiceOutputSchema, { payload: { case: 'ready', value: { voice } } }).payload;

function setup() {
  FakeSocket.connections = [];
  FakePeer.peers = [];
  const track = { enabled: true, stop: vi.fn(), addEventListener: vi.fn() };
  const stream = { getTracks: () => [track], getAudioTracks: () => [track] };
  const media = vi.fn(async () => stream);
  const close = vi.fn(async () => {});
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('navigator', { mediaDevices: { getUserMedia: media } });
  vi.stubGlobal('RTCPeerConnection', FakePeer);
  vi.stubGlobal('AudioContext', class {
    close = close;
    resume = async () => {};
    createAnalyser() { return { connect() {}, disconnect() {}, getFloatTimeDomainData(samples: Float32Array) { samples.fill(0); } }; }
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
  });
  const controller = new AbortController();
  const change = vi.fn();
  const call = new VoiceCall(location.origin, controller.signal, change);
  call.start({ agentId: 'a', provider: 'studio-chatgpt-voice' });
  const socket = FakeSocket.connections[0]!;
  socket.onopen();
  const peer = FakePeer.peers[0]!;
  return { socket, peer, track, media, call, controller, close, change, stream };
}

afterEach(() => { vi.unstubAllGlobals(); });

it.each([
  ['NotAllowedError', /access was blocked/],
  ['NotFoundError', /No microphone/],
  ['NotReadableError', /could not start/],
])('reports a specific microphone error for %s', async (name, message) => {
  const f = setup();
  f.media.mockRejectedValueOnce(new DOMException('private detail', name));
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.change).toHaveBeenCalledWith({ case: 'error', value: expect.stringMatching(message) }));
  expect(f.socket.readyState).toBe(3);
});

it('finishes desktop consent after capture even when the page blocks the microphone', async () => {
  const desktop = { requestMicrophone: vi.fn(async () => 'granted'), finish: vi.fn(async () => {}) };
  vi.stubGlobal('studioVoice', desktop);
  const f = setup();
  f.media.mockRejectedValueOnce(new DOMException('blocked', 'NotAllowedError'));
  f.socket.receive(ready());
  await vi.waitFor(() => expect(desktop.finish).toHaveBeenCalledOnce());
  expect(desktop.requestMicrophone).toHaveBeenCalledBefore(f.media);
  expect(f.change).toHaveBeenCalledWith({ case: 'error', value: expect.stringMatching(/macOS allowed/) });
});

it('asks the desktop before capture and releases a late approval after hanging up', async () => {
  const approval = Promise.withResolvers<string>();
  const desktop = { requestMicrophone: vi.fn(() => approval.promise), finish: vi.fn(async () => {}) };
  vi.stubGlobal('studioVoice', desktop);
  const f = setup();
  expect(desktop.requestMicrophone).not.toHaveBeenCalled();
  f.socket.receive(ready());
  await vi.waitFor(() => expect(desktop.requestMicrophone).toHaveBeenCalledOnce());
  expect(f.media).not.toHaveBeenCalled();
  f.call.close();
  approval.resolve('granted');
  await vi.waitFor(() => expect(desktop.finish).toHaveBeenCalledOnce());
  expect(f.media).not.toHaveBeenCalled();
});

it.each([
  ['canceled', /canceled/],
  ['focus', /front/],
  ['restricted', /restriction/],
  ['denied', /System Settings/],
  ['unavailable', /could not request/],
])('explains desktop microphone result %s without requesting capture', async (result, message) => {
  vi.stubGlobal('studioVoice', { requestMicrophone: async () => result, finish: vi.fn() });
  const f = setup();
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.change).toHaveBeenCalledWith({ case: 'error', value: expect.stringMatching(message) }));
  expect(f.media).not.toHaveBeenCalled();
});

it('explains how to reconnect for voice before contacting the provider on an insecure page', () => {
  vi.stubGlobal('isSecureContext', false);
  vi.stubGlobal('navigator', {});
  const socket = vi.fn();
  vi.stubGlobal('WebSocket', socket);
  const change = vi.fn();
  const call = new VoiceCall(location.origin, new AbortController().signal, change);
  call.start({ agentId: 'a', provider: 'studio-chatgpt-voice' });
  expect(change).toHaveBeenCalledWith({ case: 'error', value: expect.stringMatching(/HTTPS.*localhost/) });
  expect(socket).not.toHaveBeenCalled();
});

it('opens the microphone only after ready, mutes it, and ends both connections on sign-out', async () => {
  const f = setup();
  await vi.waitFor(() => expect(f.socket.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'a', offer: 'v=0 offer' } }));
  f.socket.receive({ case: 'answer', value: 'v=0 answer' });
  await vi.waitFor(() => expect(f.peer.answer).toBe('v=0 answer'));
  expect(f.media).not.toHaveBeenCalled();
  expect(f.peer.sender.replaceTrack).not.toHaveBeenCalled();
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.peer.sender.replaceTrack).toHaveBeenCalledWith(f.track));
  expect(f.call.live).toBe(true);
  f.call.mute(true);
  expect(f.track.enabled).toBe(false);
  f.controller.abort();
  expect(f.socket.sent.at(-1)?.payload.case).toBe('end');
  expect(f.socket.readyState).toBe(3);
  expect(f.peer.channel.send).toHaveBeenCalledWith('{"type":"session.close"}');
  expect(f.peer.sender.replaceTrack).toHaveBeenLastCalledWith(null);
  expect(f.track.stop).toHaveBeenCalledOnce();
  expect(f.close).toHaveBeenCalledOnce();
  await vi.waitFor(() => expect(f.peer.close).toHaveBeenCalled());
});

it('passes only the text events that Studio acts on, and its commands back', async () => {
  const f = setup();
  await vi.waitFor(() => expect(f.socket.sent.length).toBe(1));
  const events = () => f.socket.sent.flatMap(({ payload }) => payload.case === 'providerEvent' ? [payload.value] : []);
  f.peer.provider({ type: 'session.started', session: { instructions: 'private' } });
  f.peer.provider({ type: 'session.output_audio.delta', delta: 'AAE=' });
  f.peer.provider({ type: 'response.event', event: { type: 'response.output_text.delta', delta: 'x' } });
  const heard = { type: 'session.input_transcript.delta', delta: 'hello', start_ms: 1, end_ms: 2 };
  const asked = { type: 'response.event', event: { type: 'response.output_item.done', item: { type: 'function_call', call_id: 'c' } } };
  f.peer.provider(heard);
  f.peer.provider(asked);
  expect(events()).toEqual(['{"type":"session.started"}', JSON.stringify(heard), JSON.stringify(asked)]);
  f.socket.receive({ case: 'providerCommand', value: '{"type":"response.create"}' });
  expect(f.peer.channel.send).toHaveBeenCalledWith('{"type":"response.create"}');
  f.peer.provider('not JSON');
  expect(f.change).toHaveBeenCalledWith({ case: 'error', value: expect.any(String) });
  expect(f.socket.readyState).toBe(3);
});

it('ends the call when the connection to the provider is lost', async () => {
  const f = setup();
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.call.live).toBe(true));
  f.peer.connectionState = 'failed';
  f.peer.dispatchEvent(new Event('connectionstatechange'));
  expect(f.call.live).toBe(false);
  expect(f.track.stop).toHaveBeenCalledOnce();
  expect(f.socket.readyState).toBe(3);
});

it('retains the old call on a refused handoff and discards the old speaker after success', async () => {
  const f = setup();
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.call.live).toBe(true));
  const next = { agentId: 'b', provider: 'studio-chatgpt-voice', previousAgentId: 'a', previousVoice: 'marin' };
  f.call.start(next);
  FakeSocket.connections[1]!.close();
  expect(f.call.live).toBe(true);
  expect(f.socket.readyState).toBe(1);
  f.call.start(next);
  FakeSocket.connections[2]!.receive(ready('coral'));
  expect(f.socket.readyState).toBe(3);
  expect(f.media).toHaveBeenCalledOnce();
  // The one microphone moves to the new speaker.
  expect(f.peer.sender.replaceTrack).toHaveBeenLastCalledWith(null);
  expect(FakePeer.peers[2]!.sender.replaceTrack).toHaveBeenCalledWith(f.track);
  f.change.mockClear();
  f.socket.receive({ case: 'error', value: 'Old connection' });
  expect(f.change).not.toHaveBeenCalled();
  f.call.close();
});

it('releases a late microphone grant even when the page closes during consent', async () => {
  const f = setup();
  const pending = Promise.withResolvers<typeof f.stream>();
  f.media.mockReturnValueOnce(pending.promise);
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.media).toHaveBeenCalled());
  f.call.close();
  pending.resolve(f.stream);
  await vi.waitFor(() => expect(f.track.stop).toHaveBeenCalled());
  expect(f.call.live).toBe(false);
});

it('offers voice to team leads and keeps their workers out of the call', () => {
  expect(voiceLevelFor('team-lead')).toBe('team');
  expect(voiceLevelFor('builder')).toBeUndefined();
  expect(voiceLevelFor('reviewer')).toBeUndefined();
  expect(voiceLevelFor('chat')).toBeUndefined();
  expect(voiceLevelFor('chat', 'studio')).toBe('studio');
});

it.each([
  ['studio', { role: 'chat', project: '', chatId: 'original' }, '#/p/delivery/conversation/b?studioChat=original'],
  ['repository', { role: 'repository-agent', project: 'repo-home', repo: 'repo' }, '#/r/repo'],
  ['project', { role: 'project-lead', project: 'delivery' }, '#/p/delivery/conversation/a'],
] as const)('keeps the call across screens and returns from Team 4 to the %s lead', async (level, parent, returnHash) => {
  const f = setup();
  f.call.close();
  vi.mocked(watchAddons).mockReturnValue({ addons: [
    { id: 'studio-chatgpt-voice', shipped: true, manifest: { kind: 'voice', provides: { composer: [{ does: 'talk', speaks: true, voices: ['marin'] }] }, name: 'GPT Live', key: {vendor: 'OpenAI'} }, installed: {effective: 'on'} },
    { id: 'studio-other-voice', shipped: true, manifest: { kind: 'voice', provides: { composer: [{ does: 'talk', speaks: true, voices: ['marin'] }] }, name: 'Other Voice' }, installed: {effective: 'needs_key'} },
  ] } as any);
  const sendMessage = vi.fn(async () => ({item: 33n}));
  const listThreadItems = vi.fn(async () => ({ items: [{ number: 8n, content: { case: 'text', value: 'Full original message' } }] }));
  const scope = { url: location.origin, signal: new AbortController().signal, isCurrent: () => true, clients: { agents: { sendMessage, listThreadItems } } };
  const el = document.createElement('div');
  const previous = store.state;
  const initialHash = location.hash;
  const scroll = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = vi.fn();
  document.body.append(el);
  try {
    const team = { id: 'b', project: 'delivery', team: 'b', name: 'Team lead', role: 'team-lead' };
    const origin = { id: 'a', name: 'Alice', ...parent };
    const s = store.state = {
      agents: level === 'studio' ? [team] : [team, origin],
      chatAgents: level === 'studio' ? new Map([['a', origin]]) : new Map(),
      teams: [{ id: 'b', lead: 'b', project: 'delivery', name: 'Team 4' }],
      projects: [{ id: 'delivery', name: 'Delivery' }],
    } as any;
    const onNavigate = vi.fn();
    function Composer({ id }: {id: string}) {
      return h('div', {class: 'composer-wrap'},
        useVoiceDecisions(id).map(d => h(VoiceDecisionCard, {d})),
        h(VoiceButton, { ready: true, scope, level: id === 'b' ? 'team' : level,
          agent: id === 'b' ? team : { ...origin, id }, viewport: {current: null} } as any));
    }
    vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} });
    vi.spyOn(HTMLElement.prototype, 'getClientRects').mockReturnValue([new DOMRect()] as unknown as DOMRectList);
    const screen = (id?: string) => render(h(VoiceHost, { s, onNavigate }, id ? h(Composer, {id}) : null), el);
    screen('a');
    const button = (text: string) => [...el.querySelectorAll('button')].find(b => (b.getAttribute('aria-label') || b.textContent) === text)!;
    button('Voice call').click();
    await vi.waitFor(() => expect(button('Voice settings')).toBeTruthy());
    button('Voice settings').click();
    await vi.waitFor(() => expect(el.textContent).toContain('GPT Live'));
    expect(el.textContent).not.toContain('Other Voice');
    expect(f.media).not.toHaveBeenCalled();
    button('Start').click();
    await vi.waitFor(() => expect(FakeSocket.connections.length).toBe(2));
    const ws = FakeSocket.connections[1]!;
    ws.onopen();
    await vi.waitFor(() => expect(ws.sent[0]?.payload).toMatchObject({ case: 'start', value: { handsFree: true } }));
    ws.receive(ready());
    await vi.waitFor(() => expect(el.textContent).toContain('Listening'));
    const dispatch = create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'p', agentId: 'a', kind: 'dispatch_work', text: 'Check the build', title: 'Alice',
    }}}).payload;
    ws.receive(dispatch);
    ws.receive(dispatch);
    await vi.waitFor(() => expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { accepted: true } }));
    expect(sendMessage).toHaveBeenCalledOnce();
    expect(sendMessage.mock.calls[0]?.[0]).toMatchObject({ agentId: 'a', text: 'Check the build' });
    const proposal = (proposalId: string, kind: string, agentId: string) =>
      ws.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
        proposalId, agentId, kind, text: 'Project status', title: 'Team 4 · Delivery · Repo', messageNumber: '8',
      }}}).payload);
    sendMessage.mockRejectedValueOnce(new Error('timeout'));
    proposal('p2', 'dispatch_work', 'b');
    await vi.waitFor(() => expect(el.textContent).toContain('Delivery is uncertain'));
    el.querySelector<HTMLButtonElement>('[role="alert"] button[aria-label="Dismiss error"]')!.click();
    await vi.waitFor(() => expect(el.querySelector('[role="alert"]')).toBeNull());
    expect(ws.readyState).toBe(1);
    expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'p2', accepted: false } });
    proposal('retry', 'dispatch_work', 'b');
    await vi.waitFor(() => expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'retry', accepted: true } }));
    expect(sendMessage.mock.calls[2]?.[0]).toMatchObject({ agentId: 'b', text: 'Project status' });
    expect(sendMessage.mock.calls[1]?.[1].headers).toEqual(sendMessage.mock.calls[2]?.[1].headers);
    expect(sendMessage.mock.calls[0]?.[1].headers).not.toEqual(sendMessage.mock.calls[2]?.[1].headers);
    proposal('p3', 'show_message', 'b');
    proposal('read', 'share_messages', 'b');
    await vi.waitFor(() => expect(el.textContent).toContain('Full original message'));
    expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledOnce();
    expect(listThreadItems.mock.calls[0]?.[0]).toMatchObject({ agentId: 'b', before: 9n });
    button('Dismiss').click();
    await vi.waitFor(() => expect(button('Allow')).toBeTruthy());
    button('Allow').click();
    expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'read', accepted: true } });
    expect(sendMessage).toHaveBeenCalledTimes(3);
    location.hash = '#/p/delivery/board?lead=old-team';
    proposal('p4', 'switch_handoff', 'b');
    await vi.waitFor(() => expect(FakeSocket.connections.length).toBe(3));
    const other = FakeSocket.connections[2]!;
    other.onopen();
    await vi.waitFor(() => expect(other.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'b', previousAgentId: 'a', previousVoice: 'marin' } }));
    expect(onNavigate).not.toHaveBeenCalled();
    other.receive(ready('coral'));
    await vi.waitFor(() => expect(el.querySelector('.voice-who')?.textContent).toBe('Team 4 · Delivery · Repo'));
    expect(onNavigate).toHaveBeenCalledWith(team, '/p/delivery/conversation/b');
    expect(location.hash).toBe('#/p/delivery/conversation/b');
    screen('b');
    if (level === 'project') location.hash = '#/p/delivery/board?lead=b';
    other.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'return', kind: 'switch_return_to_lead',
    }}}).payload);
    await vi.waitFor(() => expect(FakeSocket.connections.length).toBe(4));
    const back = FakeSocket.connections[3]!;
    back.onopen();
    await vi.waitFor(() => expect(back.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'a', previousAgentId: '', previousVoice: 'coral' } }));
    back.receive(ready());
    await vi.waitFor(() => expect(el.querySelector('.voice-who')?.textContent).toBe('Alice'));
    expect(onNavigate).toHaveBeenLastCalledWith(origin, returnHash.slice(1));
    expect(location.hash).toBe(returnHash);
    expect(f.media).toHaveBeenCalledOnce();
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
    document.dispatchEvent(new Event('visibilitychange'));
    hidden.mockRestore();
    screen();
    await vi.waitFor(() => expect(button('End call')).toBeTruthy());
    expect(back.readyState).toBe(1);
    expect(f.track.enabled).toBe(true);
    screen('different');
    button('Mute').click();
    expect(f.track.enabled).toBe(false);
    await vi.waitFor(() => expect(button('Unmute')).toBeTruthy());
    button('Unmute').click();
    expect(f.track.enabled).toBe(true);
    const ask = (agentId: string) => back.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'question-' + agentId, agentId, kind: 'ask_lead', text: 'Explain the review',
    }}}).payload);
    ask('different');
    expect(sendMessage).toHaveBeenCalledTimes(3);
    ask('a');
    ask('a');
    await vi.waitFor(() => expect(back.sent.at(-1)?.payload).toMatchObject({case: 'receipt',value:{accepted:true,questionItem:33n}}));
    expect(sendMessage).toHaveBeenCalledTimes(4);
    expect(sendMessage.mock.calls[3]?.[0]).toMatchObject({agentId:'a',text:'Explain the review'});
    back.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'work', agentId: 'b', kind: 'dispatch_work', text: 'Fix the build',
    }}}).payload);
    await vi.waitFor(() => expect(back.sent.at(-1)?.payload).toMatchObject({case: 'receipt', value: { proposalId: 'work', accepted: true }}));
    expect(sendMessage.mock.calls[4]?.[0]).toMatchObject({agentId:'b',text:'Fix the build'});
    back.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'hang-up', kind: 'end_call',
    }}}).payload);
    expect(back.readyState).toBe(3);
    expect(f.track.stop).toHaveBeenCalledOnce();
    await vi.waitFor(() => expect(button('Voice call')).toBeTruthy());

    screen('b');
    button('Voice call').click();
    await vi.waitFor(() => expect(button('Start')).toBeTruthy());
    expect(el.querySelector('.voice-who')?.textContent).toBe('Team 4 · Delivery');
    vi.stubGlobal('studioVoice', { requestMicrophone: async () => 'denied' });
    button('Start').click();
    const retry = FakeSocket.connections.at(-1)!;
    retry.onopen();
    retry.receive(ready());
    await vi.waitFor(() => expect(el.querySelector('[role="alert"]')?.textContent).toContain('System Settings'));
    el.querySelector<HTMLButtonElement>('[role="alert"] button[aria-label="Dismiss error"]')!.click();
    await vi.waitFor(() => expect(el.querySelector('[role="alert"]')).toBeNull());
    expect(button('Start')).toBeTruthy();
  } finally {
    location.hash = initialHash;
    store.state = previous;
    vi.restoreAllMocks();
    HTMLElement.prototype.scrollIntoView = scroll;
    render(null, el);
    el.remove();
  }
});
