import { Code, ConnectError, type Client } from '@connectrpc/connect';
import { DesignRoomService } from '@lgtm/api/design_room';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { h, render } from 'preact';
import { bridgeDesignRoom, useDesignFile } from '../src/server/mockups';
import * as sync from '../src/server/sync';
import { relayDrawing, roomBytes, roomDecoder } from '../src/server/design-room';

const welcome = roomBytes({ case: 'welcome', value: { generation: 'drawing', fileName: 'Storefront.fig' } });
const place = { repositoryId: 'repo' };

it('reads split lengths, multiple frames and bounds the allocation before reading a body', () => {
  const decode = roomDecoder();
  const ack = roomBytes({ case: 'accepted', value: 9n });
  expect([...decode(welcome.slice(0, 1))]).toEqual([]);
  expect([...decode(welcome.slice(1, 6))]).toEqual([]);
  expect([...decode(new Uint8Array([...welcome.slice(6), ...ack]))].map(k => k.case)).toEqual(['welcome', 'accepted']);
  expect(() => [...decode(new Uint8Array([4, 0, 0, 1]))]).toThrow(RangeError);
});

it('rejoins on the same port, resets piece order and drops messages from an old connection', async () => {
  const life = new AbortController();
  const port = { postMessage: vi.fn(), onmessage: null as any };
  const pieces: { joinId: string; sequence: bigint; data: Uint8Array }[] = [];
  let joins = 0;
  function post(epoch: number, size: number) {
    port.onmessage({ data: { epoch, kind: 'edit', number: 1n, data: new Uint8Array(size) } });
  }
  const client = {
    async *openDesignRoom() {
      const id = String(++joins);
      yield { change: { case: 'joinId', value: id } };
      yield { change: { case: 'data', value: welcome } };
      if (joins === 1) {
        post(1, 300_000);
        await vi.waitFor(() => expect(pieces).toHaveLength(2));
        throw new ConnectError('Lost', Code.Unavailable);
      }
      post(1, 7);
      post(2, 9);
      await vi.waitFor(() => expect(pieces).toHaveLength(3));
      life.abort();
    },
    async sendDesignRoom(req: typeof pieces[number]) { pieces.push(req); },
  } as unknown as Client<typeof DesignRoomService>;
  await relayDrawing(client, place, port as unknown as MessagePort, life.signal, () => false);
  expect(pieces.map(p => [p.joinId, p.sequence])).toEqual([['1', 1n], ['1', 2n], ['2', 1n]]);
  expect(pieces[0]!.data.length).toBe(262144);
  expect(port.postMessage.mock.calls.map(([m]) => m.kind)).toEqual(['welcome', 'lost', 'welcome']);
});

it('batches edits and keeps only the newest pointer while a request is in flight', async () => {
  const life = new AbortController();
  const port = { postMessage: vi.fn(), onmessage: null as any };
  const pieces: Uint8Array[] = [];
  const slow = Promise.withResolvers<void>();
  const post = (kind: string, value: number) =>
    port.onmessage({ data: { epoch: 1, kind, number: BigInt(value), data: Uint8Array.of(value) } });
  const client = {
    async *openDesignRoom() {
      yield { change: { case: 'joinId', value: 'join' } };
      yield { change: { case: 'data', value: welcome } };
      post('stateVector', 0);
      await vi.waitFor(() => expect(pieces).toHaveLength(1));
      for (let i = 1; i <= 200; i++) {
        post('presence', i);
        if (i % 40 === 0) post('edit', i / 40);
      }
      slow.resolve();
      await vi.waitFor(() => expect(pieces.length).toBeGreaterThan(1));
      life.abort();
    },
    async sendDesignRoom({ data }: { data: Uint8Array }) {
      pieces.push(data);
      if (pieces.length === 1) await slow.promise;
    },
  } as unknown as Client<typeof DesignRoomService>;
  await relayDrawing(client, place, port as unknown as MessagePort, life.signal, () => false);
  expect(pieces).toHaveLength(2);
  const frames = [...roomDecoder()(pieces[1]!)];
  expect(frames.map(f => f.case === 'edit' ? f.value.number : f.value)).toEqual([1n, 2n, 3n, 4n, 5n, Uint8Array.of(200)]);
});

it.each([[Code.OutOfRange, 'file'], [Code.PermissionDenied, 'ended'], [Code.NotFound, 'ended']] as const)(
  'reports a definitive join result for code %i', async (code, kind) => {
    const port = { postMessage: vi.fn() };
    const client = {
      async *openDesignRoom() { throw new ConnectError('Refused', code); },
    } as unknown as Client<typeof DesignRoomService>;
    await relayDrawing(client, place, port as unknown as MessagePort, new AbortController().signal, () => false);
    expect(port.postMessage).toHaveBeenCalledWith({ kind });
  });

