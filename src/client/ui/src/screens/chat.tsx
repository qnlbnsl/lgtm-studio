import { statementDeliverable, teamHold } from '../project-run';
import { DeliverableTag } from './import-center/plan';
import { VoiceButton, voiceLevelFor } from './lead-voice';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentFailureReason, AgentState, MessageOrigin, ThreadItemKind, ThreadNoteKind, ToolStatus, type Agent as AgentRecord, type Attachment as AttachmentRecord, type ThreadItem as AgentItem } from '@lgtm/api/agents';
import { RunMode } from '@lgtm/api/harness_settings';
// The Chat tab: one agent's thread at full size, with what it is working on beside it.
import { Icon, cx, dayLabel, href, useNow } from '../lib';
import {
  agentOf, projectOf, teamOf, teamName, machineOf, pendingProposals, sprintDeliverable, importRetries, proposalRoute, resultRoute, openRequests, taskPath, agentWaitWord, agentTerminalPlace,
} from '../data';
import { toolKindLabel } from '../tool-output';
import { pendingTool, turnActivity } from '../turn-activity';
import { useTestRuns } from '../server/tests';
import { ownerReply, undeliveredText } from '../answer-feedback';
import { NoticeAnswer, ThreadView, messageRefs, type ThreadRow } from '../thread';
import { Avatar, Composer, ContextMeter, Menu, Empty, useRealLeadActions, type SentAttachment } from '../ui';
import { drawnAsPicture, readPicture } from '../server/attachments';
import { retainedAgent } from '../server/agent-records';
import { useSignIns } from '../server/signins';
import { terminalsOffered } from '../server/terminals';
import { browserToolOffered } from '../server/browser';
import { BrowserTool } from './browser-tool';
import { followLeadThread, messageReferences, type LeadThreadView } from '../server/agent-thread';
import { refusedAgentSignIn, survivalFailureText, threadNote, threadToolStatus } from '../server/agent-copy';
import { captureSession, type SessionScope } from '../server/sync';
import { amendmentOf, proposalSummary } from './requirement-text';
import { useBoard, useTeams, projectStage, returnMessage, workOffered } from '../server/work-records';
import { agentRunsLine, harnessName } from '../harnesses';
import { RefusedStartNote } from '../signins';
import { agentFilesOffered, openSetup } from '../agent-files';
import { openServerAgentTerminal } from './terminal';
import { waitingWord } from './tests';
import type { Agent, Id, Project, Route, State } from '../types';
import { t as tx } from '../texts';


type ChatTabProps = { s: State; project: Project; agentId: Id; route: Route };

export function ChatTab(props: ChatTabProps) {
  const { s, project, agentId } = props;
  const agent = agentOf(s, agentId);
  if (!agent || agent.role === 'chat' || agent.project !== project.id) return <AgentOutsideProject project={project} />;
  const scope = captureSession();
  return scope && <div class="chat"><RealAgentThread key={agent.id} s={s} agent={agent} scope={scope} project={project} /></div>;
}

function AgentOutsideProject({ project }: { project: Project }) {
  return <div class="page">
    <Empty title={tx('chat.chat_tab.this_agent_is_not_in_this')}>
      <a class="link" href={href(`/p/${project.id}/conversation`)}>{tx('chat.chat_tab.open_the_project_lead')}</a>
    </Empty>
  </div>;
}


