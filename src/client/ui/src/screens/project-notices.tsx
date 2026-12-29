// The strip under the views of a project: one notice for all stalled work, or the pause of the project.
//
// The strip stands above the conversation and the view, so it never covers a message or the message field.
// It holds statements and actions, and it takes no answer.
import { useState } from 'preact/hooks';
import { Icon, clock, dayLabel, href, useNow } from '../lib';
import type { Pause, Stall, StallCause, TeamRun } from '../project-run';
import { runOf } from '../project-run';
import { agentsOfProject } from '../data';
import { t } from '../texts';
import type { Project, State } from '../types';
import '../css/project-notices.css';

const CAUSE = {
  agent_stopped: 'stall.cause.agent_stopped', no_result: 'stall.cause.no_result', no_reviewer: 'stall.cause.no_reviewer', lead_idle: 'stall.cause.lead_idle',
  folder_held: 'stall.cause.folder_held', browser_offline: 'stall.cause.browser_offline', runner_offline: 'stall.cause.runner_offline',
} as const satisfies Record<StallCause, string>;
const ACTION = {
  agent_stopped: 'stall.action.agent_stopped', no_result: 'stall.action.agent_stopped', no_reviewer: 'stall.action.no_reviewer', lead_idle: 'stall.action.lead_idle',
  folder_held: 'stall.action.folder_held', browser_offline: 'stall.action.machines', runner_offline: 'stall.action.machines',
} as const satisfies Record<StallCause, string>;

/** What the notices do. The screens pass the calls of the server. */
export interface NoticeActions { recover?: (stall: Stall) => void; wait?: (stalls: Stall[]) => void; pause?: () => void; resume?: () => void }

const when = (ms: number, now: number) => dayLabel(ms, now) === t('lib.day_label.today') ? clock(ms) : dayLabel(ms, now) + ' ' + clock(ms);

const Work = ({ x }: { x: Stall }) => <a class="pn-work" href={href(x.to)} title={[x.label, x.title].filter(Boolean).join(' · ')}>
  {x.label && <span class="tag">{x.label}</span>}<span class="truncate">{x.title}</span>
</a>;
const Cause = ({ x }: { x: Stall }) => {
  const text = t(CAUSE[x.cause], { agent: x.agent, machine: x.machine });
  return <span class="pn-cause" title={text}>{text}</span>;
};
const Recover = ({ x, on }: { x: Stall; on: NoticeActions }) => x.cause === 'browser_offline' || x.cause === 'runner_offline'
  ? <a class="btn sm" href={href('/machines')}>{t(ACTION[x.cause])}</a>
  : <button type="button" class="btn sm" onClick={() => on.recover?.(x)}>{t(ACTION[x.cause], { agent: x.agent })}</button>;

function StallNotice({ stalls, on }: { stalls: Stall[]; on: NoticeActions }) {
  const now = useNow();
  const [open, setOpen] = useState(true);
  const list = [...stalls].sort((a, b) => a.since - b.since);
  const first = list[0]!;
  if (list.length === 1) return <section class="pn stall one" aria-label={t('stall.label')} role="status">
    <Icon name="triangle-alert" size={15} />
    <b>{t('stall.since', { time: when(first.since, now) })}</b>
    <Work x={first} />
    <Cause x={first} />
    <span class="pn-actions"><Recover x={first} on={on} />
      <button type="button" class="btn sm ghost" onClick={() => on.wait?.(list)}>{t('stall.action.wait')}</button></span>
  </section>;
  return <section class="pn stall many" aria-label={t('stall.label')} role="status">
    <div class="pn-head">
      <Icon name="triangle-alert" size={15} />
      <b>{t('stall.count_since', { count: list.length, time: when(first.since, now) })}</b>
      <span class="pn-actions">
        <button type="button" class="btn sm ghost" onClick={() => on.wait?.(list)}>{t('stall.action.wait_all')}</button>
        <button type="button" class="icon-btn sm" aria-expanded={open} aria-label={t(open ? 'stall.hide' : 'stall.show')} onClick={() => setOpen(!open)}><Icon name={open ? 'chevron-up' : 'chevron-down'} size={14} /></button>
      </span>
    </div>
    {open && <ul class="pn-list">{list.map((x) => <li key={x.id}>
      <Work x={x} /><Cause x={x} /><time>{when(x.since, now)}</time><Recover x={x} on={on} />
    </li>)}</ul>}
  </section>;
}

function PauseNotice({ s, pause, on }: { s: State; pause: Pause; on: NoticeActions }) {
  const now = useNow();
  const total = pause.agents.length;
  const pausing = pause.stopped < total;
  return <section class="pn pause" aria-label={t('pause.label')} role="status">
    <Icon name={pausing ? 'loader-circle' : 'pause'} size={15} class={pausing ? 'auth-spin' : undefined} />
    <b>{pausing ? t('pause.pausing') : t('pause.since', { time: when(pause.since, now) })}</b>
    <span class="muted">{pausing ? t('pause.stopped_of', { stopped: pause.stopped, count: total }) : t('pause.stopped', { count: total })}</span>
    {pause.offline.map((id) => <span key={id} class="warn-text">{t('pause.offline', { machine: s.machines.find((m) => m.id === id)?.name ?? id })}</span>)}
    <span class="pn-actions"><button type="button" class="btn sm primary" onClick={() => on.resume?.()}><Icon name="play" size={12} />{t('pause.resume', { count: total })}</button></span>
  </section>;
}

/** A paused project reports no stall, so at most one strip shows. */
export function ProjectNotices({ s, project, on = {} }: { s: State; project: Project; on?: NoticeActions }) {
  const { pause, stalls } = runOf(s, project.id);
  if (pause) return <PauseNotice s={s} pause={pause} on={on} />;
  return stalls?.length ? <StallNotice stalls={stalls} on={on} /> : null;
}

/** Pause for the whole project. It shows while an agent of the project runs and no pause is on. */
export function PauseButton({ s, project, on = {} }: { s: State; project: Project; on?: NoticeActions }) {
  if (project.archived || runOf(s, project.id).pause) return null;
  if (!agentsOfProject(s, project.id).some((a) => ['starting', 'working', 'idle'].includes(a.state))) return null;
  return <button type="button" class="btn sm pn-pause" onClick={() => on.pause?.()}><Icon name="pause" size={12} />{t(project.kind === 'import' ? 'pause.import' : 'pause.project')}</button>;
}

/** The state of a team that finished or that is on hold, as one short word. */
export const teamWord = (team: TeamRun | undefined): string | null => team?.finished ? t('team_run.finished') : team?.hold ? t('team_run.on_hold') : null;

/** The state of a team on its own page: finished, or on hold with what it is held for. */
export function TeamStanding({ team }: { team: TeamRun }) {
  const now = useNow();
  if (team.finished) return <p class="pn-team"><Icon name="circle-check" size={14} class="success-text" /><b>{t('team_run.finished')}</b><span class="muted">{when(team.finished, now)}</span></p>;
  if (!team.hold) return null;
  return <p class="pn-team"><Icon name="pause" size={14} class="muted" /><b>{t('team_run.on_hold')}</b>
    <span>{t('team_run.until', { work: <a class="link" href={href(team.hold.to)}>{team.hold.until}</a> })}</span>
    <span class="muted">{t('team_run.since', { time: when(team.hold.since, now) })}</span><span class="muted">{team.hold.reason}</span></p>;
}