describe('a runner without a drawing engine', () => {
  let life: AbortController;
  let answer: Code | 'welcome';
  const messages: string[] = [];
  const port = { postMessage: ({ kind }: { kind: string }) => messages.push(kind) } as MessagePort;
  const client = {
    async *openDesignRoom() {
      if (answer !== 'welcome') throw new ConnectError('Refused', answer);
      yield { change: { case: 'joinId', value: 'join' } };
      yield { change: { case: 'data', value: welcome } };
    },
  } as unknown as Client<typeof DesignRoomService>;
  const open = () => relayDrawing(client, place, port, life.signal, () => false);

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['performance', 'setTimeout', 'clearTimeout'] });
    life = new AbortController();
    messages.length = 0;
    answer = Code.Unimplemented;
  });
  afterEach(() => {
    life.abort();
    vi.useRealTimers();
  });

  it('releases the file after 20 seconds of refusals and tries the room on the next opening', async () => {
    const first = open();
    await vi.advanceTimersByTimeAsync(19_999);
    expect(messages).toContain('lost');
    expect(messages).not.toContain('file');
    await vi.advanceTimersByTimeAsync(1);
    expect(messages.at(-1)).toBe('file');
    await first;
    answer = 'welcome';
    void open();
    await vi.advanceTimersByTimeAsync(0);
    expect(messages).toContain('welcome');
  });

  it('starts a fresh wait after an offline answer at the deadline', async () => {
    void open();
    await vi.advanceTimersByTimeAsync(19_999);
    answer = Code.Unavailable;
    await vi.advanceTimersByTimeAsync(30_000);
    expect(messages).not.toContain('file');
    answer = Code.Unimplemented;
    await vi.advanceTimersToNextTimerAsync();
    await vi.advanceTimersByTimeAsync(19_999);
    expect(messages).not.toContain('file');
    await vi.advanceTimersByTimeAsync(1);
    expect(messages.at(-1)).toBe('file');
  });

  it('accepts a welcome at the deadline and keeps rejoining through a long restart', async () => {
    void open();
    await vi.advanceTimersByTimeAsync(19_999);
    answer = 'welcome';
    await vi.advanceTimersByTimeAsync(1);
    expect(messages).toContain('welcome');
    answer = Code.Unimplemented;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(messages).not.toContain('file');
    answer = 'welcome';
    await vi.advanceTimersToNextTimerAsync();
    expect(messages.filter(kind => kind === 'welcome')).toHaveLength(2);
  });
});

it('hands one port to the exact editor window and origin, without the session or join ID', async () => {
  const frame = document.createElement('iframe');
  document.body.append(frame);
  const target = frame.contentWindow!;
  const post = vi.spyOn(target, 'postMessage').mockImplementation(() => {});
  const origin = 'https://editor.test:8765';
  const session = new AbortController();
  const openDesignRoom = vi.fn(async function* (_request, { signal }) {
    yield { change: { case: 'joinId', value: 'private' } };
    await new Promise(resolve => signal.addEventListener('abort', resolve, { once: true }));
  });
  vi.spyOn(sync, 'captureSession').mockReturnValue({
    signal: session.signal, clients: { designRooms: { openDesignRoom } },
  } as unknown as sync.SessionScope);
  const stop = bridgeDesignRoom(frame, place, origin + '/?lgtm_room=' + encodeURIComponent(location.origin));
  function ready(source: Window, origin: string) {
    dispatchEvent(new MessageEvent('message', { data: 'lgtm-design-ready', source, origin }));
  }
  try {
    ready(window, origin);
    ready(target, 'https://editor.test');
    expect(post).not.toHaveBeenCalled();
    ready(target, origin);
    ready(target, origin);
    expect(post).toHaveBeenCalledExactlyOnceWith('lgtm-design-port', origin, [expect.any(MessagePort)]);
    expect(openDesignRoom).toHaveBeenCalledExactlyOnceWith(place, { signal: expect.any(AbortSignal) });
    await Promise.resolve();
    session.abort();
    expect(openDesignRoom.mock.calls[0]![1].signal.aborted).toBe(true);
    post.mock.calls[0]![2][0].close();
  } finally {
    stop?.();
    frame.remove();
    vi.restoreAllMocks();
  }
});

it('shows an initial connection error and keeps the drawing details during a failed refresh', async () => {
  const life = new AbortController();
  const file = { file: 'Shop.fig' };
  let attempt = 0;
  async function* watchDesignFile() {
    if (++attempt === 2) yield { change: { case: 'all', value: { files: [file] } } };
    throw new ConnectError('network error', Code.Unavailable);
  }
  vi.spyOn(sync, 'captureSession').mockReturnValue({
    signal: life.signal, clients: { mockups: { watchDesignFile } },
  } as unknown as sync.SessionScope);
  vi.spyOn(sync, 'expireSession').mockReturnValue(false);
  const host = document.createElement('div');
  let current: ReturnType<typeof useDesignFile>;
  function Details() {
    current = useDesignFile('shop', true, true);
    return null;
  }
  try {
    render(h(Details, {}), host);
    await vi.waitFor(() => expect(current.error).toBe('network error'));
    current!.refresh();
    await vi.waitFor(() => expect(current.value).toBe(file));
    current!.refresh();
    await vi.waitFor(() => {
      expect(attempt).toBe(3);
      expect(current.pending).toBe(false);
    });
    expect(current!.value).toBe(file);
    expect(current!.error).toBeUndefined();
  } finally {
    life.abort();
    render(null, host);
    vi.restoreAllMocks();
  }
});
