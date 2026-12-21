import { errorText } from './live/reads';
import * as liveGit from './live/git';
import * as server from './server/sync';
import * as chat from './live/chat';
import { RequestState } from '@lgtm/api/requests';
import * as serverActions from './server/agent-actions';
import { currentRequest, permissionLevel, questionAnswer, readAnswer, type QuestionReply } from './server/requests';
// Everything that changes the mock's state, and the small simulation that makes agents
// answer and move. Nothing here talks to a service. Each change the real product sends to the
// engine is also reported to engine.js, under the RPC tag the real client API uses.
import { store, update, notify, uid, remember, go, MIN, live, refuse, engineWrite } from './lib';
import * as engine from './engine';
import * as board from './live/board';
import { ownerSaid, startDefine } from './define';
import {
  agentOf, projectOf, teamOf, threadOf, openRequests, agentLabel, byId, tasksOfSprint, teamName, HARNESSES, leadOf, moveNeeds, LANE_STAGE, LANE_PHASE,
  sampleIdentifiers,
} from './data';
import type { Agent, Attachment, DialogState, Id, Prefs, Request, State, Team, ThreadItem } from './types';
import { t as tx } from './texts';
import { normalizeTerminalFontName, terminalFontStack } from './font-preferences';

const S = () => store.state;

/** Runs a delayed sample action only in the workspace that scheduled it. */
export function sampleLater(fn: () => void, delay: number): ReturnType<typeof setTimeout> {
  const workspace = S();
  return setTimeout(() => {
    if (S() === workspace && !live.on && !workspace.server.repositoryMode) fn();
  }, delay);
}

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
// In live mode, an action that the engine does not take yet changes nothing and says so.
// The notice is written directly, because every other change in a refused turn is dropped.
export const NOT_CONNECTED = tx('actions.not_connected');
live.onRefuse = () => {
  const workspace = S();
  if (workspace.ui.saved) workspace.ui.saved = null;
  const id = uid('toast');
  workspace.toasts.push({ id, text: NOT_CONNECTED, tone: 'error' }); notify();
  setTimeout(() => {
    if (S() === workspace) { workspace.toasts = workspace.toasts.filter((t) => t.id !== id); notify(); }
  }, 3600);
};
// True, after the notice, when the website is live and this action is not connected yet.
export function refused(): boolean { if (!live.on) return false; refuse(); return true; }
export function openDialog(dialog: DialogState): void { if (['pair-machine', 'signin'].includes(dialog.type) && refused()) return; update((s) => { s.dialog = dialog; }); }
export function closeDialog(): void { update((s) => { s.dialog = null; }); }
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
// A question opens in the Questions view of its project. Deny opens it with the recommendation declined.
export function openQuestion(r: Request, declined = false): void {
  if (declined) update((s) => { s.ui.declined = { ...(s.ui.declined || {}), [r.id]: true }; });
  go(`/p/${r.project}/questions/${r.id}`);
}

