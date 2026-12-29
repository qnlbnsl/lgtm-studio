import type { DescMethod } from '@bufbuild/protobuf';
import { createConnectRouter, Code, ConnectError } from '@connectrpc/connect';
import { installFrames } from './frames';
import { prepare } from './bootstrap';
import type { StudioServer } from '../../../client/ui/e2e/support/studio/server';
export { StudioServer } from '../../../client/ui/e2e/support/studio/server';
export { prepare };
export const emptyWatches: string[] = [];
export const gaps: string[] = [];
export function gap(name: string) {
  Object.assign(window, { mockups: { ...(window as any).mockups, gaps, emptyWatches } });
  if (gaps.includes(name)) return;
  gaps.push(name);
  console.error('Mockup gap: ' + name);
  let panel = document.getElementById('mockup-gaps');
  if (!panel) {
    panel = document.createElement('aside'); panel.id = 'mockup-gaps';
    panel.style.cssText = 'position:fixed;bottom:8px;right:8px;z-index:99999;max-width:520px;padding:12px;background:#fff4cf;color:#3b2700;border:2px solid #885b00;white-space:pre-wrap;font:13px monospace';
    document.body.append(panel);
  }
  panel.textContent = 'Unanswered preview calls\n' + gaps.join('\n');
}
async function* body(request: Request) {
  if (!request.body) return;
  const reader = request.body.getReader();
  try { for (;;) { const next = await reader.read(); if (next.done) return; yield next.value; } }
  finally { reader.releaseLock(); }
}
const wrappedFeeds = new WeakSet<StudioServer>();
export function connect(server: StudioServer) {
  installFrames();
  // These are TypeScript-private fields of the unchanged fixture, not product code.
  const fixture = server as unknown as {
    records: Map<string, object[]>;
    feed: (method: DescMethod, request: any, signal: AbortSignal) => AsyncIterable<object>;
  };
  emptyWatches.splice(0, emptyWatches.length, ...[...fixture.records].filter(([, records]) => records.length === 0).map(([name]) => name));
  if (!wrappedFeeds.has(server)) {
    const feed = fixture.feed.bind(server);
    fixture.feed = async function* (method, request, signal) {
      const name = method.parent.typeName + '/' + method.name;
      if (!fixture.records.has(name)) {
        gap(name);
        throw new ConnectError('No preview records for ' + name, Code.Unimplemented);
      }
      yield* feed(method, request, signal);
    };
    wrappedFeeds.add(server);
  }
  const router = createConnectRouter({ interceptors: [next => async request => {
    const name = request.service.typeName + '/' + request.method.name;
    const report = (error: unknown) => { if (ConnectError.from(error).code === Code.Unimplemented) gap(name); throw error; };
    try {
      const response = await next(request);
      if (response.stream) {
        const messages = response.message;
        return { ...response, message: (async function* () { try { for await (const message of messages) {
          const change = (message as any).change;
          if (change?.case === 'all' && Object.values(change.value).some(value => Array.isArray(value) && value.length === 0) && !emptyWatches.includes(name)) emptyWatches.push(name);
          yield message;
        } } catch (error) { report(error); } })() };
      }
      return response;
    } catch (error) { return report(error); }
  }] }); server.routes(router);
  const handlers = new Map(router.handlers.map(handler => [handler.requestPath, handler]));
  Object.assign(window, { mockups: { gaps, emptyWatches, server, gap, now: Date.now() } });
  window.fetch = async (input, init) => {
    const request = new Request(new URL(typeof input === 'string' ? input : input instanceof URL ? input.href : input.url, location.href), input instanceof Request ? input : init);
    // Explicit init can override a supplied Request, including its body and abort signal.
    const req = input instanceof Request && init ? new Request(request, init) : request;
    const path = new URL(req.url).pathname;
    const ownAddress = new URL(req.url).origin === new URL(location.href).origin;
    const handler = ownAddress && path.startsWith('/lgtm.v1.') ? handlers.get(path) : undefined;
    if (!handler) {
      gap(ownAddress && path.startsWith('/lgtm.v1.') ? path.slice(1) : 'fetch ' + req.url);
      return new Response(JSON.stringify({ code: 'unimplemented', message: 'No preview record answers ' + path }), { status: 501, headers: { 'Content-Type': 'application/json' } });
    }
    const cancellation = new AbortController();
    const signal = AbortSignal.any([req.signal, cancellation.signal]);
    const response = await handler({ httpVersion: '2.0', method: req.method, url: req.url, header: req.headers, body: body(req), signal });
    const iterator = response.body[Symbol.asyncIterator]();
    return new Response(new ReadableStream({
      async pull(controller) { try { const next = await iterator.next(); if (next.done) controller.close(); else controller.enqueue(next.value); } catch (e) { controller.error(e); } },
      async cancel() { cancellation.abort(); await iterator.return?.(); },
    }), { status: response.status, headers: response.header });
  };
  window.WebSocket = class { constructor() { gap('WebSocket/Voice'); throw new ConnectError('Voice WebSocket is unavailable in previews', Code.Unimplemented); } } as any;
}
export async function website(server: StudioServer) {
  connect(server);
  await import('../../../client/ui/src/main');
}
export { sampleFrame, installFrames } from './frames';
