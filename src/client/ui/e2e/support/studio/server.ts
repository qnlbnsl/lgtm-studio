// A Studio server for the browser tests. It answers the contract from plain records in memory, over a real port.
//
// Every watch of the contract sends its whole list first and then each saved or removed record, so one feed answers all
// of them. A watch without records sends an empty list. A call that no test set is refused as unimplemented.
import { create, isFieldSet, type DescMethod, type DescMethodServerStreaming, type DescMethodUnary, type DescMessage, type DescService, type MessageInitShape, type MessageShape } from '@bufbuild/protobuf';
import { reflect } from '@bufbuild/protobuf/reflect';
import type { ConnectRouter, HandlerContext } from '@connectrpc/connect';
import { WEB_CONTRACT } from '@lgtm/api/revision';
import { RunnerService } from '@lgtm/api/runners';
import { SessionService, SignInResult } from '@lgtm/api/session';
import { expect, type Page } from '@playwright/test';
import { serveAgentServer } from '../agent-server';
import { serveWebsite, test } from '../repository-server';

type Watch = DescMethodServerStreaming<DescMessage, DescMessage>;
type Call = { method: string; request: unknown; key: string | null };
type Records = readonly object[];
type Listener = { send(frame: object): void; matches(record: object): boolean };

const keyOf = (method: DescMethod) => method.parent.typeName + '/' + method.name;

/** The list inside the first frame of a watch: the one repeated field of `change.all`. */
function listField(method: Watch): string {
  const change = method.output.oneofs.find((one) => one.localName === 'change');
  const all = change?.fields.find((field) => field.localName === 'all');
  if (all?.fieldKind !== 'message') throw new Error(keyOf(method) + ' sends no list.');
  const lists = all.message.fields.filter((field) => field.fieldKind === 'list');
  if (!lists[0]) throw new Error(keyOf(method) + ' sends no list.');
  return lists[0].localName;
}

/** A request that names a project, a repository or an agent receives the records of that one. */
function scopeOf(method: Watch, request: MessageShape<DescMessage>): [string, unknown][] {
  const message = reflect(method.input, request);
  return method.input.fields
    .filter((field) => field.fieldKind === 'scalar' && field.localName.endsWith('Id') && isFieldSet(request, field))
    .map((field) => [field.localName, message.get(field)]);
}

export class StudioServer {
  readonly calls: Call[] = [];
  private readonly records = new Map<string, object[]>();
  private readonly listeners = new Map<string, Set<Listener>>();
  private readonly unary = new Map<string, { method: DescMethodUnary; answer: (request: never, context: HandlerContext) => object | Promise<object> }>();
  private readonly withdrawn = new Set<string>();
  private readonly extras: ((router: ConnectRouter) => Iterable<DescMethod>)[] = [];
  private position = 0n;
  signedIn = true;

  constructor(private readonly services: readonly DescService[]) {}