// ---- threads -------------------------------------------------------------------
const CANNED: Record<string, string[]> = {
  'repository-agent': [
    tx('actions.canned.repository_agent_noted_i_put_that_on_the'),
    tx('actions.canned.repository_agent_i_checked_the_base_branch_its'),
    tx('actions.canned.repository_agent_that_belongs_to_a_project_that'),
  ],
  'project-lead': [
    tx('actions.canned.project_lead_understood_i_will_pass_that_to'),
    tx('actions.canned.project_lead_noted_that_changes_one_sprint_i'),
    tx('actions.canned.project_lead_i_checked_with_the_leads_nothing'),
  ],
  'team-lead': [
    tx('actions.canned.team_lead_got_it_i_will_re_assign'),
    tx('actions.canned.team_lead_that_fits_the_plan_as_written'),
  ],
  default: [
    tx('actions.canned.default_understood_i_will_apply_that_and'),
    tx('actions.canned.default_done_the_change_is_in_my'),
  ],
};
function replyFor(a: Agent, text: string): string {
  const t = text.toLowerCase();
  if (/status|progress|where are we|update/.test(t)) {
    const s = S();
    const open = openRequests(s, { project: a.project }).length;
    const working = s.agents.filter((x) => x.project === a.project && x.state === 'working').length;
    if (!open) return tx('actions.reply_for.working_no_requests', { count: working });
    return working === 1
      ? tx('actions.reply_for.one_working_with_requests', { working, count: open })
      : tx('actions.reply_for.many_working_with_requests', { working, count: open });
  }
  if (a.role === 'repository-agent' && /goal|plan|project/.test(t)) {
    const s = S(); const r = s.repos.find((x) => x.agent === a.id); const open = (r?.plan || []).filter((g) => g.state === 'open');
    return open.length ? tx('actions.reply_for.count_goals_have_no_project_and', { count: open.length, and: open.map((g) => g.title.toLowerCase()).join(', and ') }) : tx('actions.reply_for.every_goal_on_the_plan_has');
  }
  if (/screen|design|mock|page|look/.test(t) && a.role === 'project-lead') {
    return tx('actions.reply_for.screens_change_so_the_design_team');
  }
  if (/hotfix/.test(t) && a.role === 'project-lead') return tx('actions.reply_for.i_can_start_a_hotfix_team');
  const list = CANNED[a.role] || CANNED.default!;
  return list[Math.floor(Math.random() * list.length)]!;
}
export function setDraft(key: string, text: string): void { S().drafts[key] = text; }
/** Something the owner attached to a message: a statement, a file or a request. */
export type MessageContext = { id?: string; label?: string; [more: string]: unknown } | string;
export function sendMessage(agentId: Id, text: string, context: MessageContext[] = [], files: Attachment[] = []): unknown {
  if (live.on) return chat.sendMessage(agentId, text, context, files);
  text = text.trim();
  if (!text && !files.length) return;
  // On the Project view a message can answer a question or speak about one statement.
  if (text && ownerSaid(agentId, text)) return;
  const a = agentOf(S(), agentId);
  engine.call('prompt', { agentId, text, context: context.map((c) => (typeof c === 'object' && (c.label || c.id)) || String(c)), files: files.map((f) => ({ name: f.name, size: f.size })) });
  update((s) => {
    threadOf(s, agentId).push({ id: uid('m'), type: 'user', ts: Date.now(), text, context, files });
    s.drafts['thread:' + agentId] = '';
    s.pending[agentId] = true;
    if (a.state === 'idle') { a.state = 'working'; a.activity = tx('actions.send_message.working_on_your_message'); }
  });
  const timer = sampleLater(() => {
    update((s) => {
      if (!s.pending[agentId]) return;
      delete s.pending[agentId];
      const got = files.length ? (tx('actions.send_message.i_have_count_files', { count: files.length, name: files[0]!.name }) + " ") : '';
      const reply: ThreadItem = { id: uid('m'), type: 'agent', ts: Date.now(), text: text ? got + replyFor(a, text) : got + tx('actions.send_message.what_to_do', { count: files.length }) };
      engine.push('agent.message', { agentId, message: reply });
      threadOf(s, agentId).push(reply);
      if (a.activity === tx('actions.send_message.working_on_your_message')) { a.state = 'idle'; a.activity = ''; }
      a.turns += 1; a.context = Math.min(96, a.context + 1);
    });
  }, 1600 + Math.random() * 900);
  S().pending[agentId] = timer;
}
// Stops the reply that is being written. The agent keeps running.
export function stopReply(agentId: Id): unknown {
  if (live.on) return chat.stopReply(agentId);
  engine.call('cancel-reply', { agentId });
  update((s) => {
    clearTimeout(s.pending[agentId]); delete s.pending[agentId];
    const a = agentOf(s, agentId);
    if (a.activity === tx('actions.send_message.working_on_your_message')) { a.state = 'idle'; a.activity = ''; }
    threadOf(s, agentId).push({ id: uid('m'), type: 'note', ts: Date.now(), text: 'You stopped this reply.' });
  });
}
export function stopAgent(agentId: Id): unknown {
  if (live.on) return chat.stopAgent(agentId);
  const s = S(); const a = agentOf(s, agentId);
  const approvals = openRequests(s, { agent: agentId }).filter((r) => r.kind === 'approval');
  const doStop = () => update((st) => {
    engine.call('stop', { agentId });
    const ag = agentOf(st, agentId);
    ag.prevState = ag.state; ag.prevActivity = ag.activity; ag.state = 'stopped'; ag.activity = tx('actions.stop_agent.stopped_by_you');
    for (const r of approvals) { r.status = 'answered'; r.answer = tx('actions.labels.cancelled'); r.answeredAt = Date.now(); }
    clearTimeout(st.pending[agentId]); delete st.pending[agentId];
    threadOf(st, agentId).push({ id: uid('m'), type: 'note', ts: Date.now(), text: approvals.length ? tx('actions.stop_agent.note_with_approvals', { agent: ag.name }) : tx('actions.stop_agent.note', { agent: ag.name }) });
  });
  if (a.state === 'working' || approvals.length) {
    confirm({
      title: tx('actions.stop_agent.stop_name', { name: a.name }),
      body: tx('actions.stop_agent.the_agent_stops_where_it_is'),
      lost: [a.state === 'working' && a.activity ? tx('actions.stop_agent.running_work_activity', { activity: a.activity }) : null, approvals.length ? tx('actions.stop_agent.cancelled_approvals', { count: approvals.length }) : null].filter((x): x is string => !!x),
      action: tx('actions.stop_agent.stop_agent'), onConfirm: doStop,
    });
  } else doStop();
}
export function resumeAgent(agentId: Id): unknown {
  if (live.on) return chat.resumeAgent(agentId);
  engine.call('resume', { agentId });
  update((s) => {
    const a = agentOf(s, agentId);
    a.state = a.prevState && a.prevState !== 'stopped' ? a.prevState : 'idle';
    a.activity = a.state === 'working' ? (a.prevActivity || tx('actions.resume_agent.picking_up_where_it_stopped')) : '';
    a.failure = null;
    threadOf(s, agentId).push({ id: uid('m'), type: 'note', ts: Date.now(), text: `You resumed ${a.name}.` });
  });
}
export function setAgentConfig(agentId: Id, patch: Partial<Agent>): unknown {
  if (S().server.agentMode && patch.permission !== undefined) return setLevelOnServer(agentId, patch.permission);
  if (live.on) return chat.setAgentConfig(agentId, patch); engine.call('configure', { agentId, ...patch }); update((s) => { Object.assign(agentOf(s, agentId), patch); });
}
// On a server the level changes when the server stores it, and the agents watch then shows it.
function setLevelOnServer(agentId: Id, mode: string): Promise<boolean> | undefined {
  const scope = server.captureSession(); const level = permissionLevel(mode);
  if (!scope || !level) return;
  return serverActions.setAgentLevelOnServer(scope, agentId, level);
}

