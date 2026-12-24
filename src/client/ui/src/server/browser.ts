import { BrowserService, type BrowserCommand } from '@lgtm/api/browser';
import { go, parseRoute } from '../lib';
import { offers } from './api';
import { expireSession, type SessionScope } from './sync';
import { t } from '../texts';

export interface BrowserTab { id: string; title: string; url: string }
type BrowserReply = {
  local?: boolean; remembered?: number; error?: string; address?: string; tabs?: BrowserTab[];
  agentId?: string; tabId?: string; lease?: string; result?: string;
};
type Action = 'open' | 'forget' | 'trust-local' | 'status' | 'connect' | 'disconnect' | 'grant' | 'run' | 'revoke';
declare global {
  interface Window {
    studioBrowserAgent?: { canOpen?: boolean; connected?: boolean; command(action: Action, value?: unknown): Promise<BrowserReply> };
  }
}

export const browserToolOffered = () => !!window.studioBrowserAgent && offers(BrowserService.typeName);

export async function browserCommand(action: Action, value?: unknown): Promise<BrowserReply> {
  try {
    const reply = await window.studioBrowserAgent?.command(action, value);
    if (reply) return reply;
  } catch { /* Never display an exception from the desktop bridge. */ }
  return { error: t('browser.tool.unavailable') };
}

// A late grant or open reply still needs to be released if the chat has already closed.
function onStop(signal: AbortSignal, release: () => void) {
  if (signal.aborted) release();
  else signal.addEventListener('abort', release, { once: true });
}

// Keep the desktop lease out of server requests and the server token out of desktop calls.
// Neither can use a command to change the agent or the target chosen in this chat.
export async function shareBrowser(scope: SessionScope, agentId: string, agentName: string, tabId: string,
  lifetime: AbortSignal, ready: () => void): Promise<string> {
  const signal = AbortSignal.any([scope.signal, lifetime]);
  if (signal.aborted) return '';
  const { lease, error } = await browserCommand('grant', { agentId, agentName, tabId });
  if (!lease) return error || t('browser.tool.denied');
  return relay(scope, signal, agentId, agentName, tabId, lease, ready);
}

// Only a visible lead can listen. Focusing Browser can replace the original
// chat component on a narrow screen. In that case the tab owns the lease
// until the owner leaves that browser view or stops sharing.
export function listenForTabs(scope: SessionScope, agentId: string, name: string, route: string,
  changed: (tab?: BrowserTab) => void) {
  const life = new AbortController();
  let detached = false, focusing = false;
  const signal = AbortSignal.any([scope.signal, life.signal]);
  const stop = () => life.abort();
  const leave = () => { if (detached && parseRoute().path !== route) stop(); };
  window.addEventListener('hashchange', leave, { signal });
  window.addEventListener('pagehide', stop, { signal });
  const focus = () => {
    if (signal.aborted) return;
    focusing = parseRoute().path !== route;
    go(route);
    window.setTimeout(() => { focusing = false; }, 500);
  };
  const start = async () => {
    if (signal.aborted || detached) return;
    await relay(scope, signal, agentId, name, 'studio', undefined, () => {}, {
      focus, changed(tab) { if (!detached) changed(tab); },
    });
    if (!detached) changed();
    if (!signal.aborted && !detached) window.setTimeout(() => void start(), 3000);
    else stop();
  };
  void start();
  return {
    stop,
    unmount() {
      if (focusing && parseRoute().path === route) detached = true;
      else stop();
    },
  };
}

type TabListener = { focus: () => void; changed: (tab?: BrowserTab) => void };

async function relay(scope: SessionScope, lifetime: AbortSignal, agentId: string, agentName: string, tabId: string,
  initial: string | undefined, ready: () => void, listener?: TabListener): Promise<string> {
  const browser = scope.clients.browser;
  const stop = new AbortController();
  const signal = AbortSignal.any([lifetime, stop.signal]);
  let lease = initial, opening: string | undefined;
  onStop(signal, () => {
    if (lease || opening) void browserCommand('revoke', { ...(lease && { lease }), ...(opening && { pending: opening }) });
  });
  if (signal.aborted) return '';

  let checking = false;
  const timer = window.setInterval(async () => {
    if (checking || !lease || opening) return;
    checking = true;
    const current = lease;
    const status = await browserCommand('status', { lease });
    checking = false;
    if (current === lease && !opening && (status.agentId !== agentId || status.tabId !== tabId)) stop.abort();
  }, 2000);
  onStop(signal, () => clearInterval(timer));

  async function run(requestId: string, command: BrowserCommand): Promise<BrowserReply> {
    const { action, selector, text, url, delta } = command;
    if (action !== 'open') {
      if (!lease) return { error: t('browser.tool.denied') };
      return browserCommand('run', { agentId, lease, action: { action, selector, text, url, delta } });
    }
    if (!listener || document.visibilityState !== 'visible') return { error: t('server.browser.relay.open_the_lead_conversation_in_studio') };
    const focus = command.focus !== false;
    opening = requestId;
    if (focus) listener.focus();
    const reply = await browserCommand('open', { agentId, agentName, lease, url, focus, pending: requestId });
    opening = undefined;
    lease = reply.lease;
    if (signal.aborted) {
      if (lease) void browserCommand('revoke', { lease });
      return {};
    }
    listener.changed(lease ? { id: 'studio', title: '', url } : undefined);
    return lease ? { result: t('server.browser.relay.the_studio_browser_is_ready_read') } : reply;
  }

  try {
    const { token } = listener ? await browser.listenBrowser({ agentId }, { timeoutMs: 8000 }) :
      await browser.openBrowser({ agentId }, { timeoutMs: 8000 });
    if (!token) return t('browser.tool.failed');
    onStop(signal, () => { void browser.closeBrowser({ token }, { timeoutMs: 5000 }).catch(() => {}); });
    if (!signal.aborted) ready();
    const options = { signal, timeoutMs: 8000 };
    while (!signal.aborted) {
      const { requestId, command } = await browser.pollBrowser({ token }, options);
      if (signal.aborted || !command) continue;
      // While a native confirmation is open keep polling to renew the
      // server lease. Only one command can be in flight per conversation.
      const reply = run(requestId, command);
      let renewal: Promise<void> | undefined;
      const keepAlive = window.setInterval(() => {
        if (!renewal) renewal = browser.pollBrowser({ token }, options).then(() => { renewal = undefined; }, () => stop.abort());
      }, 6000);
      let response: BrowserReply;
      try { response = await reply; }
      finally { clearInterval(keepAlive); }
      await renewal;
      if (signal.aborted) break;
      const failed = response.error || response.result == null || new TextEncoder().encode(response.result).length > 48 * 1024;
      await browser.answerBrowser({
        token, requestId, ...(failed ? { error: listener ? response.error || t('server.browser.relay.the_browser_action_failed') : t('server.browser.relay.the_browser_action_failed') } : { result: response.result }),
      }, options);
    }
    return t('browser.tool.ended');
  } catch (e) {
    if (!signal.aborted) expireSession(scope, e);
    return t(signal.aborted ? 'browser.tool.ended' : 'browser.tool.failed');
  } finally {
    stop.abort();
  }
}
