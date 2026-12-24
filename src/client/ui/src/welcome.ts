// Whether the welcome of the first run was passed in this tab, and which of its paths the person chose.
// The welcome shows before the connection screen while no server is chosen, and as the first step of a setup that was
// opened without it. A person who changes the server chose "Studio server" already, so the connection screen shows at once.
import { desktopSite } from './desktop';
import { update, store } from './lib';

const KEY = 'lgtm:welcome-passed';
const PATH_KEY = 'lgtm:welcome-path';

/** The path that the person chose on the welcome: Personal or Studio server. */
export type WelcomePath = 'personal' | 'server';

export function welcomePassed(): boolean {
  if (store.state?.ui.welcomePassed) return true;
  // The desktop asked in an earlier window.
  if (desktopSite() === 'personal' || desktopSite() === 'server') return true;
  try { return sessionStorage.getItem(KEY) === '1'; } catch { return false; }
}

/** The path chosen on the welcome in this tab, or undefined when the tab does not know it. */
export function welcomePath(): WelcomePath | undefined {
  const kept = store.state?.ui.welcomePath;
  if (kept) return kept;
  const site = desktopSite();
  if (site === 'personal' || site === 'server') return site;
  try {
    const path = sessionStorage.getItem(PATH_KEY);
    return path === 'personal' || path === 'server' ? path : undefined;
  } catch { return undefined; }
}

export function passWelcome(path?: WelcomePath): void {
  try {
    sessionStorage.setItem(KEY, '1');
    if (path) sessionStorage.setItem(PATH_KEY, path);
  } catch { /* A private window keeps nothing. */ }
  // A probe page may run without the website's store, and then nothing draws the welcome.
  if (store.state?.ui) update((s) => { s.ui.welcomePassed = true; if (path) s.ui.welcomePath = path; });
}
