import { t } from '../texts';
// Carries the page's watches over one shared stream of the server (issue 1864).
//
// A browser keeps at most six HTTP/1.1 connections to one server, and a loopback address speaks
// HTTP/1.1. Each watch holds one connection for as long as it is open, so a page with six watches
// left the owner's calls waiting without end. When the server offers StreamService, every watch of
// this page runs on one shared stream, and the other calls keep the remaining connections.
//
// The screens do not see the difference: a watch still reads its responses from the typed client,
// ends with the server's error, and ends when its signal aborts.
import { create, fromBinary, toBinary, type DescMessage, type DescMethodStreaming, type MessageInitShape, type MessageShape } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient, type Client, type ContextValues, type StreamResponse, type Transport } from '@connectrpc/connect';
import { codeFromString } from '@connectrpc/connect/protocol-connect';
import { StreamService } from '@lgtm/api/streams';

/** How long an empty shared stream stays open, so that a screen that swaps its watches reuses it. */
const IDLE_MS = 1000;
/** The time limit of a call that starts or stops one watch. */
const CALL_MS = 6000;

interface Run {
  controller: AbortController;
  id: Promise<string>;
  openedId?: string;
}

interface Watch {
  run?: Run;
  frames: Uint8Array[];
  ended?: { error?: ConnectError };
  wake?: () => void;
}

const canceled = () => new ConnectError(t('server.shared_streams.labels.the_watch_was_canceled'), Code.Canceled);

/** Waits for a promise unless the signal aborts first. */
function unlessAborted<T>(promise: Promise<T>, signal: AbortSignal | undefined): Promise<T> {
  if (!signal) return promise;
  if (signal.aborted) return Promise.reject(canceled());
  return new Promise<T>((done, fail) => {
    const abort = () => fail(canceled());
    signal.addEventListener('abort', abort, { once: true });
    promise.then(done, fail).finally(() => signal.removeEventListener('abort', abort));
  });
}

class SharedStreams {
  private readonly client: Client<typeof StreamService>;
  private readonly watches = new Map<number, Watch>();
  private run?: Run;
  private nextId = 1;
  private idle?: ReturnType<typeof setTimeout>;

  constructor(transport: Transport) {
    this.client = createClient(StreamService, transport);
  }

  reopen(): void {
    const previous = this.run;
    this.run = undefined;
    previous?.controller.abort();
  }

  /** Opens the shared stream when none is open, and returns its run. */
  private current(): Run {
    if (this.run) return this.run;
    const controller = new AbortController();
    let named!: (id: string) => void;
    let refused!: (error: unknown) => void;
    const run: Run = { controller, id: new Promise<string>((done, fail) => { named = done; refused = fail; }) };
    // A refusal before the name reaches every waiting watch, which reports it.
    run.id.catch(() => {});
    this.run = run;
    void (async () => {
      let error: ConnectError | undefined;
      try {
        for await (const { change } of this.client.openStreams({}, { signal: controller.signal })) {
          if (change.case === 'openedId') {
            run.openedId = change.value;
            named(change.value);
          } else if (change.case === 'frame') {
            const watch = this.watches.get(change.value.watchId);
            if (watch?.run === run) {
              watch.frames.push(change.value.message);
              watch.wake?.();
            }
          } else if (change.case === 'end') {
            const watch = this.watches.get(change.value.watchId);
            if (watch?.run === run) {
              const { code, message } = change.value;
              watch.ended = code ? { error: new ConnectError(message, codeFromString(code) ?? Code.Unknown) } : {};
              watch.wake?.();
            }
          }
        }
      } catch (e) {
        error = ConnectError.from(e);
      }
      if (this.run === run) this.run = undefined;
      const end = error ?? new ConnectError(t('server.shared_streams.labels.the_shared_stream_ended'), Code.Unavailable);
      refused(end);
      for (const watch of this.watches.values()) {
        if (watch.run !== run || watch.ended) continue;
        watch.ended = { error: end };
        watch.wake?.();
      }
    })();
    return run;
  }

