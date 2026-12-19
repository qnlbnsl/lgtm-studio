import { afterEach, expect, it, vi } from 'vitest';
import { create, fromBinary, toBinary } from '@bufbuild/protobuf';
import { VoiceInputSchema, VoiceOutputSchema, type VoiceOutput } from '@lgtm/api/voice_call';
import { VoiceCall } from '../src/server/lead-voice';
import { h, render } from 'preact';
import { VoicePanel } from '../src/screens/lead-voice';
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
const ready = (voice = 'marin') => create(VoiceOutputSchema, { payload: { case: 'ready', value: { voice } } }).payload;

function setup() {
  FakeSocket.connections = [];
  const track = { enabled: true, stop: vi.fn(), addEventListener: vi.fn() };
  const stream = { getTracks: () => [track] };
  const media = vi.fn(async () => stream);
  const port = { onmessage: (_e: { data: ArrayBuffer }) => {}, close: vi.fn() };
  const stop = vi.fn();
  const close = vi.fn(async () => {});
  vi.stubGlobal('WebSocket', FakeSocket);
  vi.stubGlobal('navigator', { mediaDevices: { getUserMedia: media } });
  vi.stubGlobal('AudioWorkletNode', class { port = port; disconnect() {} connect() {} });
  const addModule = vi.fn(async () => {});
  vi.stubGlobal('AudioContext', class {
    sampleRate = 24000; currentTime = 0; audioWorklet = { addModule };
    close = close;
    resume = async () => {};
    createMediaStreamSource() { return { connect() {}, disconnect() {} }; }
    createBuffer() { return { getChannelData: () => new Float32Array(2), duration: 1 }; }
    createBufferSource() { return { connect() {}, start() {}, stop }; }
  });
  const controller = new AbortController();
  const change = vi.fn();
  const call = new VoiceCall(location.origin, controller.signal, change);
  call.start({ agentId: 'a', provider: 'studio-chatgpt-voice' });
  const socket = FakeSocket.connections[0]!;
  socket.onopen();
  return { socket, track, port, media, call, controller, stop, close, change, stream, addModule };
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

it('distinguishes an audio module failure from permission denial', async () => {
  const f = setup();
  f.addModule.mockRejectedValueOnce(new DOMException('blocked', 'NotAllowedError'));
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.change).toHaveBeenCalledWith({ case: 'error', value: expect.stringMatching(/audio processor/) }));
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

it('opens the microphone only after ready, gates muted audio, interrupts playback, and closes on sign-out', async () => {
  const f = setup();
  expect(f.media).not.toHaveBeenCalled();
  expect(f.socket.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'a' } });
  f.socket.receive(ready());
  await vi.waitFor(() => expect(f.call.live).toBe(true));
  f.port.onmessage({ data: new ArrayBuffer(4) });
  expect(f.socket.sent[1]?.payload.case).toBe('audio');
  f.call.mute(true);
  expect(f.track.enabled).toBe(false);
  f.port.onmessage({ data: new ArrayBuffer(4) });
  expect(f.socket.sent.length).toBe(2);
  f.socket.receive({ case: 'audio', value: new Uint8Array(4) });
  f.socket.receive({ case: 'interrupt', value: true });
  expect(f.stop).toHaveBeenCalledTimes(1);
  f.controller.abort();
  expect(f.socket.readyState).toBe(3);
  expect(f.track.stop).toHaveBeenCalledOnce();
  expect(f.close).toHaveBeenCalledOnce();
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

it('only offers an enabled built-in, discloses the provider, and waits for confirmation before delivery', async () => {
  const f = setup();
  f.call.close();
  vi.mocked(watchAddons).mockReturnValue({ addons: [
    { id: 'studio-chatgpt-voice', shipped: true, manifest: { kind: 'voice', provides: { composer: [{ does: 'talk', speaks: true, voices: ['marin'] }] }, name: 'GPT Live', key: {vendor: 'OpenAI'} }, installed: {effective: 'on'} },
    { id: 'studio-grok-voice', shipped: true, manifest: { kind: 'voice', provides: { composer: [{ does: 'talk', speaks: true, voices: ['marin'] }] }, name: 'Grok Voice' }, installed: {effective: 'needs_key'} },
  ] } as any);
  const sendMessage = vi.fn(async () => ({}));
  const listThreadItems = vi.fn(async () => ({ items: [{ number: 8n, content: { case: 'text', value: 'Full original message' } }] }));
  const scope = { url: location.origin, signal: new AbortController().signal, isCurrent: () => true, clients: { agents: { sendMessage, listThreadItems } } };
  const el = document.createElement('div');
  const scroll = HTMLElement.prototype.scrollIntoView;
  HTMLElement.prototype.scrollIntoView = vi.fn();
  document.body.append(el);
  try {
    render(h(VoicePanel, { scope, level: 'studio', agent: { id: 'a', name: 'Alice', role: 'chat' }, s: { agents: [] }, viewport: {current: null} } as any), el);
    const button = (text: string) => [...el.querySelectorAll('button')].find(b => b.textContent?.includes(text))!;
    button('Voice').click();
    await vi.waitFor(() => expect(el.textContent).toContain('OpenAI'));
    expect(el.textContent).not.toContain('Grok');
    expect(f.media).not.toHaveBeenCalled();
    button('Start call').click();
    await vi.waitFor(() => expect(FakeSocket.connections.length).toBe(2));
    const ws = FakeSocket.connections[1]!;
    ws.onopen();
    ws.receive(ready());
    await vi.waitFor(() => expect(el.textContent).toContain('Listening'));
    ws.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
      proposalId: 'p', agentId: 'a', kind: 'send_instruction', text: 'Check the build', title: 'Alice',
    }}}).payload);
    await vi.waitFor(() => expect(el.textContent).toContain('Check the build'));
    expect(sendMessage).not.toHaveBeenCalled();
    const send = button('Send');
    send.click();
    send.click();
    await vi.waitFor(() => expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { accepted: true } }));
    expect(sendMessage).toHaveBeenCalledOnce();
    expect(sendMessage.mock.calls[0]?.[0]).toMatchObject({ agentId: 'a', text: 'Check the build' });
    const proposal = (proposalId: string, kind: string, agentId: string) =>
      ws.receive(create(VoiceOutputSchema, {payload: {case: 'proposal', value: {
        proposalId, agentId, kind, text: 'Project status', title: 'Project 2', messageNumber: '8',
      }}}).payload);
    proposal('p2', 'send_instruction', 'b');
    await vi.waitFor(() => expect(el.textContent).toContain('Project 2'));
    sendMessage.mockRejectedValueOnce(new Error('timeout'));
    button('Send').click();
    await vi.waitFor(() => expect(el.textContent).toContain('Delivery is uncertain'));
    expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'p' } });
    button('Send').click();
    await vi.waitFor(() => expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'p2', accepted: true } }));
    expect(sendMessage.mock.calls[2]?.[0]).toMatchObject({ agentId: 'b', text: 'Project status' });
    expect(sendMessage.mock.calls[1]?.[1].headers).toEqual(sendMessage.mock.calls[2]?.[1].headers);
    expect(sendMessage.mock.calls[0]?.[1].headers).not.toEqual(sendMessage.mock.calls[2]?.[1].headers);
    proposal('p3', 'show_message', 'b');
    proposal('read', 'share_messages', 'b');
    await vi.waitFor(() => expect(button('Show message')).toBeTruthy());
    button('Show message').click();
    await vi.waitFor(() => expect(el.textContent).toContain('Full original message'));
    expect(HTMLElement.prototype.scrollIntoView).toHaveBeenCalledOnce();
    expect(listThreadItems.mock.calls[0]?.[0]).toMatchObject({ agentId: 'b', before: 9n });
    button('Dismiss').click();
    await vi.waitFor(() => expect(button('Share excerpts once')).toBeTruthy());
    button('Share excerpts once').click();
    expect(ws.sent.at(-1)?.payload).toMatchObject({ case: 'receipt', value: { proposalId: 'read', accepted: true } });
    expect(sendMessage).toHaveBeenCalledTimes(3);
    proposal('p4', 'handoff', 'b');
    await vi.waitFor(() => expect(button('Switch lead')).toBeTruthy());
    button('Switch lead').click();
    const other = FakeSocket.connections[2]!;
    other.onopen();
    expect(other.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'b', previousAgentId: 'a', previousVoice: 'marin' } });
    other.receive(ready('coral'));
    await vi.waitFor(() => expect(el.textContent).toContain('coral'));
    button('Previous lead').click();
    const back = FakeSocket.connections[3]!;
    back.onopen();
    expect(back.sent[0]?.payload).toMatchObject({ case: 'start', value: { agentId: 'a', previousAgentId: '', previousVoice: 'coral' } });
    back.receive(ready());
    await vi.waitFor(() => expect(el.textContent).toContain('marin'));
    el.hidden = true;
    await vi.waitFor(() => expect(back.readyState).toBe(3));
  } finally {
    HTMLElement.prototype.scrollIntoView = scroll;
    render(null, el);
    el.remove();
  }
});
