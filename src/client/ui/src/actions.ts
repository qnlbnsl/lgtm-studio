import { errorText } from './live/reads';
import * as server from './server/sync';
import { RequestState } from '@lgtm/api/requests';
import * as serverActions from './server/agent-actions';
import { currentRequest, permissionLevel, questionAnswer, readAnswer, type QuestionReply } from './server/requests';
// What the screens do: notices, dialogs, answers, preferences and signing in.
import { store, update, uid, remember, go, MIN } from './lib';
import {
  teamOf, agentLabel, tasksOfSprint, teamName, } from './data';
import type { DialogState, Id, Prefs, State } from './types';
import { t as tx } from './texts';
import { normalizeTerminalFontName, terminalFontStack } from './font-preferences';

const S = () => store.state;


// ---- notices and dialogs -----------------------------------------------------
export function toast(error: unknown, tone = 'ok', fallback?: string): void {
  const text = errorText(error, fallback);
  if (!text) return;
  const id = uid('toast');
  const workspace = S();
  update((s) => { s.toasts.push({ id, text, tone }); });
  setTimeout(() => {
    if (S() === workspace) update((s) => { s.toasts = s.toasts.filter((t) => t.id !== id); });
  }, 3600);
}
export const NOT_CONNECTED = tx('actions.not_connected');
export function openDialog(dialog: DialogState): void { update((s) => { s.dialog = dialog; }); }
/** A dialog that another one opened for one step, such as a sign-in, gives way to it with everything typed there. */
export function closeDialog(): void { update((s) => { s.dialog = (s.dialog?.returnTo as DialogState | undefined) ?? null; }); }
// Asks before a destructive change. `onConfirm` runs only after the owner agrees.
/** `second` is another way to do the same thing, drawn as a second button before the first. */
export interface ConfirmOptions { title: string; body?: string | ((s: State) => string); lost?: string[]; action: string; danger?: boolean; waitForReply?: boolean; pendingLabel?: string; onConfirm: () => unknown; second?: { action: string; onConfirm: () => unknown } }
export function confirm({ title, body, lost = [], action, danger = true, waitForReply, pendingLabel, onConfirm, second }: ConfirmOptions): void {
  // A caller can report an error and return false. The confirmation still closes when it finishes.
  const confirmAction = waitForReply ? async () => {
    await onConfirm();
    return true;
  } : onConfirm;
  openDialog({ type: 'confirm', title, body, lost, action, danger, waitForReply, pendingLabel, onConfirm: confirmAction, second });
}

// ---- preferences ---------------------------------------------------------------
export function setPref<K extends keyof Prefs & string>(key: K, value: Prefs[K]): void {
  const saved = (key === 'terminalFontName' ? normalizeTerminalFontName(value) : value) as Prefs[K];
  update((s) => { s.prefs[key] = saved; });
  remember(key, saved);
  applyPrefs();
}
// Pin a project to the folded sidebar, or take it off.
export function togglePin(pid: Id): void { const now = S().prefs.pinned || []; setPref('pinned', now.includes(pid) ? now.filter((x) => x !== pid) : [...now, pid]); }
export function applyPrefs(): void {
  const { theme, density, interfaceFont, terminalFontName, termFont, terminalLigatures } = S().prefs;
  const dark = theme === 'dark' || (theme === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
  const root = document.documentElement;
  root.dataset.theme = dark ? 'dark' : 'light';
  root.dataset.density = density;
  root.dataset.interfaceFont = interfaceFont;
  root.dataset.terminalLigatures = String(terminalLigatures);
  root.style.setProperty('--font-mono', terminalFontStack(terminalFontName));
  root.style.setProperty('--term-fs', termFont + 'px');
}
export function toggleExpanded(key: string, force?: boolean): void { update((s) => { s.expanded[key] = force ?? !s.expanded[key]; }); }

// ---- the side panel ------------------------------------------------------------
// The panel beside a project view shows the project lead. "Open thread" on a question
// swaps in the asking agent's thread, scrolled to the question, until it is answered.
export function openSidePanel(agentId: Id, requestId: Id | null = null): void {
  update((s) => {
    s.ui.panelAgent = agentId; s.ui.panelReq = requestId;
    if (matchMedia('(max-width: 1180px)').matches) s.ui.panelDrawer = true; else s.prefs.panelOpen = true;
  });
}
export function closeSidePanel(): void { update((s) => { s.ui.panelAgent = null; s.ui.panelReq = null; }); }

// ---- threads -------------------------------------------------------------------
export function setDraft(key: string, text: string): void { S().drafts[key] = text; }
// On a server the level changes when the server stores it, and the agents watch then shows it.
export function setAgentLevel(agentId: Id, mode: string): Promise<boolean> | undefined {
  const scope = server.captureSession(); const level = permissionLevel(mode);
  if (!scope || !level) return;
  return serverActions.setAgentLevelOnServer(scope, agentId, level);
}

// ---- requests ------------------------------------------------------------------
export function answerRequest(requestId: Id, optionId: string | null, text?: string) {
  return answerOnServer(requestId, (record) => readAnswer(record, optionId, text));
}
// On a server a request closes when the server stores the answer, and the request watch then shows it. An answer
// that the request does not offer, or one to a request that no longer waits, sends nothing.
function answerOnServer(requestId: Id, read: (record: NonNullable<ReturnType<typeof currentRequest>>) => ReturnType<typeof readAnswer>): Promise<boolean> | undefined {
  const scope = server.captureSession();
  const record = scope && currentRequest(scope, requestId);
  if (!scope || !record || record.state !== RequestState.OPEN) return;
  const answer = read(record);
  if (!answer) return;
  return serverActions.answerRequestOnServer(scope, requestId, answer);
}
/** Answers every question of a harness's form on a server, one reply for each question in order. */
export function answerQuestions(requestId: Id, replies: QuestionReply[]): Promise<boolean> | undefined {
  return answerOnServer(requestId, (record) => record.body.case === 'question' && replies.length === record.body.value.questions.length
    ? questionAnswer(replies) : undefined);
}

// ---- the session ----------------------------------------------------------------
export function setSession(status: string): void {
  update((s) => { s.session.status = status; });
}
// Signs in with the server's password.
// Resolves to the session's new status.
export async function signIn(password: string, onSignedIn?: () => void): Promise<string> {
  return server.signIn(password, (status) => {
    setSession(status);
    if (status === 'in') onSignedIn?.();
  });
}
// Asks again whether the service answers, after the Login page said it does not.
export async function retryService(): Promise<void> {
  await server.connect(S().server.address, () => toast(tx('actions.retry_service.the_server_is_answering_again')));
}
export async function signOut(): Promise<void> {
  await server.signOut((confirmed) => { setSession(confirmed ? 'out' : 'logout-unconfirmed'); go('/login'); });
}
export { MIN, teamName, tasksOfSprint, agentLabel, teamOf };

// ---- Git messages ------------------------------------------------------------------
