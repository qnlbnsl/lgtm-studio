import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import { createServer, type IncomingMessage, type RequestListener } from 'node:http';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { clone, create, equals, type DescMessage, type DescMethodServerStreaming, type DescMethodUnary, type MessageInitShape, type MessageShape } from '@bufbuild/protobuf';
import { Code, ConnectError, cors, createContextKey, createContextValues, type ConnectRouter, type ContextValues, type HandlerContext } from '@connectrpc/connect';
import preact from '@preact/preset-vite';
import { build } from 'vite';
import { controlledWatch, serveWebsite } from './repository-server';

const frontend = fileURLToPath(new URL('../../', import.meta.url));
const requireFromMock = createRequire(resolve(frontend, '../mock-server/package.json'));
const { connectNodeAdapter } = requireFromMock('@connectrpc/connect-node') as {
  connectNodeAdapter(options: {
    routes: (router: ConnectRouter) => void;
    contextValues: (request: IncomingMessage) => ContextValues;
  }): RequestListener;
};
const disconnect = createContextKey<() => void>(() => {
  throw new Error('The fixture call has no loopback connection.');
});
const requestKeyHeader = 'Lgtm-Request-Key';

export function holdDelivery<T>(deliver: (frame: T) => boolean, frame: T): { release(): boolean } {
  let held = true;
  return {
    release() {
      if (!held) return false;
      held = false;
      return deliver(frame);
    },
  };
}

export async function serveAgentProbe(entry: string): Promise<{ origin: string; stop(): Promise<void> }> {
  const directory = await mkdtemp(join(tmpdir(), 'lgtm-agent-probe-'));
  const cleanup = () => rm(directory, { recursive: true, force: true });
  const outDir = join(directory, 'dist');
  try {
    await writeFile(join(directory, 'index.html'), '<!doctype html><body><script type="module" src="/probe-entry.ts"></script></body>');
    await build({
      root: directory,
      configFile: false,
      envDir: false,
      cacheDir: join(directory, 'vite-cache'),
      define: { 'import.meta.env.VITE_LGTM_SERVER': '""' },
      resolve: { alias: { '@mock': resolve(frontend, '../../design/mock') } },
      plugins: [
        preact(),
        {
          name: 'lgtm-agent-probe',
          enforce: 'pre',
          async resolveId(source, importer) {
            if (source === '/probe-entry.ts') return resolve(entry);
            if (!importer || source.startsWith('.') || source.startsWith('\0') || isAbsolute(source)) return;
            // A disposable test entry may be outside the frontend package.
            return await this.resolve(source, importer, { skipSelf: true })
              ?? await this.resolve(source, join(frontend, 'index.html'), { skipSelf: true });
          },
        },
      ],
      build: { outDir },
      logLevel: 'error',
    });
    const website = await serveWebsite(outDir);
    return {
      origin: website.origin,
      async stop() {
        try { await website.stop(); } finally { await cleanup(); }
      },
    };
  } catch (error) {
    await cleanup();
    throw error;
  }
}

/** Serves only the caller's fixture routes, on a system-selected loopback port. */
export async function serveAgentServer({ pageOrigin, routes }: {
  pageOrigin: string;
  routes: (router: ConnectRouter) => void;
}): Promise<{ origin: string; stop(): Promise<void> }> {
  const handler = connectNodeAdapter({
    routes,
    contextValues: (request) => createContextValues().set(disconnect, () => { request.socket.destroy(); }),
  });
  const server = createServer((request, response) => {
    if (request.headers.origin === pageOrigin) {
      response.setHeader('Access-Control-Allow-Origin', pageOrigin);
      response.setHeader('Access-Control-Allow-Credentials', 'true');
      response.setHeader('Access-Control-Expose-Headers', cors.exposedHeaders.join(', '));
      response.setHeader('Vary', 'Origin');
      if (request.method === 'OPTIONS') {
        response.setHeader('Access-Control-Allow-Methods', cors.allowedMethods.join(', '));
        response.setHeader('Access-Control-Allow-Headers', [...cors.allowedHeaders, requestKeyHeader].join(', '));
        response.writeHead(204).end();
        return;
      }
    }
    handler(request, response);
  });
  const stop = () => new Promise<void>((done, fail) => {
    server.close((error) => error ? fail(error) : done());
    server.closeAllConnections();
  });
  await new Promise<void>((done, fail) => {
    server.once('error', fail);
    server.listen(0, '127.0.0.1', () => {
      server.off('error', fail);
      done();
    });
  });
  const address = server.address();
  if (!address || typeof address === 'string' || address.port === 8787) {
    await stop();
    throw new Error('The fixture needs a free loopback port.');
  }
  return { origin: 'http://127.0.0.1:' + address.port, stop };
}

