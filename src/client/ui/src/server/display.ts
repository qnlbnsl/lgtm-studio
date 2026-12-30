/** A display port that has not answered after this time counts as out of reach. */
const wait = 15_000;

/** A frame does not report that its address failed, so a request finds out whether the display port answers. */
export async function displayAnswers(address: string, signal: AbortSignal): Promise<boolean> {
  try {
    await fetch(new URL('/', address), {
      mode: 'no-cors', credentials: 'omit', cache: 'no-store', referrerPolicy: 'no-referrer',
      signal: AbortSignal.any([signal, AbortSignal.timeout(wait)]),
    });
    return true;
  } catch { return false; }
}

declare global {
  interface Window {
    studioFrames?: {
      open(path: string): Promise<string | undefined>;
      close(url: string): Promise<void>;
    };
  }
}

/** The relay path belongs to the desktop alone. Only the separate local origin can be embedded. */
export async function relayFrame(path: string, signal: AbortSignal): Promise<string | undefined> {
  const bridge = window.studioFrames;
  if (!bridge || signal.aborted) return;
  try {
    const address = await bridge.open(path);
    if (!address) return;
    const close = () => void bridge.close(address).catch(() => {});
    const url = URL.parse(address);
    if (signal.aborted || !url || url.origin === location.origin || url.protocol !== 'http:' ||
        !url.hostname.endsWith('.localhost') || !url.port || address !== url.origin + '/') {
      close();
      return;
    }
    signal.addEventListener('abort', close, { once: true });
    return address;
  } catch { return; }
}
