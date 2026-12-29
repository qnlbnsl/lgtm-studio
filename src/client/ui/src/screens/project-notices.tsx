// The strip under the views of a project: one notice for all stalled work, or the pause of the project.
//
// The strip stands above the conversation and the view, so it never covers a message or the message field.
// It holds statements and actions, and it takes no answer.
import { StalledWorkAction as Action, StalledWorkCause as Cause, StalledWorkKind as Kind, type ProjectStall, type StalledWork } from '@lgtm/api/projects';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { AgentPause } from '@lgtm/api/agents';
import { useState } from 'preact/hooks';
import { Icon, clock, cx, dayLabel, href, useNow } from '../lib';
import { stalledSince, teamHold } from '../project-run';
import { agentOf, agentsOfProject, resultRoute, taskPath } from '../data';
import { actOnStalledWork, pauseProject, resumeProject, stalledSubject, workBusy } from '../server/work-records';
import { t } from '../texts';
import type { Project, State, Team } from '../types';
import '../css/project-notices.css';

/** The rest of a double click can land on another action that took the place of the first one, so it does nothing. */
const once = (run: () => unknown) => (e: MouseEvent) => { if (e.detail < 2) void run(); };

const when = (ms: number, now: number) => dayLabel(ms, now) === t('lib.day_label.today') ? clock(ms) : dayLabel(ms, now) + ' ' + clock(ms);
const machineName = (s: State, id: string | undefined) => s.machines.find((m) => m.id === id)?.name;

const AGENT_CAUSE = {
  [Cause.AGENT_STOPPED]: 'stall.cause.agent_stopped', [Cause.AGENT_NO_RESULT]: 'stall.cause.no_result', [Cause.LEAD_IDLE]: 'stall.cause.lead_idle',
  [Cause.AGENT_ERRORED]: 'stall.cause.agent_errored', [Cause.AGENT_HOLDS_FOLDER]: 'stall.cause.folder_held', [Cause.AGENT_SILENT]: 'stall.cause.agent_silent',
} as const;

/** The cause in a few words. A cause that names no known agent or machine says the sentence of the server. */
function causeOf(s: State, x: StalledWork): string {
  if (x.cause === Cause.NO_REVIEWER) return t('stall.cause.no_reviewer');
  if (x.cause === Cause.REVIEW_BROWSER_OFFLINE) return t('stall.cause.browser_offline');
  const machine = machineName(s, x.runnerId);
  if (x.cause === Cause.MACHINE_OFFLINE && machine) return t('stall.cause.runner_offline', { machine });
  const key = AGENT_CAUSE[x.cause as keyof typeof AGENT_CAUSE];
  const agent = agentOf(s, x.agentId);
  return key && agent ? t(key, { agent: agent.name }) : x.text;
}

/** The place of the stalled work. */
function placeOf(s: State, project: Project, x: StalledWork): string {
  // Only the owner continues a delivery and a deliverable that paused after its reviews. A review with an agent waits for a sign-in.
  if (x.kind === Kind.DELIVERY || x.kind === Kind.REVIEW && x.cause === Cause.OTHER && !x.agentId) return resultRoute(project.id);
  const task = x.taskId ? s.tasks.find((y) => y.id === x.taskId) : undefined;
  if (task) return taskPath(task);
  if (x.taskId) return `/p/${project.id}/task/${x.taskId}`;
  if (x.sprintId) return `/p/${project.id}/sprint/${x.sprintId}`;
  if (x.runnerId) return '/machines';
  return x.agentId ? `/p/${project.id}/conversation/${x.agentId}` : '/p/' + project.id;
}

function Work({ s, project, x }: { s: State; project: Project; x: StalledWork }) {
  const label = (x.taskId ? s.tasks.find((y) => y.id === x.taskId) : x.sprintId ? s.sprints.find((y) => y.id === x.sprintId) : undefined)?.label;
  const cause = causeOf(s, x);
  // A machine, an agent or a project is its own stalled work, and the cause already names it.
  const named = !label && cause !== x.text && cause.startsWith(x.title + ' ');
  return <>
    <a class="pn-work" href={href(placeOf(s, project, x))} title={x.text}>
      {label && <span class="tag">{label}</span>}<span class="truncate">{named ? cause : x.title}</span>
    </a>
    {named ? <span /> : <span class={cx('pn-cause', cause === x.text && 'said')} title={x.text}>{cause}</span>}
  </>;
}

/** The server offers only an action that can work now, so stalled work without one has no button. */
function Recover({ s, project, stall, x }: { s: State; project: Project; stall: ProjectStall; x: StalledWork }) {
  if (x.action === Action.OPEN_MACHINES) return <a class="btn sm" href={href('/machines')}>{t('stall.action.machines')}</a>;
  const agent = agentOf(s, x.actionAgentId)?.name;
  const text = x.action === Action.START_REVIEWER ? t('stall.action.start_reviewer') : x.action === Action.START_AGENT ? t('stall.action.start_agent')
    : x.action === Action.WAKE_LEAD && agent ? t('stall.action.wake', { agent }) : x.action === Action.RESUME_AGENT && agent ? t('stall.action.resume', { agent }) : undefined;
  if (!text) return <span />;
  const busy = workBusy(stalledSubject(stall.id, x.id));
  // A press that began on one action ends with it, so other work that takes its place gets a button of its own.
  return <button key={[project.id, stall.id, x.id, x.action, x.revision].join(' ')} type="button" class="btn sm" disabled={busy} aria-busy={busy}
    onClick={once(() => actOnStalledWork(project.id, stall.id, x))}>{text}</button>;
}

