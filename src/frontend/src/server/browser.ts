import { BrowserService } from '@lgtm/api/browser';
import { offers } from './api';
import { expireSession, type SessionScope } from './sync';
import { t } from '../texts';

export interface BrowserTab { id: string; title: string; url: string }
type BrowserReply = {
  error?: string; address?: string; tabs?: BrowserTab[];
  agentId?: string; tabId?: string; lease?: string; result?: string;
};
type Action = 'status' | 'connect' | 'disconnect' | 'grant' | 'run' | 'revoke';
declare global {
  interface Window {
    studioBrowserAgent?: { command(action: Action, value?: unknown): Promise<BrowserReply> };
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
  const browser = scope.clients.browser;
  const stop = new AbortController();
  const signal = AbortSignal.any([scope.signal, lifetime, stop.signal]);
  if (signal.aborted) return '';
  const { lease, error } = await browserCommand('grant', { agentId, agentName, tabId });
  if (!lease) return error || t('browser.tool.denied');
  onStop(signal, () => { void browserCommand('revoke', { lease }); });
  if (signal.aborted) return '';

  let checking = false;
  const timer = window.setInterval(async () => {
    if (checking) return;
    checking = true;
    const status = await browserCommand('status', { lease });
    checking = false;
    if (status.agentId !== agentId || status.tabId !== tabId) stop.abort();
  }, 2000);
  onStop(signal, () => clearInterval(timer));

  try {
    // Let an in-flight open return its token even after cancellation, so we can close it.
    const { token } = await browser.openBrowser({ agentId }, { timeoutMs: 8000 });
    if (!token) return t('browser.tool.failed');
    onStop(signal, () => { void browser.closeBrowser({ token }, { timeoutMs: 5000 }).catch(() => {}); });
    if (!signal.aborted) ready();
    const options = { signal, timeoutMs: 8000 };
    while (!signal.aborted) {
      const { requestId, command } = await browser.pollBrowser({ token }, options);
      if (signal.aborted || !command) continue;
      const { action, selector, text, url, delta } = command;
      const reply = await browserCommand('run', { agentId, lease, action: { action, selector, text, url, delta } });
      if (signal.aborted) break;
      const failed = reply.error || reply.result == null || new TextEncoder().encode(reply.result).length > 48 * 1024;
      await browser.answerBrowser({
        token, requestId, ...(failed ? { error: 'The browser action failed.' } : { result: reply.result }),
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
