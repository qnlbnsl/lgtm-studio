import { useEffect, useRef } from 'preact/hooks';
import { parseRoute } from '../lib';
import { captureSession } from '../server/sync';
import type { Attachment } from '../server/terminals';
import type { State } from '../types';
import { designPage } from './browser';

const pages = new Set('home center conversation chats board end-result status team sprint task questions message-board design agents files actions tests git settings usage machines harnesses addons skills repositories reports terminal workflow workflows'.split(' '));
const sections = new Set('screens screen file changes components data architecture browser previews import models agents harnesses machines debug general workflows settings result teams runs messages plan requests table roadmap agent-files'.split(' '));

// Only route names from the Studio vocabulary and IDs matched in the current
// workspace cross the link. Never send a URL, query, file name or DOM text.
function currentView(s: State) {
  let route;
  try { route = parseRoute(); } catch { return undefined; }
  const [area, id, tab, section] = route.parts;
  const project = area === 'p' ? s.projects.find(p => p.id === id) : undefined;
  const repo = s.repos.find(r => r.id === (area === 'r' ? id : project?.repo));
  const scoped = area === 'r' || area === 'p';
  const name = scoped ? tab || 'center' : area || 'home';
  // The deliverables of an import are its end result.
  const page = name === 'deliverables' ? 'end-result' : pages.has(name) ? name : 'other';
  // File names and agent IDs may themselves happen to be valid section names.
  const sub = page === 'design' ? designPage(route) || 'screens'
    : ['settings', 'status', 'board', 'agents', 'machines'].includes(page) ? (scoped ? section : id) : undefined;
  return { page, subpage: sub && sections.has(sub) ? sub : '', projectId: project?.id ?? '', repositoryId: repo?.id ?? '',
    width: window.innerWidth, height: window.innerHeight };
}

export type ViewTool = 'posix' | 'cmd' | undefined;

// The page report is independent of terminal writes. Configure the native
// tool only on the first launch in a new shell, never on a reconnect.
export function useSuperChatView(s: State, attachment: Attachment | undefined, share: boolean, takeCommand: (tool: ViewTool) => string | undefined) {
  const current = useRef({ s, takeCommand });
  current.current = { s, takeCommand };
  const attachId = attachment?.attachId;
  const live = attachment?.acceptsInput();
  useEffect(() => {
    const scope = captureSession();
    if (!scope || !attachment || !attachId || !live) return;
    const terminalId = attachment.terminalId;
    let stopped = false;
    let queued = false;
    let sending = false;
    let resized: ReturnType<typeof setTimeout> | undefined;
    let previous = '';
    const report = async (force = true) => {
      if (sending) { queued = true; return; }
      if (stopped || !scope.isCurrent() || !attachment.acceptsInput() || attachment.attachId !== attachId) return;
      const view = share && !document.hidden ? currentView(current.current.s) : undefined;
      const key = JSON.stringify(view ?? null);
      if (!force && previous === key) return;
      sending = true;
      let tool: ViewTool;
      try {
        const result = await scope.clients.terminals.reportTerminalView({ terminalId, attachId, ...(view && { view }) },
          { signal: scope.signal, timeoutMs: 3000 });
        previous = key;
        if (result.toolReady) tool = result.windows ? 'cmd' : 'posix';
      } catch { /* An older runner or server can still open a normal shell. */ }
      sending = false;
      if (stopped || !scope.isCurrent() || !attachment.acceptsInput() || attachment.attachId !== attachId) return;
      const command = current.current.takeCommand(tool);
      if (command && !attachment.inputStarted && !attachment.ownerShellContext?.command) attachment.write(command + '\r');
      if (queued) { queued = false; void report(false); }
    };
    const changed = () => { void report(false); };
    const resize = () => { clearTimeout(resized); resized = setTimeout(changed, 200); };
    void report();
    const timer = setInterval(() => { if (share && !document.hidden) void report(); }, 15000);
    window.addEventListener('hashchange', changed);
    window.addEventListener('resize', resize);
    document.addEventListener('visibilitychange', changed);
    return () => {
      stopped = true;
      clearInterval(timer);
      clearTimeout(resized);
      window.removeEventListener('hashchange', changed);
      window.removeEventListener('resize', resize);
      document.removeEventListener('visibilitychange', changed);
    };
  }, [attachment, attachId, live, share]);
}