const AGENT_FAILURE: Partial<Record<AgentFailureReason, string>> = {
  [AgentFailureReason.ADAPTER_MISSING]: tx('mission.lead_failure.adapter_missing'),
  [AgentFailureReason.START_REPORT_REFUSED]: tx('mission.lead_failure.start_report_refused'),
  [AgentFailureReason.SIGNED_OUT]: tx('mission.lead_failure.signed_out'),
  [AgentFailureReason.CHOICE_REFUSED]: tx('mission.lead_failure.choice_refused'),
  [AgentFailureReason.START_TIMED_OUT]: tx('mission.lead_failure.start_timed_out'),
  [AgentFailureReason.START_NOT_DELIVERED]: tx('mission.lead_failure.start_not_delivered'),
  [AgentFailureReason.START_INTERRUPTED]: tx('mission.lead_failure.start_interrupted'),
  [AgentFailureReason.FOLDER_MISSING]: tx('mission.lead_failure.folder_missing'),
  [AgentFailureReason.FOLDER_CHANGED]: tx('mission.lead_failure.folder_changed'),
  [AgentFailureReason.PROCESS_ENDED]: tx('mission.lead_failure.process_ended'),
  [AgentFailureReason.CANCEL_IGNORED]: tx('mission.lead_failure.cancel_ignored'),
  [AgentFailureReason.RUNNER_RESTARTED]: tx('mission.lead_failure.runner_restarted'),
  [AgentFailureReason.MACHINE_DID_NOT_ANSWER]: tx('mission.lead_failure.machine_did_not_answer'),
  [AgentFailureReason.MACHINE_REMOVED]: tx('mission.lead_failure.machine_removed'),
  [AgentFailureReason.HISTORY_RESTORED]: tx('mission.lead_failure.history_restored'),
  [AgentFailureReason.PROCESS_NOT_REPORTED]: tx('mission.lead_failure.process_not_reported'),
  [AgentFailureReason.SESSION_MISSING]: tx('mission.lead_failure.session_missing'),
  [AgentFailureReason.INSTRUCTIONS_MISSING]: tx('mission.lead_failure.instructions_missing'),
  [AgentFailureReason.WORKTREE_REFUSED]: tx('mission.lead_failure.worktree_refused'),
  [AgentFailureReason.ACCOUNT_CHANGED]: tx('usage.live.account_changed'),
  [AgentFailureReason.ACCOUNT_UNREADABLE]: tx('usage.live.account_changed'),
  [AgentFailureReason.ACCOUNT_CHECK_DIED]: tx('mission.lead_failure.account_check_died'),
  [AgentFailureReason.ISOLATION_UNAVAILABLE]: tx('mission.lead_failure.isolation_unavailable'),
  [AgentFailureReason.MEMORY_LIMIT]: tx('mission.lead_failure.memory_limit'),
  [AgentFailureReason.MODEL_UNAVAILABLE]: tx('mission.lead_failure.model_unavailable'),
  [AgentFailureReason.LEVEL_NOT_OFFERED]: tx('mission.lead_failure.level_not_offered'),
  ...survivalFailureText,
};
export function agentFailure(record: AgentRecord): string {
  const failure = record.failure;
  if (failure?.beforeStart && failure.reason === AgentFailureReason.OTHER) return tx('mission.lead_failure.runner_could_not_start');
  return (failure && AGENT_FAILURE[failure.reason]) || tx('mission.lead_failure.the_agent_failed');
}

// The composer distinguishes a failure before start from one after start.
const SHOWN_STATE: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: 'starting', [AgentState.WORKING]: 'working', [AgentState.IDLE]: 'idle', [AgentState.STOPPED]: 'stopped',
};
const STATE_WORD: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: tx('mission.state_word.starting'), [AgentState.WORKING]: tx('mission.state_word.working'), [AgentState.IDLE]: tx('mission.state_word.idle'),
  [AgentState.STOPPED]: tx('mission.state_word.stopped'), [AgentState.FAILED]: tx('mission.state_word.failed'),
};
const isFinal = (record: AgentRecord) => record.state === AgentState.STOPPED || record.state === AgentState.FAILED;

