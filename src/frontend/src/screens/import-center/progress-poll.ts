import type { SessionScope } from '../../server/sync';
import { CAPS, estimateOf, offeredComponents } from './extras-model';
import type { Estimate } from './progress-scope';

type Clients = SessionScope['clients'];

// The board changes on every poll. The confirmed Extras inventory stays
// pinned for this project and session. Retry a missing inventory next time.
export function progressReader(projectId: string, clients: {
  work: Pick<Clients['work'], 'getImportProgress'>;
  requests: Pick<Clients['requests'], 'getImportExtrasInventory'>;
}) {
  let estimates: Estimate[] | undefined;
  return async (signal: AbortSignal) => {
    const options = { signal, timeoutMs: 15000 };
    const [response, components] = await Promise.all([
      clients.work.getImportProgress({ projectId }, options),
      estimates ? undefined : clients.requests.getImportExtrasInventory({ projectId }, options).then(offeredComponents, () => undefined),
    ]);
    if (components) {
      estimates = components.flatMap(c => CAPS.flatMap((cap): Estimate[] => {
        const range = estimateOf(c[cap]);
        return range ? [{ kind: cap === 'tests' ? 'tests' : 'interface', component: c.path, low: range.low, high: range.high }] : [];
      }));
    }
    return { response, estimates: estimates ?? [] };
  };
}

// Browser observations do not publish a board event. Schedule the next
// read only after the previous one settles, including after a transient error.
export function pollProgress<T>(read: (signal: AbortSignal) => Promise<T>, accept: (value: T) => void, delay = 5000) {
  const controller = new AbortController();
  const { signal } = controller;
  let timer: ReturnType<typeof setTimeout>;
  const refresh = async () => {
    try {
      const value = await read(signal);
      if (!signal.aborted) accept(value);
    } catch {
      // Keep the last complete snapshot while the connection recovers.
    } finally {
      if (!signal.aborted) timer = setTimeout(refresh, delay);
    }
  };
  void refresh();
  return () => { controller.abort(); clearTimeout(timer); };
}