interface RecordedCall<I extends DescMessage> {
  body: MessageShape<I>;
  requestKey: string | null;
}

/** Records each request and gives each stream its own frames and abort state. */
export function controlledAgentWatch<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>) {
  const watch = controlledWatch<MessageInitShape<O>>();
  const calls: RecordedCall<I>[] = [];
  return {
    calls,
    attempts: watch.attempts,
    register(router: ConnectRouter) {
      router.rpc(method, (body, context) => {
        calls.push({ body, requestKey: context.requestHeader.get(requestKeyHeader) });
        return watch.read(context.signal);
      });
    },
  };
}

type UnaryResult<O extends DescMessage> =
  | { kind: 'reply' | 'lose'; body: MessageInitShape<O> }
  | { kind: 'refuse'; error: ConnectError }
  | { kind: 'abort' };

interface UnaryCall<I extends DescMessage, O extends DescMessage> extends RecordedCall<I> {
  aborted: boolean;
  replayed: boolean;
  reply(body: MessageInitShape<O>): boolean;
  loseReply(body: MessageInitShape<O>): boolean;
  refuse(error: ConnectError): boolean;
}

function holdUnary<I extends DescMessage, O extends DescMessage>(body: MessageShape<I>, context: HandlerContext) {
  let release!: (result: UnaryResult<O>) => boolean;
  let pending = true;
  const requestKey = context.requestHeader.get(requestKeyHeader);
  const call: UnaryCall<I, O> = {
    body, requestKey, aborted: false, replayed: false,
    reply: (body) => release({ kind: 'reply', body }),
    loseReply: (body) => release({ kind: 'lose', body }),
    refuse: (error) => release({ kind: 'refuse', error }),
  };
  const result = new Promise<UnaryResult<O>>((done) => {
    release = (result) => {
      if (!pending || (context.signal.aborted && result.kind !== 'abort')) return false;
      pending = false;
      done(result);
      return true;
    };
  });
  const abort = () => { call.aborted = release({ kind: 'abort' }); };
  if (context.signal.aborted) abort();
  else context.signal.addEventListener('abort', abort, { once: true });
  return { call, result: result.finally(() => context.signal.removeEventListener('abort', abort)) };
}

/** Holds replies until released and keeps committed replies whose connection was lost. */
export function controlledAgentUnary<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>) {
  const calls: UnaryCall<I, O>[] = [];
  const receipts = new Map<string, { body: MessageShape<I>; response: MessageShape<O> }>();
  return {
    calls,
    register(router: ConnectRouter) {
      router.rpc(method, async (body, context) => {
        const held = holdUnary<I, O>(clone(method.input, body), context);
        const { call } = held;
        calls.push(call);
        const receipt = call.requestKey === null ? undefined : receipts.get(call.requestKey);
        if (receipt) {
          if (equals(method.input, receipt.body, body)) {
            call.replayed = call.reply(receipt.response);
          } else {
            call.refuse(new ConnectError('That request key was already used for a different request.', Code.AlreadyExists));
          }
        }
        const result = await held.result;
        if (result.kind === 'abort') throw new ConnectError('The fixture call ended.', Code.Canceled);
        if (result.kind === 'refuse') throw result.error;
        if (result.kind === 'reply') return result.body;
        if (!call.requestKey) throw new ConnectError('The request key is invalid.', Code.InvalidArgument);
        receipts.set(call.requestKey, { body, response: clone(method.output, create(method.output, result.body)) });
        context.values.get(disconnect)();
        throw new ConnectError('The fixture connection ended.', Code.Aborted);
      });
    },
  };
}
