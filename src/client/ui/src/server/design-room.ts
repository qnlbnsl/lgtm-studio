import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type Client } from '@connectrpc/connect';
import { DesignRoomFrameSchema, DesignRoomService } from '@lgtm/api/design_room';
import type { MockupPlace } from './mockups';

const maxFrame = 64 << 20;
const maxPiece = 256 << 10;

// Each direction has its own framing. A piece can end anywhere, even within a length.
export function roomDecoder() {
  const prefix = new Uint8Array(4);
  let part = prefix;
  let used = 0;
  return function* decode(data: Uint8Array) {
    while (data.length) {
      const count = Math.min(part.length - used, data.length);
      part.set(data.subarray(0, count), used);
      data = data.subarray(count);
      used += count;
      if (used !== part.length) return;
      used = 0;
      if (part === prefix) {
        const size = new DataView(prefix.buffer).getUint32(0);
        if (!size || size > maxFrame) throw new RangeError();
        part = new Uint8Array(size);
      } else {
        const frame = fromBinary(DesignRoomFrameSchema, part);
        part = prefix;
        yield frame.kind;
      }
    }
  };
}

export function roomBytes(kind: MessageInitShape<typeof DesignRoomFrameSchema>['kind']) {
  const body = toBinary(DesignRoomFrameSchema, create(DesignRoomFrameSchema, { kind }));
  if (body.length > maxFrame) throw new RangeError();
  const bytes = new Uint8Array(body.length + 4);
  new DataView(bytes.buffer).setUint32(0, body.length);
  bytes.set(body, 4);
  return bytes;
}

type RoomClient = Client<typeof DesignRoomService>;

// Only the page knows the join ID, credentials and target. Epochs discard messages
// already on the port when an old connection ends, including on file replacement.
export async function relayDrawing(client: RoomClient, place: MockupPlace, port: MessagePort, life: AbortSignal,
  expired: (error: unknown) => boolean) {
  let opened = false;
  const closed = new AbortController();
  const signal = AbortSignal.any([life, closed.signal]);
  let delay = 300;
  for (let epoch = 1; !signal.aborted; epoch++) {
    const attempt = new AbortController();
    const active = AbortSignal.any([signal, attempt.signal]);
    const decode = roomDecoder();
    let joinId = '';
    let welcome = false;
    let sequence = 0n;
    let queued = 0;
    let tail = Promise.resolve();
    port.onmessage = ({ data: message }) => {
      if (message?.kind === 'close') { closed.abort(); return; }
      if (!welcome || message?.epoch !== epoch || active.aborted) return;
      const { kind, number, data } = message;
      if (!(data instanceof Uint8Array) || data.length > maxFrame) return;
      if (kind !== 'sync' && kind !== 'edit' && kind !== 'stateVector' && kind !== 'presence') return;
      if ((kind === 'sync' || kind === 'edit') && typeof number !== 'bigint') return;
      // Back up only a bounded amount. State-vector sync will recover the rest.
      queued += data.length + 64;
      if (queued > maxFrame + maxPiece) { attempt.abort(); return; }
      tail = tail.then(async () => {
        if (active.aborted) return;
        const bytes = roomBytes(kind === 'sync' || kind === 'edit'
          ? { case: kind, value: { data, number } } : { case: kind, value: data });
        for (let at = 0; at < bytes.length; at += maxPiece) {
          active.throwIfAborted();
          await client.sendDesignRoom({ joinId, sequence: ++sequence, data: bytes.subarray(at, at + maxPiece) },
            { signal: active, timeoutMs: 30_000 });
        }
        queued -= data.length + 64;
      }).catch((e) => { if (!active.aborted) { expired(e); attempt.abort(); } });
    };
    try {
      for await (const { change } of client.openDesignRoom(place, { signal: active })) {
        if (active.aborted) break;
        if (!joinId && change.case === 'joinId') { joinId = change.value; continue; }
        if (!joinId || change.case !== 'data') break;
        for (const frame of decode(change.value)) {
          if (!frame.case || (!welcome && frame.case !== 'welcome') || (welcome && frame.case === 'welcome')) {
            throw new RangeError();
          }
          if (frame.case === 'welcome') { opened = welcome = true; delay = 300; }
          port.postMessage({ epoch, kind: frame.case, value: frame.value });
        }
      }
    } catch (e) {
      if (signal.aborted || expired(e)) return;
      const code = ConnectError.from(e).code;
      if (!opened && code === Code.Unimplemented) { port.postMessage({ kind: 'file' }); return; }
      if (code === Code.PermissionDenied || code === Code.NotFound || code === Code.Unimplemented) {
        port.postMessage({ kind: 'ended' });
        return;
      }
    } finally {
      attempt.abort();
    }
    if (signal.aborted) return;
    port.postMessage({ kind: 'lost' });
    await new Promise<void>((resolve) => {
      function done() { clearTimeout(timer); signal.removeEventListener('abort', done); resolve(); }
      const timer = setTimeout(done, delay);
      signal.addEventListener('abort', done, { once: true });
    });
    delay = Math.min(delay * 2, 8000);
  }
}
