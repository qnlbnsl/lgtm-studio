// Whether the welcome of the first run was passed in this tab. The welcome shows before the connection screen
// while no server is chosen, and as the first step of a setup that was opened without it.
// A person who changes the server chose "Studio server" already, so the connection screen shows at once.
import { update, store } from './lib';

const KEY = 'lgtm:welcome-passed';

export function welcomePassed(): boolean {
  if (store.state?.ui.welcomePassed) return true;
  try { return sessionStorage.getItem(KEY) === '1'; } catch { return false; }
}

export function passWelcome(): void {
  try { sessionStorage.setItem(KEY, '1'); } catch { /* A private window keeps nothing. */ }
  // A probe page may run without the website's store, and then nothing draws the welcome.
  if (store.state?.ui) update((s) => { s.ui.welcomePassed = true; });
}
