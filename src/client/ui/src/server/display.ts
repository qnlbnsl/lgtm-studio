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
      open(path: string, kind?: 'editor'): Promise<string | undefined>;
      close(url: string): Promise<void>;
    };
  }
}

/** The relay path belongs to the desktop alone. Only the separate local origin can be embedded. */
export async function relayFrame(path: string, signal: AbortSignal, editor?: URL): Promise<string | undefined> {
  const bridge = window.studioFrames;
  if (!bridge || signal.aborted) return;
  try {
    const file = editor && URL.parse(editor.searchParams.get('file') ?? '');
    const key = editor?.searchParams.get('lgtm_frame');
    if (editor && (!file || file.origin !== editor.origin || !file.pathname.startsWith('/files/') ||
        !key || path !== '/frames/' + key + '/' || file.searchParams.get('lgtm_frame') !== key)) return;
    const address = editor ? await bridge.open(path, 'editor') : await bridge.open(path);
    if (!address) return;
    const close = () => void bridge.close(address).catch(() => {});
    const url = URL.parse(address);
    if (signal.aborted || !url || url.origin === location.origin || url.protocol !== 'http:' ||
        !url.hostname.endsWith('.localhost') || !url.port || address !== url.origin + '/') {
      close();
      return;
    }
    signal.addEventListener('abort', close, { once: true });
    if (file && key) {
      // OpenPencil binds Save only to a same-origin file with the frame key.
      url.searchParams.set('lgtm_frame', key);
      url.searchParams.set('file', url.origin + file.pathname + file.search);
    }
    return url.href;
  } catch { return; }
}
