import { limitPermissions } from './voice-permissions.mjs';
import { join } from 'node:path';
import { randomUUID } from 'node:crypto';
import { guardStudioNavigation } from './navigation.mjs';
import { needsLoopback, openLoopback } from './loopback.mjs';
import { checkContract } from './contract.mjs';
import { limitLocalCookie } from './local-sessions.mjs';

// A server's website and its session cookie must share an origin. Connected
// windows get neither the Personal partition nor the Personal preload.
// The packaged interface opens at a loopback address and reaches the server from there, and so does
// a server at a plain HTTP network address, where Chromium offers the microphone. See loopback.mjs.
export function attachConnect(win, { BrowserWindow, session, shell, dialog, macMedia, attachBrowser, root }, ownAddress, signal) {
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
    let page = target, bridge;
    const matches = url => { try { return new URL(url).origin === page.origin; } catch { return false; } };
    const isolated = session.fromPartition('studio-connect-' + randomUUID(), { cache: false });
    const attachMicrophone = limitPermissions(isolated, () => remote, matches, dialog, false, macMedia,
      origin => bridge?.shown(origin) ?? origin);
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 12000);
    let window;
    try {
      if (!target.pathname.endsWith('/')) target.pathname += '/';
      const response = await isolated.fetch(new URL('lgtm.v1.SessionService/GetServer', target).href, {
        method: 'POST', redirect: 'error', credentials: 'omit', signal: controller.signal,
        headers: { 'Content-Type': 'application/json', 'Connect-Protocol-Version': '1' }, body: '{}',
      });
      if (!response.ok) return false;
      const server = await response.json();
      checkContract(server);
      if (!server.services?.includes('lgtm.v1.ProjectService') || !trusted()) return false;
      if (root || needsLoopback(target)) {
        bridge = openLoopback(target, { root });
        page = new URL(await bridge.local(target.href));
        // The server names its own host in what it hands the page. Those requests go to its loopback ports.
        bridge.route(isolated);
      }
      limitLocalCookie(isolated.webRequest, page);
      window = new BrowserWindow({
        title: 'LGTM Studio · ' + target.origin, width: 1440, height: 900, show: false,
        webPreferences: { session: isolated, preload: join(import.meta.dirname, 'connected-browser.cjs'), contextIsolation: true, sandbox: true, nodeIntegration: false, devTools: false,
          // The page names the server it is connected to, not the loopback address it loaded from.
          additionalArguments: bridge ? ['--studio-server=' + target.host] : [] },
      });
      const child = window.webContents;
      attachMicrophone(child);
      const guard = win => win.on('page-title-updated', event => event.preventDefault());
      guard(window);
      attachBrowser(window, matches, target, bridge?.owns);
      bridge?.frames(child);
      guardStudioNavigation(child, { ownAddress: matches, shell, retry: () => {}, attachPopup: popup => { guard(popup); bridge?.frames(popup.webContents); } });
      window.once('closed', () => {
        if (remote === window) {
          remote = undefined;
          if (!win.isDestroyed() && !signal.aborted) { win.show(); win.focus(); }
        }
        bridge?.close();
        void isolated.clearData().catch(() => {});
      });
      await window.loadURL(page.href);
      if (!trusted() || window.isDestroyed() || !matches(child.getURL())) throw Error('Connection ended');
      remote = window;
      window.show();
      win.hide();
      return true;
    } catch {
      if (window && !window.isDestroyed()) window.destroy();
      bridge?.close();
      return false;
    } finally {
      clearTimeout(timeout);
      opening = false;
    }
  });
  signal.addEventListener('abort', () => { if (remote && !remote.isDestroyed()) remote.destroy(); }, { once: true });
}