function StallNotice({ s, project, stall }: { s: State; project: Project; stall: ProjectStall }) {
  const now = useNow();
  const [open, setOpen] = useState(true);
  const first = stall.work[0]!;
  const since = when(stalledSince(stall.work), now);
  if (stall.work.length === 1) return <section class="pn stall one" aria-label={t('stall.label')} role="status">
    <Icon name="triangle-alert" size={15} />
    <b>{t('stall.since', { time: since })}</b>
    <Work s={s} project={project} x={first} />
    <span class="pn-actions"><Recover s={s} project={project} stall={stall} x={first} /></span>
  </section>;
  return <section class="pn stall many" aria-label={t('stall.label')} role="status">
    <div class="pn-head">
      <Icon name="triangle-alert" size={15} />
      <b>{t('stall.count_since', { count: stall.work.length, time: since })}</b>
      <span class="pn-actions">
        <button type="button" class="icon-btn sm" aria-expanded={open} aria-label={t(open ? 'stall.hide' : 'stall.show')} onClick={() => setOpen(!open)}><Icon name={open ? 'chevron-up' : 'chevron-down'} size={14} /></button>
      </span>
    </div>
    {open && <ul class="pn-list">{stall.work.map((x) => <li key={x.id}>
      <Work s={s} project={project} x={x} /><time>{x.since && when(timestampMs(x.since), now)}</time><Recover s={s} project={project} stall={stall} x={x} />
    </li>)}</ul>}
  </section>;
}

function PauseNotice({ s, project, pause }: { s: State; project: Project; pause: AgentPause }) {
  const now = useNow();
  const { agents, stopped } = pause;
  const pausing = stopped < agents;
  const busy = workBusy('pause:' + project.id);
  const offline = pausing ? s.machines.filter((m) => pause.runnerIds.includes(m.id) && m.status === 'offline') : [];
  return <section class="pn pause" aria-label={t('pause.label')} role="status">
    <Icon name={pausing ? 'loader-circle' : 'pause'} size={15} class={pausing ? 'auth-spin' : undefined} />
    <b>{pausing || !pause.pausedAt ? t('pause.pausing') : t('pause.since', { time: when(timestampMs(pause.pausedAt), now) })}</b>
    {agents > 0 && <span class="muted">{pausing ? t('pause.stopped_of', { stopped, count: agents }) : t('pause.stopped', { count: agents })}</span>}
    {offline.map((m) => <span key={m.id} class="warn-text">{t('pause.offline', { machine: m.name })}</span>)}
    <span class="pn-actions"><button key={project.id} type="button" class="btn sm primary" disabled={busy} aria-busy={busy} onClick={once(() => resumeProject(project.id))}>
      <Icon name="play" size={12} />{agents ? t('pause.resume', { count: agents }) : t('pause.resume_project')}</button></span>
  </section>;
}

/** The server announces no stall for a paused project, so at most one strip shows. */
export function ProjectNotices({ s, project }: { s: State; project: Project }) {
  if (project.archived) return null;
  if (project.pause) return <PauseNotice s={s} project={project} pause={project.pause} />;
  return project.stall?.work.length ? <StallNotice key={project.id + ' ' + project.stall.id} s={s} project={project} stall={project.stall} /> : null;
}

/** Pause for the whole project. It shows while an agent or a chat of the project runs and no pause is on. */
export function PauseButton({ s, project }: { s: State; project: Project }) {
  if (project.archived || project.pause) return null;
  const chats = [...s.chatAgents?.values() ?? []].filter((a) => a.project === project.id);
  if (![...agentsOfProject(s, project.id), ...chats].some((a) => ['starting', 'working', 'idle'].includes(a.state))) return null;
  const busy = workBusy('pause:' + project.id);
  return <button key={project.id} type="button" class="btn sm pn-pause" disabled={busy} aria-busy={busy} onClick={once(() => pauseProject(project.id))}>
    <Icon name="pause" size={12} />{t(project.kind === 'import' ? 'pause.import' : 'pause.project')}</button>;
}

/** The state of a team that finished, that is paused or that is on hold, as one short word. */
export const teamWord = (s: State, project: Project, team: Team | undefined): string | null => !team ? null
  : team.finished ? t('team_run.finished') : team.pause || agentOf(s, team.lead)?.paused ? t('pause.word')
  : teamHold(s, project, team) ? t('team_run.on_hold') : null;

/** The state of a team on its own page: finished, or on hold with what it is held for. */
export function TeamStanding({ s, project, team }: { s: State; project: Project; team: Team }) {
  const now = useNow();
  if (team.finished) return <p class="pn-team"><Icon name="circle-check" size={14} class="success-text" /><b>{t('team_run.finished')}</b></p>;
  const hold = teamHold(s, project, team);
  if (!hold) return null;
  return <p class="pn-team"><Icon name="pause" size={14} class="muted" /><b>{t('team_run.on_hold')}</b>
    {hold.until && <span>{t('team_run.until', { work: <a class="link" href={href(hold.to)}>{hold.until}</a> })}</span>}
    {hold.since > 0 && <span class="muted">{t('team_run.since', { time: when(hold.since, now) })}</span>}<span class="muted">{hold.reason}</span></p>;
}
