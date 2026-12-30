import { create, fromBinary, toBinary, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, type Client } from '@connectrpc/connect';
import { DesignRoomFrameSchema, DesignRoomService } from '@lgtm/api/design_room';
import type { MockupPlace } from './mockups';

const fileWaitMs = 20_000;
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
  const closed = new AbortController();
  const signal = AbortSignal.any([life, closed.signal]);
  let delay = 300;
  let joined = false;
  let unsupportedSince: number | undefined;
  for (let epoch = 1; !signal.aborted; epoch++) {
    const attempt = new AbortController();
    const active = AbortSignal.any([signal, attempt.signal]);
    const decode = roomDecoder();
    let joinId = '';
    let welcome = false;
    let sequence = 0n;
    let queued = 0;
    const queue: Uint8Array[] = [];
    let presence: Uint8Array | undefined;
    let sending = false;
    port.onmessage = async ({ data: message }) => {
      if (message?.kind === 'close') { closed.abort(); return; }
      if (!welcome || message?.epoch !== epoch || active.aborted) return;
      const { kind, number, data } = message;
      if (!(data instanceof Uint8Array) || data.length > maxFrame) return;
      if (kind !== 'sync' && kind !== 'edit' && kind !== 'stateVector' && kind !== 'presence') return;
      if ((kind === 'sync' || kind === 'edit') && typeof number !== 'bigint') return;
      try {
        const bytes = roomBytes(kind === 'sync' || kind === 'edit'
          ? { case: kind, value: { data, number } } : { case: kind, value: data });
        if (kind === 'presence') {
          queued -= presence?.length ?? 0;
          presence = bytes;
        } else queue.push(bytes);
        queued += bytes.length;
        // Back up only a bounded amount. State-vector sync will recover the rest.
        if (queued + queue.length * 64 > maxFrame + maxPiece) { attempt.abort(); return; }
        if (sending) return;
        sending = true;
        while (queued && !active.aborted) {
          const piece = new Uint8Array(Math.min(queued, maxPiece));
          let at = 0;
          while (at < piece.length) {
            const next = queue.shift() ?? presence!;
            if (next === presence) presence = undefined;
            const count = Math.min(next.length, piece.length - at);
            piece.set(next.subarray(0, count), at);
            at += count;
            // Once a frame starts, even a pointer update must finish in order.
            if (count < next.length) queue.unshift(next.subarray(count));
          }
          queued -= piece.length;
          await client.sendDesignRoom({ joinId, sequence: ++sequence, data: piece },
            { signal: active, timeoutMs: 30_000 });
        }
        sending = false;
      } catch (e) {
        if (!active.aborted) { expired(e); attempt.abort(); }
      }
    };
    let code: Code | undefined;
    try {
      for await (const { change } of client.openDesignRoom(place, { signal: active })) {
        if (active.aborted) break;
        if (!joinId && change.case === 'joinId') { joinId = change.value; continue; }
        if (!joinId || change.case !== 'data') break;
        for (const frame of decode(change.value)) {
          if (!frame.case || (!welcome && frame.case !== 'welcome') || (welcome && frame.case === 'welcome')) {
            throw new RangeError();
          }
          if (frame.case === 'welcome') { welcome = true; joined = true; delay = 300; }
          port.postMessage({ epoch, kind: frame.case, value: frame.value });
        }
      }
    } catch (e) {
      if (signal.aborted || expired(e)) return;
      code = ConnectError.from(e).code;
    } finally {
      attempt.abort();
    }
    if (signal.aborted) return;
    if (code === Code.PermissionDenied || code === Code.NotFound) {
      port.postMessage({ kind: 'ended' });
      return;
    }
    // Retry at the deadline. Only a fresh refusal can release the file,
    // and a previously joined editor may have unsent edits.
    let unsupportedFor = 0;
    if (code === Code.Unimplemented && !joined && !joinId) {
      const now = performance.now();
      unsupportedSince ??= now;
      unsupportedFor = now - unsupportedSince;
    } else {
      unsupportedSince = undefined;
    }
    if (code === Code.OutOfRange || unsupportedFor >= fileWaitMs) {
      port.postMessage({ kind: 'file' });
      return;
    }
    port.postMessage({ kind: 'lost' });
    await new Promise<void>((resolve) => {
      function done() { clearTimeout(timer); signal.removeEventListener('abort', done); resolve(); }
      const timer = setTimeout(done, Math.min(delay, Math.ceil(fileWaitMs - unsupportedFor)));
      signal.addEventListener('abort', done, { once: true });
    });
    delay = Math.min(delay * 2, 8000);
  }
}
