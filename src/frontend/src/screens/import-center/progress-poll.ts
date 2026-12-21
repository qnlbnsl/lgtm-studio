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
