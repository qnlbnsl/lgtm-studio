// The shared stream of StreamService for a fixture server (issue 1864). It runs each watch through
// the fixture's own routes in this process, as the real server runs it through its router.
import { fromBinary, toBinary, type DescMethodServerStreaming, type DescService, type MessageInitShape } from '@bufbuild/protobuf';
import { Code, ConnectError, createRouterTransport, type ConnectRouter } from '@connectrpc/connect';
import { createAsyncIterable } from '@connectrpc/connect/protocol';
import { codeToString } from '@connectrpc/connect/protocol-connect';
import { StreamService, type OpenStreamsResponseSchema } from '@lgtm/api/streams';

type Frame = MessageInitShape<typeof OpenStreamsResponseSchema>;

interface Shared {
  drop(): void;
  push(frame: Frame): void;
  watches: Map<number, AbortController>;
}

/** Serves StreamService over the watches that `routes` registers. */
export function sharedStreams(routes: (router: ConnectRouter) => void, services: DescService[]) {
  const inner = createRouterTransport(routes);
  const methods = new Map<string, DescMethodServerStreaming>();
  for (const service of services) {
    for (const method of service.methods) {
      if (method.methodKind === 'server_streaming') methods.set(`/${service.typeName}/${method.name}`, method);
    }
  }
  const streams = new Map<string, Shared>();
  const started: string[] = [];
  let next = 0;
  return {
    /** The procedure of each watch that the website started on a shared stream. */
    started,
    /** The number of shared streams open now. */
    open: () => streams.size,
    /** Lose the server registration before the page detects the broken connection. */
    forgetFirst() { streams.delete(streams.keys().next().value!); },
    /** Interrupt one page, including all of its active watches. */
    dropFirst() { streams.values().next().value?.drop(); },
    register(router: ConnectRouter) {
      router.rpc(StreamService.method.openStreams, async function* (_, { signal }) {
        const id = `shared-${++next}`;
        const queue: Frame[] = [];
        let wake: (() => void) | undefined;
        let dropped = false;
        const shared: Shared = { drop() { dropped = true; wake?.(); }, push(frame) { queue.push(frame); wake?.(); }, watches: new Map() };
        streams.set(id, shared);
        const abort = () => wake?.();
        signal.addEventListener('abort', abort);
        try {
          yield { change: { case: 'openedId', value: id } };
          while (!signal.aborted && !dropped) {
            const frame = queue.shift();
            if (frame) {
              yield frame;
              continue;
            }
            await new Promise<void>((done) => { wake = done; });
            wake = undefined;
          }
        } finally {
          signal.removeEventListener('abort', abort);
          streams.delete(id);
          for (const watch of shared.watches.values()) watch.abort();
        }
      });
      router.rpc(StreamService.method.startStream, ({ streamId, watchId, procedure, request }) => {
        const shared = streams.get(streamId);
        if (!shared) throw new ConnectError('The shared stream has ended.', Code.NotFound);
        const method = methods.get(procedure);
        if (!method) throw new ConnectError('The procedure is not a watch of the website.', Code.InvalidArgument);
        if (shared.watches.has(watchId)) throw new ConnectError('The watch number is in use on this shared stream.', Code.InvalidArgument);
        const controller = new AbortController();
        shared.watches.set(watchId, controller);
        started.push(procedure);
        void (async () => {
          let code = '';
          let message = '';
          try {
            const response = await inner.stream(method, controller.signal, undefined, undefined, createAsyncIterable([fromBinary(method.input, request)]));
            for await (const one of response.message) {
              shared.push({ change: { case: 'frame', value: { watchId, message: toBinary(method.output, one) } } });
            }
          } catch (e) {
            const error = ConnectError.from(e);
            code = codeToString(error.code);
            message = error.rawMessage;
          } finally {
            shared.watches.delete(watchId);
          }
          if (!controller.signal.aborted) shared.push({ change: { case: 'end', value: { watchId, code, message } } });
        })();
        return {};
      });
      router.rpc(StreamService.method.stopStream, ({ streamId, watchId }) => {
        streams.get(streamId)?.watches.get(watchId)?.abort();
        return {};
      });
    },
  };
}
