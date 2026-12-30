import { Code, ConnectError, type Client } from '@connectrpc/connect';
import { DesignRoomService } from '@lgtm/api/design_room';
import { expect, it, vi } from 'vitest';
import { bridgeDesignRoom } from '../src/server/mockups';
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

it('opens a file only when the first join is unsupported', async () => {
  const port = { postMessage: vi.fn() };
  const client = {
    async *openDesignRoom() { throw new ConnectError('Unavailable', Code.Unimplemented); },
  } as unknown as Client<typeof DesignRoomService>;
  await relayDrawing(client, place, port as unknown as MessagePort, new AbortController().signal, () => false);
  expect(port.postMessage).toHaveBeenCalledWith({ kind: 'file' });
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