  /** Closes the shared stream once no watch has used it for a moment. */
  private release(): void {
    clearTimeout(this.idle);
    if (this.watches.size > 0) return;
    this.idle = setTimeout(() => {
      if (this.watches.size > 0 || !this.run) return;
      this.run.controller.abort();
      this.run = undefined;
    }, IDLE_MS);
  }

  /** Runs one Watch call on the shared stream and yields its responses. */
  async *follow<O extends DescMessage>(procedure: string, request: Uint8Array, output: O, signal: AbortSignal | undefined): AsyncGenerator<MessageShape<O>> {
    const id = this.nextId++;
    const watch: Watch = { frames: [] };
    this.watches.set(id, watch);
    clearTimeout(this.idle);
    const wake = () => watch.wake?.();
    signal?.addEventListener('abort', wake);
    let streamId: string | undefined;
    try {
      const run = watch.run = this.current();
      streamId = await unlessAborted(run.id, signal);
      try {
        await this.client.startStream({ streamId, watchId: id, procedure, request }, { signal, timeoutMs: CALL_MS });
      } catch (e) {
        // StartStream looks up the stream itself. A missing stream says
        // nothing about the file or other resource a watch wants to open.
        if (ConnectError.from(e).code !== Code.NotFound) throw e;
        if (this.run === run) this.reopen();
        throw new ConnectError(t('server.shared_streams.labels.the_shared_stream_ended'), Code.Unavailable);
      }
      for (;;) {
        if (signal?.aborted) throw canceled();
        const frame = watch.frames.shift();
        if (frame) {
          yield fromBinary(output, frame);
          continue;
        }
        if (watch.ended) {
          if (watch.ended.error) throw watch.ended.error;
          return;
        }
        await new Promise<void>((done) => { watch.wake = done; });
        watch.wake = undefined;
      }
    } finally {
      signal?.removeEventListener('abort', wake);
      this.watches.delete(id);
      // A watch that ended on the server needs no stop, and neither does one whose stream ended.
      if (streamId && !watch.ended && watch.run === this.run) {
        void this.client.stopStream({ streamId, watchId: id }, { timeoutMs: CALL_MS }).catch(() => {});
      }
      this.release();
    }
  }
}

/** A transport whose server-streaming calls share one stream while the server offers it. */
export function sharingTransport(base: Transport): { transport: Transport; enable(on: boolean): void; reopen(): void } {
  const shared = new SharedStreams(base);
  let enabled = false;
  const transport: Transport = {
    unary: (method, signal, timeoutMs, header, input, contextValues) => base.unary(method, signal, timeoutMs, header, input, contextValues),
    async stream<I extends DescMessage, O extends DescMessage>(
      method: DescMethodStreaming<I, O>,
      signal: AbortSignal | undefined,
      timeoutMs: number | undefined,
      header: HeadersInit | undefined,
      input: AsyncIterable<MessageInitShape<I>>,
      contextValues?: ContextValues,
    ): Promise<StreamResponse<I, O>> {
      if (!enabled || method.methodKind !== 'server_streaming') return base.stream(method, signal, timeoutMs, header, input, contextValues);
      let message: MessageShape<I> | undefined;
      for await (const one of input) {
        message = create(method.input, one);
        break;
      }
      const request = toBinary(method.input, message ?? create(method.input));
      return {
        stream: true, service: method.parent, method, header: new Headers(), trailer: new Headers(),
        message: shared.follow(`/${method.parent.typeName}/${method.name}`, request, method.output, signal),
      };
    },
  };
  return { transport, enable(on) { enabled = on; }, reopen() { shared.reopen(); } };
}

/** True when a discovery reply offers the shared stream. */
export const offersSharedStreams = (services: readonly string[]): boolean => services.includes(StreamService.typeName);
