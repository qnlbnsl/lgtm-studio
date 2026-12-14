// A single grant across all Studio windows. The short-lived handle stays
// between the approved chat and Electron; it never goes to a guest page.
import { randomUUID } from 'node:crypto';

const unavailable = { error: 'The selected browser tab is unavailable. Choose an open web page.' };
const refused = { error: 'Browser access has ended. Enable the tool again in chat.' };

export function createBrowserAccess({ dialog, chromeTabs, watchChrome, runChrome, runGuest }) {
  let grant, prompting = false;
  function revoke() {
    const old = grant;
    grant = undefined;
    if (!old) return;
    clearTimeout(old.timeout);
    old.controller.abort();
    old.notify();
  }
  function renew(selected) {
    clearTimeout(selected.timeout);
    selected.timeout = setTimeout(() => { if (grant === selected) revoke(); }, 30000);
    selected.timeout.unref();
  }

  return function attach(win, ownAddress, blocked, current, notify, visible = () => true) {
    const host = win.webContents;
    let address = '', pending, cached = [], checked = 0, version = 0;
    const mine = () => grant?.host === host ? grant : undefined;
    const revokeMine = () => { if (mine()) revoke(); };
    function reset() {
      version++;
      address = '';
      checked = 0;
      pending = undefined;
      cached = [];
      revokeMine();
    }
    function local() {
      const wc = current();
      if (!wc || wc.isDestroyed()) return;
      try {
        const url = new URL(wc.getURL());
        if (!['http:', 'https:'].includes(url.protocol) || blocked(url.href) || url.username || url.password) return;
        return { id: 'studio', url: url.origin + url.pathname, title: wc.getTitle().slice(0, 120), wc };
      } catch { return; }
    }
    function usable(active) {
      if (!active.wc) return true;
      const page = local();
      if (page?.wc !== active.wc || new URL(page.url).origin !== active.origin) {
        if (mine() === active) revoke();
        return false;
      }
      // A Studio dialog hides the native view, including while choosing a
      // tab. Keep it listed, but pause commands until it is visible again.
      return visible();
    }
    async function external(force = false) {
      if (!address) return [];
      if (!force && Date.now() - checked < 2000) return cached;
      if (!pending) {
        const epoch = version;
        const task = chromeTabs(address, blocked).then(list => {
          if (epoch !== version) return [];
          checked = Date.now();
          cached = list.map(tab => ({ ...tab, id: 'chrome:' + tab.id }));
          return cached;
        }).finally(() => { if (epoch === version) pending = undefined; });
        pending = task;
      }
      return pending;
    }
    async function status(guestOnly = false) {
      const tabs = [];
      let error;
      try { if (!guestOnly) tabs.push(...await external()); }
      catch {
        error = 'Chrome did not answer. Check its debugging address and reconnect.';
        if (mine()?.tabId.startsWith('chrome:')) revoke();
      }
      const page = local();
      if (page) tabs.unshift({ id: page.id, title: page.title, url: page.url });
      const active = mine();
      if (active && !tabs.some(t => t.id === active.tabId && new URL(t.url).origin === active.origin)) revoke();
      return { tabs, address, agentId: mine()?.agentId, tabId: mine()?.tabId, error };
    }

    async function confirm(title, detail) {
      const answer = await dialog.showMessageBox(win, { type: 'question', message: title, detail,
        buttons: ['Cancel', 'Allow'], cancelId: 0, defaultId: 0 });
      return answer.response === 1;
    }
    async function allow(value, trusted) {
      if (grant) return { error: 'Stop the current browser share before enabling another.' };
      const { tabId, agentId, agentName } = value || {};
      if (typeof agentId !== 'string' || !agentId || agentId.length > 128 || typeof agentName !== 'string') return refused;
      const find = async () => tabId === 'studio' ? local() : (await external(true)).find(tab => tab.id === tabId);
      const tab = await find();
      if (!tab || !trusted()) return unavailable;
      const origin = new URL(tab.url).origin;
      const name = agentName.replace(/[\u0000-\u001f\u202a-\u202e\u2066-\u2069]/g, ' ').slice(0, 100);
      if (!await confirm('Share ' + (tab.wc ? 'this Studio browser tab' : 'a Chrome tab') + ' at ' + origin + '?',
        'Agent: ' + name + '\nTab: ' + tab.title.slice(0, 120) +
        '\n\nThis agent can read page text, click, fill fields, scroll and navigate on this site. It can perform actions using the signed-in session. Share only a trusted test page.')) return refused;
      const latest = await find();
      if (grant || !trusted() || !latest || latest.wc !== tab.wc || latest.url !== tab.url) return unavailable;
      const selected = { host, tabId, agentId, origin, wc: tab.wc, lease: randomUUID(), controller: new AbortController(), notify };
      if (!tab.wc) {
        await watchChrome(address, tabId.slice(7), origin, blocked, selected.controller.signal, () => {
          if (grant === selected) revoke();
          else selected.controller.abort();
        });
        if (!trusted() || selected.controller.signal.aborted) {
          selected.controller.abort();
          return unavailable;
        }
      }
      grant = selected;
      renew(grant);
      notify();
      return { lease: grant.lease, agentId, tabId };
    }

    host.ipc.handle('studio:browser-agent', async (event, action, value) => {
      const epoch = version;
      const trusted = () => version === epoch && !host.isDestroyed() && event.senderFrame &&
        event.senderFrame === host.mainFrame && ownAddress(event.senderFrame.url);
      if (!trusted()) return refused;
      const active = mine();
      if (action === 'revoke') {
        if (active && (!value || active.lease === value.lease)) revoke();
        return {};
      }
      if (action === 'disconnect') {
        if (active?.tabId === 'studio') return { error: 'Stop sharing the Studio tab first.' };
        reset();
        return status();
      }
      if (action === 'status') {
        if (active && value?.lease === active.lease) renew(active);
        return status(!!active?.wc && value?.lease === active.lease);
      }
      if (action === 'run') {
        if (!active || active.lease !== value?.lease || active.agentId !== value?.agentId || active.running) return refused;
        active.running = true;
        try {
          if (!usable(active)) return unavailable;
          const args = [active.origin, blocked, value.action, active.controller.signal];
          const result = active.wc ? await runGuest(active.wc, ...args) :
            await runChrome(address, active.tabId.slice(7), ...args);
          if (!trusted() || grant !== active || !usable(active)) return refused;
          return { result };
        } catch {
          if (grant === active) usable(active);
          return { error: 'The browser action was refused or the element is unavailable.' };
        } finally { active.running = false; }
      }
      if (prompting) return refused;
      prompting = true;
      try {
        if (action === 'grant') return await allow(value, trusted);
        if (action !== 'connect' || active) return refused;
        if (typeof value !== 'string' || !/^(http:\/\/)?(127\.0\.0\.1|\[::1\]):\d{1,5}\/?$/.test(value) ||
            blocked(value.startsWith('http:') ? value : 'http://' + value)) {
          return { error: 'Use a loopback Chrome debugging address and port.' };
        }
        if (!await confirm('Connect to Chrome at ' + value + '?',
          'Studio will list open web tabs and their addresses. Use a dedicated test profile. An agent still needs separate approval for one tab.') || !trusted()) return refused;
        const list = await chromeTabs(value, blocked);
        if (!trusted()) return refused;
        reset();
        address = value;
        checked = Date.now();
        cached = list.map(tab => ({ ...tab, id: 'chrome:' + tab.id }));
        return status();
      } catch { return { error: 'Could not connect to the selected browser.' }; }
      finally { prompting = false; }
    });
    host.on('did-start-navigation', (_event, _url, inPlace, main) => { if (main && !inPlace) reset(); });
    host.on('render-process-gone', reset);
    win.once('closed', reset);
    return {
      sharing: () => !!mine()?.wc,
      stop() { if (mine()?.wc) revoke(); },
      navigating(wc, url) {
        const active = mine();
        if (active?.wc !== wc) return;
        try { if (new URL(url).origin === active.origin) return; } catch { /* revoke */ }
        revoke();
      },
    };
  };
}