  /** Replaces the records that a watch sends first. */
  set<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>, records: Records): this {
    this.records.set(keyOf(method), [...records]);
    return this;
  }

  list<T extends object>(method: DescMethod): T[] { return (this.records.get(keyOf(method)) ?? []) as T[]; }

  /** Saves one record and sends it to every open watch that it belongs to. */
  save<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>, record: { id?: string } & object): void {
    const list = this.records.get(keyOf(method)) ?? [];
    const at = list.findIndex((one) => (one as { id?: string }).id === record.id);
    if (at < 0) list.push(record); else list[at] = record;
    this.records.set(keyOf(method), list);
    this.tell(method, { case: 'saved', value: record }, record);
  }

  /** Changes some fields of a record by its id. */
  change<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>, id: string, fields: object): void {
    const old = this.list<{ id: string }>(method).find((one) => one.id === id);
    if (!old) throw new Error(`${keyOf(method)} has no record ${id}.`);
    this.save(method, { ...old, ...fields });
  }

  remove<I extends DescMessage, O extends DescMessage>(method: DescMethodServerStreaming<I, O>, id: string): void {
    const list = this.list<{ id: string }>(method);
    const old = list.find((one) => one.id === id);
    if (!old) return;
    this.records.set(keyOf(method), list.filter((one) => one !== old));
    this.tell(method, { case: 'removedId', value: id }, old);
  }

  /** Answers a call. The newest answer wins. */
  answer<I extends DescMessage, O extends DescMessage>(method: DescMethodUnary<I, O>,
    answer: (request: MessageShape<I>, context: HandlerContext) => MessageInitShape<O> | Promise<MessageInitShape<O>>): this {
    this.unary.set(keyOf(method), { method, answer: answer as never });
    return this;
  }

  /** Leaves a service out of discovery, as a server without it does. */
  withdraw(service: DescService): this { this.withdrawn.add(service.typeName); return this; }

  /** Adds handlers of a richer fixture. It returns the methods it answers, so the feeds leave them alone. */
  use(register: (router: ConnectRouter) => Iterable<DescMethod>): this { this.extras.push(register); return this; }

  callsOf(method: DescMethod): Call[] { return this.calls.filter((call) => call.method === keyOf(method)); }

  private tell(method: DescMethod, change: object, record: object): void {
    const position = { value: ++this.position };
    for (const listener of this.listeners.get(keyOf(method)) ?? []) if (listener.matches(record)) listener.send({ change, position });
  }

  private async *feed(method: Watch, request: MessageShape<DescMessage>, signal: AbortSignal): AsyncGenerator<object> {
    const scope = scopeOf(method, request);
    const matches = (record: object) => scope.every(([field, value]) => !(field in record) || (record as Record<string, unknown>)[field] === value);
    const queue: object[] = [{
      change: { case: 'all', value: { [listField(method)]: (this.records.get(keyOf(method)) ?? []).filter(matches) } }, position: { value: this.position },
    }];
    let wake = () => {};
    const listener: Listener = { matches, send: (frame) => { queue.push(frame); wake(); } };
    const listeners = this.listeners.get(keyOf(method)) ?? new Set();
    this.listeners.set(keyOf(method), listeners.add(listener));
    const stop = () => wake();
    signal.addEventListener('abort', stop, { once: true });
    try {
      while (!signal.aborted) {
        const next = queue.shift();
        if (next) yield next;
        else await new Promise<void>((resolve) => { wake = resolve; if (signal.aborted) resolve(); });
      }
    } finally {
      listeners.delete(listener);
      signal.removeEventListener('abort', stop);
    }
  }

  readonly routes = (router: ConnectRouter): void => {
    this.answer(SessionService.method.getServer, () => ({
      product: 'lgtm-studio', version: '0.0.0-test', contract: WEB_CONTRACT, signedIn: this.signedIn,
      services: this.services.map((service) => service.typeName).filter((name) => !this.withdrawn.has(name)),
    }));
    this.answer(SessionService.method.signIn, () => { this.signedIn = true; return { result: SignInResult.SIGNED_IN }; });
    this.answer(SessionService.method.signOut, () => { this.signedIn = false; return {}; });
    const taken = new Set(this.extras.flatMap((register) => [...register(router)]).map(keyOf));
    // Every server has machines, so discovery does not name their service.
    for (const service of [RunnerService, ...this.services]) for (const method of service.methods) {
      if (method.methodKind !== 'server_streaming' || taken.has(keyOf(method))) continue;
      if (!method.output.oneofs.some((one) => one.localName === 'change')) continue;
      router.rpc(method, ((request: MessageShape<DescMessage>, context: HandlerContext) => this.feed(method as Watch, request, context.signal)) as never);
    }
    for (const [key, { method }] of this.unary) {
      if (taken.has(key)) continue;
      router.rpc(method, (async (request: MessageShape<DescMessage>, context: HandlerContext) => {
        this.calls.push({ method: key, request, key: context.requestHeader.get('Lgtm-Request-Key') });
        return create(method.output, await this.unary.get(key)!.answer(request as never, context) as never);
      }) as never);
    }
  };
}

export interface StudioSite { origin: string; address: string; server: StudioServer }

/** Opens a page of the interface that is already signed in to the test server. */
export async function openStudio(page: Page, site: StudioSite, path = '/home'): Promise<void> {
  await page.goto(site.origin + '/#' + path);
  await expect(page.locator('.app')).toBeVisible();
  await expect.poll(() => page.evaluate(() => window.lgtm.store.state.server.synced)).toBe(true);
}

/** Opens another page of the interface without loading it again. */
export async function goTo(page: Page, path: string): Promise<void> {
  await page.evaluate((path) => { location.hash = path; }, path);
}

/** The part of the desktop that holds the community switch and downloads packages. */
export async function desktopAddons(page: Page, options: { on: boolean; reason?: string } = { on: true }): Promise<void> {
  await page.addInitScript((initial) => {
    // The desktop keeps the choice outside the page, so a reload finds it again.
    const saved = () => JSON.parse(sessionStorage.getItem('test:community') ?? 'null') ?? initial;
    window.studioAddons = { async command(action, value) {
      if (action === 'status') return saved();
      if (action === 'set') { sessionStorage.setItem('test:community', JSON.stringify({ on: value })); return saved(); }
      if (action === 'list') return { state: 'current', list: '{}' };
      if (action === 'package') return { gitLink: (value as { gitLink: string }).gitLink, commit: '1'.repeat(40), sha256: 'a'.repeat(64), manifest: '{}' };
      return {};
    } };
  }, options);
}

/** The interface beside one test server. `make` returns the records of the test. */
export function studioTest(make: () => StudioServer) {
  return test.extend<{ studio: StudioSite }>({
    // The test server signs its own certificate. A `use` in a shared file would reach only the first spec that a worker loads.
    ignoreHTTPSErrors: true,
    studio: async ({ page, website }, use) => {
      const web = await serveWebsite(website);
      try {
        const server = make();
        const peer = await serveAgentServer({ pageOrigin: web.origin, tls: true, routes: server.routes });
        try {
          const allowed = new Set([web.origin, peer.origin]);
          await page.route('**/*', (route) => allowed.has(new URL(route.request().url()).origin) ? route.continue() : route.abort());
          await page.addInitScript((origin) => localStorage.setItem('lgtm:server', origin), peer.origin);
          await desktopAddons(page);
          await use({ origin: web.origin, address: peer.origin, server });
        } finally {
          await peer.stop();
        }
      } finally {
        await web.stop();
      }
    },
  });
}