/** An agent as its thread shows it: the display record with the state of the thread's eligible Agent. The sidebar uses it for a shown lead. */
export function shownAgent(agent: Agent, record: AgentRecord | undefined): Agent {
  if (!record) return { ...agent, state: 'unknown', failure: null };
  const failed = record.state === AgentState.FAILED;
  return {
    ...agent,
    state: failed ? (record.failure?.beforeStart ? 'failed' : 'stopped') : SHOWN_STATE[record.state] ?? 'unknown',
    failure: failed ? { reason: agentFailure(record) } : null,
  };
}
function stateWord(record: AgentRecord | undefined, agent: Agent): string | null {
  if (!record) return null;
  if (record.stopping && !isFinal(record)) return tx('mission.state_word.stopping');
  if (record.state === AgentState.FAILED && agent.role !== 'project-lead') return tx('mission.state_word.failed');
  // An idle agent with an open run of its own waits for tests (stage 2, part 11, rule 50).
  if (record.state === AgentState.IDLE) { const waiting = waitingWord({ id: agent.id, state: 'idle' }); if (waiting) return waiting; }
  return STATE_WORD[record.state] ?? null;
}

// The watch supplies item order. The two uncertain actions move next to their own
// message or reply when it is present. A note without a visible target stays in order.
export function placeThreadNotes(items: readonly AgentItem[]): readonly AgentItem[] {
  const messages = new Map<bigint, bigint>();
  const replies = new Map<bigint, bigint>();
  for (const item of items) {
    if (item.kind === ThreadItemKind.USER) messages.set(item.turn, item.number);
    if (item.kind === ThreadItemKind.AGENT || item.kind === ThreadItemKind.TOOLS) replies.set(item.turn, item.number);
  }

  const notesAfter = new Map<bigint, AgentItem[]>();
  const rows: AgentItem[] = [];
  for (const item of items) {
    const note = item.content.case === 'note' ? item.content.value.kind : undefined;
    const target = note === ThreadNoteKind.HISTORY_RESTORED ? messages.get(item.turn)
      : note === ThreadNoteKind.CANCELLATION_UNCONFIRMED ? replies.get(item.turn) ?? messages.get(item.turn)
        : undefined;
    if (target === undefined) rows.push(item);
    else {
      const notes = notesAfter.get(target);
      if (notes) notes.push(item);
      else notesAfter.set(target, [item]);
    }
  }
  return rows.flatMap((item) => [item, ...(notesAfter.get(item.number) ?? [])]);
}

// A file of the owner's message. A picture of the four raster types is drawn, and it is read when its row comes into
// view; every other file shows as a name and a size (stage 2, part 8).
function sentFile(scope: SessionScope, x: AttachmentRecord): SentAttachment {
  const image = drawnAsPicture(x);
  return {
    id: x.id, name: x.name, size: Number(x.size), image,
    ...(x.resizedFromBytes !== undefined && { from: Number(x.resizedFromBytes) }),
    ...(image && { read: () => readPicture(scope, x.id) }),
  };
}

