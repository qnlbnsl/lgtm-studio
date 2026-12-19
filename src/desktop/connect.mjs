import { limitPermissions } from './voice-permissions.mjs';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { guardStudioNavigation } from './navigation.mjs';

// A server's website and its session cookie must share an origin. Connected
// windows get neither the Personal partition nor the Personal preload.
export function attachConnect(win, { BrowserWindow, session, shell, dialog, macMedia, attachBrowser }, ownAddress, signal) {
  const host = win.webContents;
  let remote, opening = false;
  host.ipc.handle('studio:connect', async (event, address) => {
    const trusted = () => !signal.aborted && !host.isDestroyed() && event.senderFrame &&
      event.senderFrame === host.mainFrame && ownAddress(event.senderFrame.url);
    if (!trusted() || opening || typeof address !== 'string' || address.length > 2048) return false;
    let target;
    try { target = new URL(address); } catch { return false; }
    if (!['http:', 'https:'].includes(target.protocol) || target.username || target.password ||
        target.search || target.hash || ownAddress(target.href)) return false;
    if (remote && !remote.isDestroyed()) { remote.focus(); return true; }
    opening = true;
    const matches = url => { try { return new URL(url).origin === target.origin; } catch { return false; } };
    const isolated = session.fromPartition('studio-connect-' + randomUUID(), { cache: false });
    const attachMicrophone = limitPermissions(isolated, () => remote, matches, dialog, false, macMedia);
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 12000);
    let window;
    try {
      if (!target.pathname.endsWith('/')) target.pathname += '/';
      const response = await isolated.fetch(new URL('lgtm.v1.SessionService/GetServer', target).href, {
        method: 'POST', redirect: 'error', credentials: 'omit', signal: controller.signal,
        headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' }, body: '{}',
      });
      if (!response.ok || !(await response.json()).services?.includes('lgtm.v1.ProjectService') || !trusted()) return false;
      window = new BrowserWindow({
        title: 'LGTM Studio · ' + target.origin, width: 1440, height: 900, show: false,
        webPreferences: { session: isolated, preload: join(import.meta.dirname, 'connected-browser.cjs'), contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false },
      });
      const child = window.webContents;
      attachMicrophone(child);
      const guard = contents => contents.on('page-title-updated', event => event.preventDefault());
      guard(child);
      attachBrowser(window, matches, target);
      guardStudioNavigation(child, { ownAddress: matches, shell, retry: () => {}, attachPopup: popup => guard(popup.webContents) });
      window.once('closed', () => {
        if (remote === window) {
          remote = undefined;
          if (!win.isDestroyed() && !signal.aborted) { win.show(); win.focus(); }
        }
        void isolated.clearData().catch(() => {});
      });
      await window.loadURL(target.href);
      if (!trusted() || window.isDestroyed() || !matches(child.getURL())) throw Error('Connection ended');
      remote = window;
      window.show();
      win.hide();
      return true;
    } catch {
      if (window && !window.isDestroyed()) window.destroy();
      return false;
    } finally {
      clearTimeout(timeout);
      opening = false;
    }
  });
  signal.addEventListener('abort', () => { if (remote && !remote.isDestroyed()) remote.destroy(); }, { once: true });
}