// ---- requests ------------------------------------------------------------------
export function answerRequest(requestId: Id, optionId: string | null, text?: string, sampleChoice?: { ids: string[]; ownText?: string }): unknown {
  if (S().server.agentMode) return answerOnServer(requestId, (record) => readAnswer(record, optionId, text));
  if (live.on && S().worktrees?.some((w) => w.review?.id === requestId)) return liveGit.answerReview(requestId, optionId!);
  if (live.on) return chat.answerRequest(requestId, optionId, text);
  const s = S(); const r = byId(s.requests, requestId); if (!r || r.status !== 'open') return;
  const a = agentOf(s, r.agent); const opt = (r.options || []).find((o) => o.id === optionId);
  let answer: string;
  if (r.kind === 'approval') answer = optionId === 'deny' ? tx('actions.labels.denied') : optionId === 'never' ? tx('actions.answer_request.denied_always') : optionId === 'always' ? tx('actions.answer_request.allowed_always') : tx('actions.labels.allowed');
  else if (r.kind === 'merge') answer = optionId === 'decline' ? tx('actions.answer_request.sent_back') : tx('actions.labels.merged');
  else if (r.kind === 'failed') answer = tx('actions.labels.resumed');
  else answer = text ? text : (opt ? opt.label : tx('actions.labels.answered'));
  if (r.kind === 'approval') engine.call('answer', { kind: 'permission', id: requestId, optionId });
  else if (r.kind === 'question') engine.call('answer', { kind: 'question', id: requestId, text: answer });
  else if (r.kind === 'merge') engine.call(optionId === 'decline' ? 'review.report' : 'integrate', { requestId, source: r.source, target: r.target, ...(text ? { reason: text } : {}) });
  else engine.call('resume', { agentId: r.agent });
  update((st) => {
    r.status = 'answered'; r.answer = answer; r.answeredAt = Date.now();
    if (r.importChoice === 'products') {
      r.answerOptionIds = sampleChoice?.ids ?? (opt ? [opt.id] : []);
      r.answerOwnText = sampleChoice ? sampleChoice.ownText : text;
    }
    const task = r.task && byId(st.tasks, r.task);
    if (task && task.state === 'blocked') {
      task.state = 'active'; task.blockedBy = null;
      task.history.push({ ts: Date.now(), who: 'owner', text: r.kind === 'question' ? `You answered: ${answer}.` : `You ${answer.toLowerCase()} "${r.title}".` });
    }
    if (a.state !== 'stopped') {
      a.state = 'working'; a.failure = null;
      a.activity = r.kind === 'approval' ? (optionId === 'deny' ? tx('actions.answer_request.finding_another_way') : tx('actions.answer_request.running_title', { title: r.command || r.title })) : r.kind === 'merge' ? tx('actions.answer_request.writing_the_finished_page') : tx('actions.answer_request.applying_your_answer');
    }
    if (optionId === 'always' || optionId === 'never') st.settings.standingRules = true;
    if (r.kind === 'merge' && optionId === 'decline' && text) { r.reason = text; threadOf(st, a.id).push({ id: uid('m'), type: 'user', ts: Date.now(), text: `Sent back "${r.title}": ${text}` }); }
    if (r.kind === 'merge' && optionId !== 'decline') { const p = projectOf(st, r.project); p.merged = true; for (const sp of st.sprints) if (sp.project === p.id) sp.column = 'Done'; }
    const lead = agentOf(st, projectOf(st, r.project).lead);
    const left = openRequests(st, { project: r.project }).length;
    if (lead && lead.id !== a.id) {
      const title = r.brief || r.title;
      const action = r.kind === 'question' ? tx('actions.answer_request.answered_verb') : r.kind === 'failed' ? tx('actions.answer_request.fixed_verb') : answer.toLowerCase();
      threadOf(st, lead.id).push({ id: uid('m'), type: 'agent', ts: Date.now() + 1, text: left
        ? tx('actions.answer_request.lead_more_requests', { action, title, count: left })
        : tx('actions.answer_request.lead_no_more_requests', { action, title }) });
      if (!left && lead.state === 'waiting') { lead.state = 'working'; lead.activity = tx('actions.answer_request.checking_in_with_the_team_leads'); }
      else if (left && /^Waiting on \d+ request/.test(lead.activity || '')) lead.activity = tx('actions.answer_request.waiting_on_left_requests', { count: left, left });
    }
  });
  // The side panel goes back to the project lead once the question it opened for is answered.
  if (s.ui?.panelReq === requestId) sampleLater(() => { if (S().ui.panelReq === requestId) closeSidePanel(); }, 1200);
  toast(({ approval: tx('actions.answer_request.approval_result', { answer, title: r.title }), question: tx('actions.answer_request.answer_sent'), merge: answer === tx('actions.labels.merged') ? tx('actions.answer_request.merged_source_into_target', { source: String(r.source), target: String(r.target) }) : tx('actions.answer_request.sent_back_to_the_project_lead'), failed: tx('actions.answer_request.agent_resumed') } as Record<string, string>)[r.kind]);
  // The agent reacts a moment later.
  sampleLater(() => update((st) => {
    const ag = agentOf(st, r.agent); if (ag.state === 'stopped') return;
    const lines: Record<string, string> = {
      approval: optionId === 'deny' ? tx('actions.answer_request.denied_i_will_look_for_a') : r.command ? tx('actions.answer_request.allowed_the_command_ran_and_exited') : tx('actions.answer_request.allowed_i_have_read_it_carrying'),
      question: tx('actions.answer_request.thanks_going_with_answer', { answer }),
      merge: answer === tx('actions.labels.merged') ? tx('actions.answer_request.merged_into_target_i_am_writing', { target: String(r.target) }) : tx('actions.answer_request.understood_i_will_ask_what_to'),
      failed: tx('actions.answer_request.signed_in_and_started_reading_the'),
    };
    const message: ThreadItem = { id: uid('m'), type: 'agent', ts: Date.now(), text: lines[r.kind] };
    engine.push('agent.message', { agentId: ag.id, message });
    threadOf(st, ag.id).push(message);
  }), 1400);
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
  if (!S().server.agentMode) return;
  return answerOnServer(requestId, (record) => record.body.case === 'question' && replies.length === record.body.value.questions.length
    ? questionAnswer(replies) : undefined);
}
export function declinePhoneOffer(): unknown { if (live.on) return chat.declinePhoneOffer(); update((s) => { s.phoneOffer = 'declined'; }); remember('phoneOffer', 'declined'); }