function realRows(s: State, scope: SessionScope, view: LeadThreadView, agent: Agent, now: number, progress: string | null, composer: boolean): ThreadRow[] {
  const rows: ThreadRow[] = [];
  if (view.hasOlderItems) rows.push({ kind: 'older', key: 'older', text: tx('mission.lead_rows.earlier_messages_are_outside_this_view') });
  let lastDay: string | null = null;
  for (const item of placeThreadNotes(view.items)) {
    const { content } = item;
    const key = String(item.number);
    const ts = item.beganAt ? timestampMs(item.beganAt) : undefined;
    let row: ThreadRow | null = null;
    if (content.case === 'tool') {
      const record = view.eligibleAgent;
      const unconfirmed = record && pendingTool(item) &&
        (record.state === AgentState.IDLE || isFinal(record) || (record.activeTurn !== undefined && item.turn !== record.activeTurn));
      row = {
        kind: 'tool', key, order: Number(item.number), title: content.value.title,
        status: unconfirmed ? tx('mission.lead_tool_status.unconfirmed') : threadToolStatus(content.value.status), errored: content.value.status === ToolStatus.FAILED,
        tool: { item: item.number, details: content.value },
      };
    } else if (content.case === 'note' && content.value.kind === ThreadNoteKind.SIGN_IN_RENEWED) {
      // The subject of a renewal is the sign-in's name (stage 2, part 6, rule 21).
      row = { kind: 'note', key, icon: 'key-round', text: tx('signins.renewed_note', { name: content.value.subject }) };
    } else if (content.case === 'note') {
      // The message itself says that it did not reach the agent.
      if (content.value.kind === ThreadNoteKind.MESSAGE_NOT_DELIVERED &&
        view.items.some((x) => x.turn === item.turn && undeliveredText(x))) continue;
      const shown = threadNote(content.value.kind, content.value.subject || undefined);
      if (shown) row = { kind: 'note', key, icon: content.value.kind === ThreadNoteKind.SETUP_RENEWED ? 'refresh-cw' : 'dot', text: shown.text, subject: shown.subject };
    } else if (content.case === 'text') {
      const refs = messageRefs(agent.project, messageReferences(item));
      if (item.kind !== ThreadItemKind.USER) {
        row = { kind: 'agent', key, speaker: agent.id, agent, name: agent.name, text: { mode: 'inert', text: content.value }, ts, everyClock: true, refs };
      } else if (item.postId) {
        // Board deliveries carry the model's routing instructions. Link to the original post
        // without displaying that prompt or interpreting ordinary chat text as a board post.
        const origin = agentOf(s, item.originAgentId);
        const sender = origin?.project === agent.project ? origin : undefined;
        const label = item.origin === MessageOrigin.OWNER ? tx('chat.real_thread.owner_post')
          : sender ? tx('chat.real_thread.board_message', { name: sender.name }) : tx('chat.real_thread.agent_post');
        row = { kind: 'post', key, label, project: agent.project, post: item.postId, ts };
      } else if (item.origin === MessageOrigin.NOTICE) {
        row = noticeRow(key, content.value);
      } else if (item.origin === MessageOrigin.LGTM_STUDIO) {
        row = { kind: 'peer', key, speaker: 'studio', agent: null, name: tx('app.sidebar.lgtm_studio'), label: tx('app.sidebar.lgtm_studio'),
          text: { mode: 'inert', text: content.value }, ts, everyClock: true };
      } else if (item.origin === MessageOrigin.AGENT) {
        const origin = agentOf(s, item.originAgentId);
        const sender = origin?.project === agent.project ? origin : undefined;
        const name = sender?.name ?? tx('chat.real_thread.another_agent');
        row = { kind: 'peer', key, speaker: 'sender:' + (item.originAgentId ?? ''), agent: sender,
          name, label: name, text: { mode: 'inert', text: content.value }, ts, everyClock: true, refs };
      } else {
        const files = item.attachments.length ? item.attachments.map((x) => sentFile(scope, x)) : undefined;
        // A message with files may have blank text, which draws no text block.
        // The opening message of a lead shows the goal, and the steps of the phase that the lead heard after it fold
        // under one line (issue 1967).
        const steps = item.phaseSteps && { phase: item.phaseSteps.phaseName, text: item.phaseSteps.text };
        const undelivered = undeliveredText(item);
        row = { kind: 'mine', key, answer: ownerReply(scope, agent.id, item),
          undelivered: undelivered ? { text: undelivered, again: composer ? () => returnMessage(agent.id, item) : undefined } : undefined,
          text: content.value || !files ? { mode: 'inert', text: content.value } : undefined, ts, refs, files, steps };
      }
    }
    if (!row) continue;
    const day = ts === undefined ? null : dayLabel(ts, now);
    if (day && day !== lastDay) rows.push({ kind: 'day', key: 'd' + key, label: day });
    if (day) lastDay = day;
    rows.push(row);
  }
  // A start that the harness refused names its sign-in, which opens on the Harnesses page (stage 2, part 6, rules 46 and 73).
  const failed = view.eligibleAgent;
  const signIn = refusedAgentSignIn(failed);
  if (failed && signIn) {
    rows.push({ kind: 'request', key: 'sign-in-refused', body: <RefusedStartNote s={s} signInId={signIn} runnerId={failed.runnerId} /> });
  }
  if (view.eligibleAgent?.state === AgentState.WORKING) {
    rows.push({ kind: 'working', key: 'working', typing: false, text: progress ?? tx('mission.lead_rows.working'), agent, name: agent.name });
  }
  return rows;
}

