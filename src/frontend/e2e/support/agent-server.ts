import { execFile } from 'node:child_process';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { createServer, type IncomingMessage, type RequestListener, type ServerResponse } from 'node:http';
import { createSecureServer, type Http2ServerRequest, type Http2ServerResponse, type Http2Session } from 'node:http2';
import { createRequire } from 'node:module';
import type { Socket } from 'node:net';
import { tmpdir } from 'node:os';
import { isAbsolute, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { clone, create, equals, fromBinary, toBinary, type DescMessage, type DescMethodServerStreaming, type DescMethodUnary, type MessageInitShape, type MessageShape } from '@bufbuild/protobuf';
import { Code, ConnectError, cors, createContextKey, createContextValues, type ConnectRouter, type ContextValues, type HandlerContext } from '@connectrpc/connect';
import preact from '@preact/preset-vite';
import { build, type Plugin } from 'vite';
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

interface UnaryReceipt {
  procedure: string;
  body: Uint8Array;
  response: Uint8Array;
}

interface UnaryState {
  receipts: Map<string, UnaryReceipt>;
  settlements: Map<string, Promise<void>>;
}

const unaryState = createContextKey<UnaryState | undefined>(undefined);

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

export async function serveAgentProbe(entry: string, plugins: Plugin[] = []): Promise<{ origin: string; stop(): Promise<void> }> {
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
      publicDir: resolve(frontend, 'assets/public'),
      resolve: { alias: {
        '@mock/css/tokens.css?url': resolve(frontend, 'src/css/tokens.css?url'),
        '@mock/vendor/workflow-contracts.js': resolve(frontend, 'assets/workflow-contracts.js'),
      } },
      plugins: [
        preact(),
        ...plugins,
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

/** Makes a self-signed loopback pair in a new temporary folder, with the command of `ownCertificate` in `vite.config.ts`. */
async function loopbackCertificate(): Promise<{ key: Buffer; cert: Buffer }> {
  const directory = await mkdtemp(join(tmpdir(), 'lgtm-agent-tls-'));
  try {
    const key = join(directory, 'key.pem');
    const cert = join(directory, 'cert.pem');
    await promisify(execFile)('openssl', ['req', '-x509', '-newkey', 'ec', '-pkeyopt', 'ec_paramgen_curve:prime256v1', '-nodes',
      '-days', '1', '-subj', '/CN=LGTM Studio fixture', '-addext', 'subjectAltName=DNS:localhost,IP:127.0.0.1',
      '-keyout', key, '-out', cert]);
    return { key: await readFile(key), cert: await readFile(cert) };
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
}

/**
 * Serves only the caller's fixture routes, on a system-selected loopback port.
 * With `tls`, the peer speaks HTTPS and offers HTTP/2 beside HTTP/1.1, as the stack's HTTPS listener does.
 * `versions` records the HTTP version of every request that reached the peer.
 */
export async function serveAgentServer({ pageOrigin, routes, tls = false }: {
  pageOrigin: string;
  routes: (router: ConnectRouter) => void;
  tls?: boolean;
}): Promise<{ origin: string; versions: string[]; stop(): Promise<void> }> {
  const state: UnaryState = { receipts: new Map(), settlements: new Map() };
  const versions: string[] = [];
  const handler = connectNodeAdapter({
    routes,
    contextValues: (request) => createContextValues()
      .set(disconnect, () => { request.socket.destroy(); })
      .set(unaryState, state),
  });
  // The HTTP/2 compatibility API offers the same calls that the plain server's request and response offer here.
  const listener = (incoming: IncomingMessage | Http2ServerRequest, outgoing: ServerResponse | Http2ServerResponse) => {
    const request = incoming as IncomingMessage;
    const response = outgoing as ServerResponse;
    versions.push(request.httpVersion);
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
  };
  let server: ReturnType<typeof createServer> | ReturnType<typeof createSecureServer>;
  let stop: () => Promise<void>;
  if (tls) {
    const sessions = new Set<Http2Session>();
    const secure = createSecureServer({ ...await loopbackCertificate(), allowHTTP1: true }, listener);
    const sockets = new Set<Socket>();
    secure.on('session', (session) => {
      sessions.add(session);
      session.once('close', () => sessions.delete(session));
    });
    secure.on('secureConnection', (socket) => {
      sockets.add(socket);
      socket.once('close', () => sockets.delete(socket));
    });
    server = secure;
    stop = () => new Promise<void>((done, fail) => {
      secure.close((error) => error ? fail(error) : done());
      for (const session of sessions) session.destroy();
      for (const socket of sockets) socket.destroy();
    });
  } else {
    const plain = createServer(listener);
    server = plain;
    stop = () => new Promise<void>((done, fail) => {
      plain.close((error) => error ? fail(error) : done());
      plain.closeAllConnections();
    });
  }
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
  return { origin: (tls ? 'https' : 'http') + '://127.0.0.1:' + address.port, versions, stop };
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
  | { kind: 'reply' | 'commit' | 'lose'; body: MessageInitShape<O> }
  | { kind: 'refuse'; error: ConnectError }
  | { kind: 'abort' };

interface UnaryCall<I extends DescMessage, O extends DescMessage> extends RecordedCall<I> {
  aborted: boolean;
  replayed: boolean;
  reply(body: MessageInitShape<O>): boolean;
  commitReply(body: MessageInitShape<O>): boolean;
  loseReply(body: MessageInitShape<O>): boolean;
  refuse(error: ConnectError): boolean;
}

function holdUnary<I extends DescMessage, O extends DescMessage>(body: MessageShape<I>, context: HandlerContext) {
  let release!: (result: UnaryResult<O>) => boolean;
  let pending = true;
  let acceptingRelease = false;
  const requestKey = context.requestHeader.get(requestKeyHeader);
  const call: UnaryCall<I, O> = {
    body, requestKey, aborted: false, replayed: false,
    reply: (body) => release({ kind: 'reply', body }),
    commitReply: (body) => release({ kind: 'commit', body }),
    loseReply: (body) => release({ kind: 'lose', body }),
    refuse: (error) => release({ kind: 'refuse', error }),
  };
  const result = new Promise<UnaryResult<O>>((done) => {
    release = (result) => {
      if (!pending || (result.kind !== 'abort' && (!acceptingRelease || context.signal.aborted))) return false;
      pending = false;
      done(result);
      return true;
    };
  });
  const abort = () => { call.aborted = release({ kind: 'abort' }); };
  if (context.signal.aborted) abort();
  else context.signal.addEventListener('abort', abort, { once: true });
  return {
    call,
    open: () => { acceptingRelease = true; },
    result: result.finally(() => context.signal.removeEventListener('abort', abort)),
  };
}

/** Holds replies until released and keeps receipts for calls marked as committed. */
export function controlledAgentUnary<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>) {
  const calls: UnaryCall<I, O>[] = [];
  const procedure = method.parent.typeName + '/' + method.name;
  return {
    calls,
    register(router: ConnectRouter) {
      router.rpc(method, async (body, context) => {
        const state = context.values.get(unaryState);
        if (!state) throw new ConnectError('The fixture call has no loopback connection.', Code.Internal);
        const { receipts, settlements } = state;
        const held = holdUnary<I, O>(clone(method.input, body), context);
        const { call } = held;
        const { requestKey } = call;
        calls.push(call);
        const settle = async () => {
          held.open();
          const receipt = requestKey ? receipts.get(requestKey) : undefined;
          if (receipt) {
            if (receipt.procedure === procedure && equals(method.input, fromBinary(method.input, receipt.body), body)) {
              call.replayed = call.reply(fromBinary(method.output, receipt.response));
            } else {
              call.refuse(new ConnectError('That request key was already used for a different request.', Code.AlreadyExists));
            }
          }
          const result = await held.result;
          if (result.kind === 'abort') throw new ConnectError('The fixture call ended.', Code.Canceled);
          if (result.kind === 'refuse') throw result.error;
          if (result.kind === 'reply') return result.body;
          if (!requestKey) throw new ConnectError('The request key is invalid.', Code.InvalidArgument);
          receipts.set(requestKey, {
            procedure,
            body: toBinary(method.input, body),
            response: toBinary(method.output, create(method.output, result.body)),
          });
          if (result.kind === 'commit') return result.body;
          context.values.get(disconnect)();
          throw new ConnectError('The fixture connection ended.', Code.Aborted);
        };
        if (!requestKey) return settle();

        // The next call waits for settlement even if the current call refuses or loses its connection.
        const previous = settlements.get(requestKey);
        const result = previous ? previous.then(settle) : settle();
        const settled = result.then(() => {}, () => {});
        settlements.set(requestKey, settled);
        try {
          return await result;
        } finally {
          if (settlements.get(requestKey) === settled) settlements.delete(requestKey);
        }
      });
    },
  };
}