// ---- projects ------------------------------------------------------------------
export function slug(name: string): string { return name.toLowerCase().trim().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'project'; }
// The name a project lead gives a project from its goal, in its first turn.
export function nameFromGoal(goal: string): string {
  const stop = /^(make|build|add|create|write|fix|let|give|turn|draw|design|ship|start|please|i|we|want|need|to|a|an|the|me|us|for|of|in|on|at|and|or|with|so|that|it|its|our|my|from|into)$/i;
  const w = goal.replace(/[.!?].*$/s, '').replace(/[,:;()"]/g, ' ').trim().split(/\s+/).filter((x) => x && !stop.test(x));
  const name = w.slice(0, 4).join(' ');
  return name ? name[0]!.toUpperCase() + name.slice(1) : tx('actions.name_from_goal.new_project');
}
export interface NewProject { repo: Id; goal: string; machine: Id; subscription: Id; newRepo?: string | null | undefined; lead?: { model?: string; effort?: string } }
export function createProject({ repo, goal, machine, subscription, newRepo, lead }: NewProject): unknown {
  if (live.on) return board.createProject({ repo, goal, machine, subscription, newRepo, lead });
  const s = S();
  let repoId = repo;
  if (newRepo) {
    repoId = slug(newRepo);
    update((st) => { st.repos.push({ id: repoId, name: repoId, prefix: sampleIdentifiers.trackRepository(repoId), main: 'main', remote: null, sampleImport: { state: 'new' }, folders: { [machine]: `${byId(st.machines, machine)!.workspace}/${repoId}` } }); });
  }
  const id = uid('p');
  const r = byId(S().repos, repoId)!;
  const leadId = id + '-lead';
  const sub = (byId(s.subscriptions, subscription) || s.subscriptions[0])!;
  engine.call('create', { repositoryId: repoId, goal, machineId: machine, subscriptionId: sub.id, ...(newRepo ? { newRepository: newRepo } : {}) });
  update((st) => {
    st.projects.push({ id, repo: repoId, name: tx('actions.project_creation.naming'), naming: true, prefix: sampleIdentifiers.createProject(r.prefix), goal, stage: 'Define', phase: 'define', branch: '', folder: '', machine, lead: leadId, shell: 'zsh', createdAt: Date.now(), hasMocks: false, tests: 'on', agentReview: 'on', fresh: true });
    st.agents.push({ id: leadId, project: id, team: null, role: 'project-lead', name: tx('actions.project_creation.project_lead'), harness: sub.harness, subscription: sub.id, model: lead?.model || HARNESSES[sub.harness]!.models[0]!, effort: lead?.effort || '', permission: st.settings.defaultPermission || 'Automatic review', state: 'working', activity: tx('actions.project_creation.reading_the_goal'), task: null, context: 2, turns: 1, tokens: 0, workState: 'working', startedAt: Date.now() });
    st.threads[leadId] = [{ id: uid('m'), type: 'user', ts: Date.now(), text: goal }];
    st.pending[leadId] = true;
    st.expanded['repo:' + repoId] = true; st.expanded['project:' + id] = true;
    startDefine(st, id, goal);
  });
  go(`/p/${id}/end-result`);
  // The lead's first turn: it names the project, then asks what it needs to plan.
  sampleLater(() => update((st) => {
    const p = projectOf(st, id); const lead = agentOf(st, leadId); if (!p) return;
    const name = nameFromGoal(goal); const sl = slug(name);
    Object.assign(p, { name, naming: false, branch: 'feat/' + sl, folder: `${r.folders[machine]}/.worktrees/${sl}` });
    delete st.pending[leadId];
    lead.state = 'waiting'; lead.activity = tx('actions.create_project.waiting_for_your_answer');
    threadOf(st, leadId).push(
      { id: uid('m'), type: 'tools', ts: Date.now(), summary: tx('actions.project_creation.named_the_project'), verb: tx('actions.create_project.name_verb'), arg: tx('actions.create_project.name_argument'), raw: 'project.name', status: 'completed', details: [{ label: tx('actions.project_creation.name'), text: name }] },
      { id: uid('m'), type: 'tools', ts: Date.now(), summary: tx('actions.project_creation.created_worktree'), verb: tx('actions.create_project.worktree_verb'), arg: tx('actions.create_project.worktree_argument'), raw: 'project.worktree.create', status: 'completed', details: [{ label: tx('actions.project_creation.branch'), text: 'feat/' + sl }, { label: tx('actions.project_creation.base'), text: r.main }] },
      { id: uid('m'), type: 'agent', ts: Date.now(), text: `I named this project **${name}**.\n\nTwo questions before I plan. Who uses this? Does it change any screens? If it does, a Design team draws them first.` });
  }), 2600);
  return id;
}
export function archiveProject(pid: Id, archived = true): unknown {
  if (live.on) return board.archiveProject(pid, archived);
  engine.call(archived ? 'archive' : 'restore', { projectId: pid });
  update((s) => {
    const p = projectOf(s, pid); p.archived = archived;
    if (archived) for (const a of s.agents) if (a.project === pid && a.state !== 'stopped') { a.prevState = a.state; a.state = 'stopped'; a.activity = tx('actions.labels.archived'); }
  });
  toast(archived ? tx('actions.archive_project.project_archived') : tx('actions.archive_project.project_restored'));
}
// Moving a sprint into a lane starts the team of that lane's stage, and the project lead is told.
// A move whose needs are not met happens only when it is forced. The mock makes the team itself.
const TEAM_CAST: Record<string, [string, string, string, string]> = { Plan: [tx('actions.team_cast.plan_planning_lead'), 'planner', 'Planner 1', tx('actions.team_cast.plan_reading_the_goal')], Build: [tx('actions.team_cast.build_build_lead'), 'builder', 'Builder 1', tx('actions.team_cast.build_reading_the_plan')], Review: [tx('actions.team_cast.review_review_lead'), 'reviewer', 'Reviewer 1', tx('actions.team_cast.review_reading_the_diff')] };
export function moveSprint(id: Id, lane: string, { forced = false } = {}): void {
  if (live.on) return;
  update((s) => {
    const sp = byId(s.sprints, id); if (!sp || sp.column === lane) return;
    const missing = moveNeeds(s, sp, lane).filter((n) => !n.met); if (missing.length && !forced) return;
    const p = projectOf(s, sp.project); const old: Team | undefined = sp.team ? teamOf(s, sp.team) : undefined; const stage = LANE_STAGE[lane];
    sp.column = lane; sp.phase = LANE_PHASE[lane]; let said = '';
    // A team that was started for this sprint alone ends with its lane.
    const end = () => { if (old?.forSprint === sp.id) { s.agents = s.agents.filter((x) => x.team !== old.id); s.teams = s.teams.filter((t) => t.id !== old.id); } };
    if (lane === 'Backlog') { if (old) said = (" " + tx('actions.move_sprint.team_name_stopped', { team_name: teamName(old) })); end(); sp.team = null; }
    else if (stage && (!old || old.stage !== stage)) {
      end();
      const tid = `${sp.id}-${stage.toLowerCase()}`; const [leadName, role, name, doing] = TEAM_CAST[stage]!;
      const team: Team = { id: tid, project: p.id, stage, area: sp.name, branch: `${p.branch}/${sp.label.toLowerCase()}`, needToKnow: false, forSprint: sp.id };
      const mk = (aid: Id, r: string, n: string): Agent => ({ id: aid, project: p.id, team: tid, role: r, name: n, harness: 'claude', subscription: 'sub-max', model: 'Sonnet 5.5', effort: 'Medium', permission: 'Edit files without asking', state: 'working', activity: doing, task: null, context: 3, turns: 1, tokens: 0.1, workState: 'working', startedAt: Date.now() });
      s.teams.push(team); s.agents.push(mk(tid + '-lead', 'team-lead', leadName), mk(tid + '-1', role, name));
      sp.team = tid; said = (" " + tx('actions.move_sprint.team_name_started', { team_name: teamName(team) }));
    }
    const lead = leadOf(s, p);
    if (lead) threadOf(s, lead.id).push({ id: uid('m'), type: 'note', ts: Date.now(), icon: 'kanban',
      text: `You moved ${sp.label} to ${lane}.${said}${missing.length ? ` Forced past: ${missing.map((n) => n.short).join(', ')}.` : ''}` });
  });
}
// A lead that hears about screens starts a Design team and the Design tab fills.
export function startDesignTeam(pid: Id): void {
  if (refused()) return;
  update((s) => {
    const p = projectOf(s, pid); if (p.hasMocks) return;
    engine.call('team.create', { projectId: pid, stage: 'Design' });
    p.hasMocks = true; p.stage = 'Design';
    const tid = pid + '-design';
    s.teams.push({ id: tid, project: pid, stage: 'Design', area: null, branch: p.branch + '/design', needToKnow: false });
    const mk = (id: Id, role: string, name: string): Agent => ({ id, project: pid, team: tid, role, name, harness: 'claude', subscription: 'sub-max', model: 'Sonnet 5.5', effort: 'Medium', permission: 'Edit files without asking', state: 'working', activity: tx('actions.project_creation.drawing_the_first_screen'), task: null, context: 6, turns: 2, tokens: 0.1, workState: 'working', startedAt: Date.now() });
    s.agents.push(mk(pid + '-dl', 'team-lead', 'Design lead'), mk(pid + '-d1', 'designer', 'Designer'));
    s.channels.push({ id: 'ch-' + tid, project: pid, kind: 'team', team: tid, name: 'design', members: [pid + '-dl', pid + '-d1'] });
  });
}

// ---- the simulation ------------------------------------------------------------
const ACTIVITY: Record<string, string[]> = {
  builder: ['Reading the plan statement', 'Editing {file}', 'Running the unit tests', 'Editing {file}', 'Committing', 'Running pnpm typecheck'],
  'test-writer': ['Writing a failing test', 'Checking the test fails on its assertion', 'Writing stubs'],
  tester: ['Running check', 'Filling in the check report'],
  reviewer: ['Reading the diff', 'Tying a finding to statement {n}', 'Breaking the code on a temporary branch'],
  planner: ['Citing the code for statement {n}', 'Rewriting statement {n}', 'Checking citations'],
  designer: ['Drawing a screen', 'Recording a revision', 'Listing the fields a screen uses'],
  'team-lead': ['Reading a check report', 'Assigning the next subitem', 'Merging a builder into the team branch', 'Posting to the team channel'],
  'project-lead': ['Reading the leads channel', 'Comparing plans across teams', 'Checking in with the team leads'],
};
let ticking: ReturnType<typeof setInterval> | null = null;
export function startSimulation() {
  if (ticking !== null) return;
  const workspace = S();
  ticking = setInterval(() => {
    const s = S();
    if (s !== workspace || live.on || s.server.repositoryMode || s.conn.status !== 'live' || document.hidden) return;
    const working = s.agents.filter((a) => a.state === 'working' && !a.stalled && !s.pending[a.id]);
    if (!working.length) return;
    const a = working[Math.floor(Math.random() * working.length)]!;
    const list = ACTIVITY[a.role] || ACTIVITY.builder!;
    const task = a.task && s.tasks.find((t) => t.label === a.task && t.project === a.project);
    const file = task && task.files.length ? task.files[Math.floor(Math.random() * task.files.length)] : 'src/index.ts';
    a.activity = list[Math.floor(Math.random() * list.length)]!.replace('{file}', file!).replace('{n}', String(3 + Math.floor(Math.random() * 9)));
    a.turns += 1; a.tokens = Math.round((a.tokens + 0.02) * 100) / 100;
    if (Math.random() < 0.5) a.context = Math.min(95, a.context + 1);
    engine.push('agent.activity', { agentId: a.id, activity: a.activity, turns: a.turns, tokens: a.tokens, context: a.context });
    s.conn.lastHeard = Date.now();
    notify();
  }, 4200);
}
export function stopSimulation(): void {
  if (ticking === null) return;
  clearInterval(ticking);
  ticking = null;
}

// ---- preview states (the mock's own controls) ------------------------------------
export function setConnection(status: string): void {
  // In live mode the connection reports its own state. "Reconnect now" asks it to try again.
  if (live.on) { if (status === 'live') engine.connection().reconnect?.(); return; }
  update((s) => { s.conn.status = status; if (status === 'live') s.conn.lastHeard = Date.now(); });
}
export function setSession(status: string): void {
  // In live mode only the engine signs the page in. The page may still clear a rejected login.
  if (live.on) { if (status !== 'in') engineWrite({ session: { ...S().session, status } }); return; }
  update((s) => { s.session.status = status; });
  if (!S().server.repositoryMode) remember('session', status === 'in' ? 'in' : 'out');
}
// Signs in with the server's password. The sample server accepts any password except "wrong".
// Resolves to the session's new status.
export async function signIn(password: string, onSignedIn?: () => void): Promise<string> {
  if (live.on) {
    const workspace = S();
    const status = await engine.connection().signIn!(password);
    if (!live.on || S() !== workspace) return 'obsolete';
    if (status === 'in') onSignedIn?.();
    return status;
  }
  return server.signIn(password, (status) => {
    setSession(status);
    if (status === 'in') onSignedIn?.();
  });
}
// Asks again whether the service answers, after the Login page said it does not.
export async function retryService(): Promise<void> {
  if (live.on) return engine.connection().reconnect?.();
  await server.connect(S().server.address, () => toast(tx('actions.retry_service.the_server_is_answering_again')));
}
export async function signOut(): Promise<void> {
  if (live.on) {
    const workspace = S();
    await engine.connection().signOut!();
    if (live.on && S() === workspace) go('/login');
    return;
  }
  await server.signOut((confirmed) => { setSession(confirmed ? 'out' : 'logout-unconfirmed'); go('/login'); });
}
export function resetMock(): void { try { for (const k of Object.keys(localStorage)) if (k.startsWith('lgtm-mock:')) localStorage.removeItem(k); } catch { /* storage is optional */ } location.hash = '#/home'; location.reload(); }
export { MIN, teamName, tasksOfSprint, agentLabel, teamOf };

// ---- Git messages ------------------------------------------------------------------
// The real product sends the staged diff, or the list of commits, to the cheap model the
// owner picked under Service settings. Its prompt asks for a short conventional commit and
// forbids attribution lines. The mock imitates the result from the file paths alone.
export const PR_TITLE_LIMIT = 72;
const typeOf = (paths: string[]): string => (paths.every((p) => /(^|\/)(test|tests)\/|\.test\.|\.spec\./.test(p)) ? 'test'
  : paths.every((p) => /\.(md|mdx|txt)$/.test(p) || /^docs\//.test(p)) ? 'docs'
  : paths.every((p) => /\.(css|scss)$/.test(p)) ? 'style'
  : paths.some((p) => /fix|flaky/i.test(p)) ? 'fix' : 'feat');
const scopeOf = (paths: string[]): string | null => {
  const dirs = paths.map((p) => p.split('/').slice(0, -1).filter((d) => !/^(src|packages|test|tests|lib|public)$/.test(d)).pop()).filter(Boolean);
  const n: Record<string, number> = {}; for (const d of dirs as string[]) n[d] = (n[d] || 0) + 1;
  const [top, c] = Object.entries(n).sort((a, b) => b[1] - a[1])[0] || [];
  return c! > paths.length / 2 ? top! : null;
};
const stemName = (p: string): string => p.split('/').pop()!.replace(/\.(test|spec)\./, '.').replace(/\.[a-z]+$/, '');
export function commitMessage(paths: string[]): string {
  if (!paths.length) return '';
  const type = typeOf(paths); const scope = scopeOf(paths);
  const seen = new Set<string>(); const names = paths.map(stemName).filter((n) => !seen.has(n.toLowerCase()) && seen.add(n.toLowerCase()));
  const verb = ({ test: 'cover', docs: 'update', style: 'restyle', fix: 'fix', feat: 'update' } as Record<string, string>)[type];
  const what = names.length <= 2 ? names.join(' and ') : tx('actions.suggest_commit.more_paths', { paths: names.slice(0, 2).join(', '), count: names.length - 2 });
  return tx('actions.suggest_commit.subject', { kind: scope ? `${type}(${scope})` : type, verb, what }).slice(0, PR_TITLE_LIMIT);
}
export function pullRequestText(subjects: string[], evidence: { tests: { text: string }; review: { text: string } }): { title: string; body: string } {
  const lead = subjects.find((x) => !/^merge /i.test(x)) || subjects[0] || tx('actions.labels.changes');
  const scope = /^\w+(\([^)]*\))?:/.test(lead) ? '' : 'feat: ';
  let title = (scope + lead[0]!.toLowerCase() + lead.slice(1)).replace(/\.$/, '');
  if (title.length > PR_TITLE_LIMIT) title = title.slice(0, PR_TITLE_LIMIT - 1).replace(/\s+\S*$/, '') + '…';
  const body = [tx('actions.pull_request.summary_heading'), '', ...subjects.slice(0, 8).map((x) => `- ${x}`), ...(subjects.length > 8 ? [`- and ${subjects.length - 8} more commits`] : []),
    '', tx('actions.pull_request.evidence_heading'), '', `- ${evidence.tests.text}`, `- ${evidence.review.text}`].join('\n');
  return { title, body };
}
