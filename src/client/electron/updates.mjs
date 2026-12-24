// Looks for a newer LGTM Studio while the desktop runs. It never installs anything by itself: the
// owner downloads a release, or restarts after the installed files changed under the running app.
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';

const RELEASES = 'https://api.github.com/repos/qnlbnsl/lgtm-studio/releases/latest';
const DOWNLOADS = 'https://github.com/qnlbnsl/lgtm-studio/releases/tag/v';
const HOUR = 60 * 60 * 1000;

const parts = version => /^\d+\.\d+\.\d+$/.test(version ?? '') ? version.split('.').map(Number) : undefined;
export function newer(version, than) {
  const a = parts(version), b = parts(than);
  if (!a || !b) return false;
  const at = a.findIndex((n, i) => n !== b[i]);
  return at >= 0 && a[at] > b[at];
}

/**
 * `changed` receives the offer each time it changes, or nothing. A deferred version stays quiet until
 * the next launch, and a newer one is offered again.
 */
export function watchUpdates({ version, appPath, fetch, signal, changed, openExternal, restart, every = 6 * HOUR }) {
  let offer, deferred, checking = false;
  async function installed() {
    try { return JSON.parse(await readFile(join(appPath, 'package.json'), 'utf8')).version; } catch { return undefined; }
  }
  async function released() {
    try {
      const reply = await fetch(RELEASES, { headers: { accept: 'application/vnd.github+json' }, credentials: 'omit',
        signal: AbortSignal.any([signal, AbortSignal.timeout(15000)]) });
      return reply.ok ? String((await reply.json()).tag_name).replace(/^v/, '') : undefined;
    } catch { return undefined; }
  }
  async function check() {
    if (checking || signal.aborted) return;
    checking = true;
    try {
      const here = await installed();
      const base = newer(here, version) ? here : version;
      const latest = await released();
      // The installed version needs no download, so its restart comes first.
      const next = base !== version ? { version: base, installed: true } : newer(latest, version) ? { version: latest, installed: false } : undefined;
      if (signal.aborted || next?.version === deferred || (next?.version === offer?.version && next?.installed === offer?.installed)) return;
      offer = next;
      changed(offer);
    } finally { checking = false; }
  }
  const timer = setInterval(check, every);
  timer.unref?.();
  signal.addEventListener('abort', () => clearInterval(timer), { once: true });
  void check();
  return {
    check,
    get offer() { return offer; },
    /** Restarts into the installed version, or opens the page of the release in the owner's browser. */
    async accept() {
      if (offer?.installed) await restart();
      else if (offer) await openExternal(DOWNLOADS + offer.version);
    },
    later() {
      deferred = offer?.version;
      offer = undefined;
      changed(offer);
    },
  };
}
