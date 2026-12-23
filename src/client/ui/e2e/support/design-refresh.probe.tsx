import { render } from 'preact';
import { useMockups } from '../../src/server/mockups';

type Snapshot = number | Error;
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}
const pending = deferred<Snapshot>();
const afterFailure = deferred<number>();
const signals: AbortSignal[] = [];

const snapshot = (value: number) => ({ change: { case: 'all', value: { states: [{ revision: value }] } } });
const designWatchScope = {
  signal: new AbortController().signal,
  clients: { mockups: {
    async *watchMockups(_: unknown, { signal }: { signal: AbortSignal }) {
      signals.push(signal);
      const watchedRevision = signals.length === 1 ? 2 : await (signals.length === 2 ? pending.promise : afterFailure.promise);
      if (watchedRevision instanceof Error) throw watchedRevision;
      yield snapshot(watchedRevision);
      await new Promise<void>((resolve) => {
        if (signal.aborted) resolve();
        else signal.addEventListener('abort', () => resolve(), { once: true });
      });
    },
  } },
};

const designWatch = {
  firstAborted: () => signals[0]?.aborted,
  fail: () => pending.resolve(new Error('The design read failed.')),
  record: afterFailure.resolve,
};
declare global {
  interface Window { designWatch: typeof designWatch; designWatchScope: typeof designWatchScope }
}
Object.assign(window, { designWatch, designWatchScope });

function Probe() {
  const state = useMockups({ projectId: 'project' }, true);
  const refresh = state as typeof state & { refresh?: () => void; pending?: boolean };
  return <>
    <button type="button" onClick={() => refresh.refresh?.()}>Refresh</button>
    <div data-testid="snapshot">{state.value?.revision}</div>
    {refresh.pending && <p role="status">Pending</p>}
    {state.error && <p role="alert">{state.error}</p>}
  </>;
}
render(<Probe />, document.body);