function noticeRow(key: string, text: string): ThreadRow {
  // The contract puts the answer after the first empty line. Keep the later paragraphs together.
  const divider = /\r?\n\r?\n/.exec(text);
  if (!divider) return { kind: 'note', key, text };
  const summary = text.slice(0, divider.index);
  const answer = text.slice(divider.index + divider[0].length);
  if (!answer.trim()) return { kind: 'note', key, text: summary };
  return { kind: 'request', key, body: <details>
    <summary class="muted" style="cursor:pointer;overflow-wrap:anywhere">{summary}</summary>
    <NoticeAnswer text={answer} />
  </details> };
}

// Keep elapsed time live without rerendering the transcript every second.
function Elapsed({ from }: { from: number }) {
  const seconds = Math.max(0, Math.floor((useNow(1000) - from) / 1000));
  return <span class="num">{Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}</span>;
}

export function RealAgentThread({ s, agent, scope, project, readOnly, focusId, hideComposer, chatLevel }: { chatLevel?: 'studio' | 'repository' | 'project' | undefined; s: State; agent: Agent; scope: SessionScope; project?: Project; readOnly?: boolean; focusId?: string; hideComposer?: boolean }) {
  const voiceLevel = voiceLevelFor(agent.role, chatLevel);
  const importProject = project ?? s.projects.find(p => p.id === agent.project);
  const projectId = project?.id;
  const hasWork = !!projectId && workOffered();
  useBoard(s, hasWork ? { projectId: projectId! } : null);
  useTeams(s, hasWork ? projectId! : null);
  const task = projectId && s.tasks.find((task) => task.project === projectId && task.owner === agent.id &&
    (task.state === 'active' || task.state === 'blocked' || task.state === 'review'));
  const team = projectId && agent.team ? s.teams.find((team) => team.project === projectId && team.id === agent.team) : undefined;
  const thread = useMemo(() => followLeadThread(scope, agent.id), [scope, agent.id]);
  useEffect(() => () => thread.close(), [thread]);
  const view = thread.read();
  const now = useNow();
  const actions = useRealLeadActions(scope, agent.id, thread);
  const shown = shownAgent(agent, view.eligibleAgent);
  // An open request, or else a dialog of the program in the terminal, names the state as the roster does (issue 1931).
  const record = view.eligibleAgent;
  const stopping = record?.stopping && !isFinal(record);
  const wait = record && !stopping ? agentWaitWord(s, shown) : null;
  const request = wait && openRequests(s, { agent: agent.id })[0];
  const starting = actions.resuming || record?.state === AgentState.STARTING;
  const working = record?.state === AgentState.WORKING;
  const machine = record && machineOf(s, record.runnerId);
  const disconnected = record && !isFinal(record) && (s.conn.status !== 'live' || machine?.status === 'offline');
  const lastAnswerAt = s.requests.reduce((last, r) => r.agent === agent.id ? Math.max(last, r.answeredAt ?? 0) : last, 0);
  const activity = wait ? {} : turnActivity(view, now, lastAnswerAt);
  const running = working && !wait && view.items.find(item => item.turn === record.activeTurn && pendingTool(item));
  const command = running && running.content.case === 'tool' ? running.content.value : undefined;
  const opener = working && view.items.find(item => item.number === record.activeTurn);
  const began = starting ? record?.startedAt : running ? running.beganAt : opener ? opener.turnOpenedAt ?? opener.beganAt : undefined;
  const progress = stopping ? tx('mission.state_word.stopping') : wait ?? activity.progress ??
    (record?.state === AgentState.IDLE && record.hasUsageHeldMessages ? tx('mission.lead_rows.usage_hold') : null);
  const viewport = useRef<HTMLDivElement>(null);
  const tool = activity.tool ?? (running ? running.number : undefined);
  const jumpLabel = request && request.kind !== 'question' ? tx('mission.lead_rows.show_approval')
    : tool !== undefined ? tx(record?.state === AgentState.IDLE ? 'mission.lead_rows.show_unconfirmed' : 'mission.lead_rows.show_tool')
      : activity.opener !== undefined ? tx('mission.lead_rows.show_turn') : null;
  const jump = () => {
    const target = viewport.current?.querySelector<HTMLElement>(request
      ? '#' + CSS.escape('req-' + request.id)
      : activity.opener !== undefined ? `[data-message-item="${activity.opener}"]` : `[data-tool-item="${tool}"]`);
    if (!target) return;
    for (let el: HTMLElement | null = target; el && el !== viewport.current; el = el.parentElement) {
      if (el instanceof HTMLDetailsElement) el.open = true;
    }
    const details = tool !== undefined && target.querySelector('details');
    if (details) details.open = true;
    target.scrollIntoView({ block: 'center' });
    target.focus({ preventScroll: true });
  };
  const retry = importProject?.lead === agent.id ? importRetries(s, importProject)[0] : undefined;
  const proposals = importProject?.lead === agent.id ? pendingProposals(s, importProject) : [];
  const [selected, selectProposal] = useState<number>();
  const index = selected === undefined ? 0 : Math.max(0, proposals.indexOf(selected));
  const proposal = proposals[index];
  const statements = importProject && proposal !== undefined ? projectStage(importProject.id)?.endResult?.statements : undefined;
  const pending = statements?.find(x => x.number === proposal && x.pending);
  const summary = pending && statements ? proposalSummary(pending, amendmentOf(pending, statements)) : undefined;
  const tag = pending && statementDeliverable(agent.project, pending.number);
  const { paused } = agent;
  const heldProject = agent.role === 'team-lead' ? projectOf(s, agent.project) : undefined;
  const heldTeam = heldProject && teamOf(s, agent.team);
  const hold = heldTeam && teamHold(s, heldProject, heldTeam);
  const awaitingDecision = (retry || proposal !== undefined) && !wait && !working && !starting && !actions.sending && !stopping && !disconnected && record?.state === AgentState.IDLE;
  const word = paused ? tx('pause.word') : hold && !working ? [tx('team_run.on_hold'), hold.until && tx('team_run.until', { work: hold.until })].filter(Boolean).join(' ') : awaitingDecision ? tx('chats.waiting') : disconnected ? tx('terminal.terminal_tab.disconnected')
    : stopping ? progress
    : starting ? tx('mission.state_word.starting')
    : actions.sending ? tx('messages.roster.sending')
    : request && request.kind === 'question' ? tx('chats.waiting')
    : progress ?? stateWord(record, agent);
  const unconfirmed = tool !== undefined && record?.state === AgentState.IDLE;
  const composerState = { ...s, agents: s.agents.map((a) => a.id === agent.id ? paused ? agent : shown : a) };
  const retained = retainedAgent(scope, agent.id)?.agent;
  useSignIns(retained?.signInId ? scope : null);
  const interactive = retained?.runMode === RunMode.INTERACTIVE;
  const runs = [interactive && tx('interactive.mode_interactive'), agentRunsLine(s, shown)].filter(Boolean).join(' · ');
  const place = agentTerminalPlace(s, agent);
  useTestRuns(scope, 'repositoryId' in place ? place.repositoryId : undefined);
  const browser = !readOnly && browserToolOffered() && s.conn.status === 'live' && record && !stopping &&
    machineOf(s, record.runnerId)?.status === 'online' &&
    [AgentState.STARTING, AgentState.IDLE, AgentState.WORKING].includes(record.state) &&
    !(agent.role === 'chat' && !agent.project) &&
    <BrowserTool key={agent.startedAt} scope={scope} agentId={agent.id} name={agent.name}
      leadPath={['repository-agent', 'project-lead', 'team-lead'].includes(agent.role)
        ? ('repositoryId' in place ? '/r/' + place.repositoryId : '/p/' + place.projectId) + '/design/browser' : undefined} />;
  const terminalButton = interactive && terminalsOffered() &&
    <button type="button" class="btn sm" onClick={() => openServerAgentTerminal(place, agent.id)}>
      <Icon name="square-terminal" size={14} /><span>{tx('interactive.open_terminal')}</span>
    </button>;
  // The dialog at which the program waits in the terminal stands above the button to the terminal. An agent with an
  // open request shows by the request (issue 1931).
  const dialog = interactive && agent.dialog !== undefined && !openRequests(s, { agent: agent.id }, true).length
    ? agent.dialog.split('\n').map((line) => line.trim()).filter(Boolean).join(' · ') : null;
  const terminal = terminalButton && dialog
    ? <div class="col" style="align-items:flex-end;gap:2px;min-width:0;max-width:50%">
      <span class="warn-text truncate" role="status" title={dialog} style="max-width:100%">{dialog}</span>
      {terminalButton}
    </div>
    : terminalButton;
  const status = <span class="truncate muted" title={runs}>{runs}</span>;
  const spinning = !disconnected && !stopping && !wait && (working || starting || actions.sending);
  const detail = starting ? [harnessName(shown.harness), machine?.name].filter(Boolean).join(' · ') : command && toolKindLabel(command.kind);
  const activityBar = word && <div class="chat-activity" data-agent-activity>
    {spinning && <Icon name="loader-circle" size={13} class="auth-spin" />}
    <span role="status" class={cx('truncate', (awaitingDecision || wait || activity.quiet || disconnected) && 'warn-text')} title={word}>{word}</span>
    {!!detail && <span class="truncate muted grow" title={command?.title ?? detail}>{detail}</span>}
    {spinning && began && <Elapsed from={timestampMs(began)} />}
    {jumpLabel && <button type="button" class="link truncate" onClick={jump} aria-label={jumpLabel} title={command?.title ?? jumpLabel}>
      {jumpLabel}{unconfirmed && <> · {tx('mission.lead_tool_status.unconfirmed')}</>}
    </button>}
  </div>;
  // "Setup" shows what the agent's start received, when the server keeps agent files (stage 2, part 10).
  const setup = agentFilesOffered();
  const menu = !readOnly && (actions.showStop || setup) && <Menu class="icon-btn" align="end" label={tx('mission.real_lead_column.agent_actions')} trigger={<Icon name="ellipsis" size={16} />} items={[
    ...(actions.showStop ? [
      ...(!interactive ? [{ label: tx('mission.real_lead_column.compact_conversation'), icon: 'minimize-2', disabled: !actions.canCompact, onSelect: actions.compact }] : []),
      { label: tx('mission.real_lead_column.stop_agent'), icon: 'circle-stop', disabled: !actions.canStop, onSelect: actions.stop },
    ] : []),
    ...(setup ? [{ label: tx('agent_files.menu_setup'), icon: 'file-text', onSelect: () => openSetup(agent.id) }] : []),
  ]} />;
  const meter = <ContextMeter key={shown.id} a={shown} actions={interactive || readOnly ? undefined : actions} />;
  // A lead that is starting, stopping or out of reach cannot take a call. Its button stays, greyed out.
  const voice = voiceLevel && <VoiceButton level={voiceLevel} scope={scope} agent={agent} viewport={viewport}
    ready={!stopping && !disconnected && !starting && !!record && !isFinal(record)} />;
  const content = <>
    {project ? <header class="chat-head">
      <Avatar agent={shown} size="lg" status={false} />
      <div class="col grow">
        <div class="row" style="gap:8px"><h1 class="truncate" title={agent.name}>{agent.name}</h1>
          {team ? <a class="link truncate" href={href(`/p/${project.id}/team/${team.id}`)}>{teamName(team)}</a> : <span class="muted truncate">{project.name}</span>}
          {hasWork && !team && agent.id === project.lead && <a class="link" href={href(`/p/${project.id}/team`)}>{tx('board.team.all_teams')}</a>}
          {task && <a class="tag" href={href(taskPath(task))} title={task.title}>{task.label}</a>}
        </div>
        {status}
      </div>
      {meter}
      {browser}
      {terminal}
      {menu}
    </header> : <div class="panel-head">
      <Avatar agent={shown} size="sm" status={false} />
      <span class="who truncate">{agent.name}</span>
      <span class="what truncate grow">{status}</span>
      {meter}
      {browser}
      {terminal}
      {menu}
    </div>}
    <ThreadView viewport={viewport} activity={activityBar} layout={project ? 'page' : 'column'} center={!!project} real rows={realRows(s, scope, view, shown, now, progress, !interactive && !readOnly && !hideComposer)} resetKey={agent.id} history={thread} focusId={focusId}
      label={tx('mission.lead_rows.conversation_with_the_name', { name: agent.name.toLowerCase() })}
      empty={view.ready || view.revision > 0n ? tx('mission.lead_rows.no_messages') : tx('mission.lead_rows.loading_thread')} />
    {!readOnly && !hideComposer && retry && importProject &&
      <section class="chat-decision" aria-label={tx('chat.real_agent_thread.import_review_paused')} aria-live="polite">
        <div class="row"><DeliverableTag d={sprintDeliverable(s, retry)} /><strong class="grow">{tx('chat.real_agent_thread.review_paused')}</strong>
          <a class="btn sm" href={href(resultRoute(importProject.id))}>{tx('chat.real_agent_thread.details')}</a></div>
        {tx('chat.real_agent_thread.allow_one_more_fix_and_review')}
      </section>}
    {!readOnly && !hideComposer && summary && pending && importProject &&
      <section class="chat-decision" aria-label={tx('chat.real_agent_thread.proposal_pending', { pending: tag?.number ?? pending.number })} aria-live="polite">
        <div class="row">
          {tag ? <><DeliverableTag d={tag} /><strong class="grow">{tx('chats.waiting')}</strong></>
            : <strong class="grow">{tx('chat.real_agent_thread.proposal_pending_2', { pending: pending.number }) + ' '}{tx('chats.waiting')}</strong>}
          {proposals.length > 1 && <button type="button" class="btn sm" onClick={() => selectProposal(proposals[(index + 1) % proposals.length])}>
            {tx('chat.real_agent_thread.next_index_proposals', { index: index + 1, proposals: proposals.length })}
          </button>}
          <a class="btn sm" href={href(proposalRoute(importProject.id, pending.number))}>{tx('chat.real_agent_thread.details')}</a>
        </div>
        <div>{summary.brief}</div>
        {summary.condition && <div class="mc-condition">{summary.condition}</div>}
      </section>}
    {!interactive && !readOnly && !hideComposer && (project ? <Composer s={composerState} agentId={agent.id} center leadActions={actions} voice={voice} /> : <div class="mc-box">
      <div class="mc-unit"><Composer s={composerState} agentId={agent.id} bare leadActions={actions} voice={voice} /></div>
    </div>)}
  </>;
  return project ? <section class="chat-main" aria-label={agent.name}>{content}</section> : content;
}
