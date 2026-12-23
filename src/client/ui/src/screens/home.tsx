import { Recommendations, useRecommendations } from './recommendations';
import { watchHome, busy } from '../live/chat';
import { openRepositoryChat } from '../repository-chat';
import { useState, useEffect } from 'preact/hooks';
import { Icon, cx, href, go, ago, useNow, live } from '../lib';
import { repoOf, machineOf, projectStatus, leadOf, agentStatus, agentsOfProject, STAGES, stageWord } from '../data';
import { homeTab } from '../define';
import * as act from '../actions';
import * as board from '../live/board';
import { Empty, StateWord } from '../ui';
import { ProjectKind, ProjectMergeState, type Project as ProjectRecord } from '@lgtm/api/projects';
import * as server from '../server/sync';
import { projectPhaseName, useEveryStage } from '../server/work-records';
import { restoreProject, settingsOffered } from '../server/settings';
import { dismissPhoneInvitation, notificationsOffered, phoneInvitationOpen } from '../server/notifications';
import type { Agent, Id, Project, Route, State, Status } from '../types';
import { t as tx } from '../texts';
import { addonsOffered, watchAddons } from '../server/addons';
import { CommandCenters } from './home/centers';

function PhoneOffer({ s }: { s: State }) {
  if (s.server.repositoryMode) return notificationsOffered() ? <ServerPhoneOffer /> : null;
  if (s.phoneOffer !== 'open' || !live.on && s.settings.ntfyServer) return null;
  return <div class="phone-offer" role="note" aria-busy={busy('phone-offer')}>
    <Icon name="smartphone" size={14} />
    <span>{tx('home.phone_offer.notifications_are_off')}</span>
    <a class="btn sm" href={href('/notifications')}>{tx('home.phone_offer.set_up')}</a>
    <button type="button" class="btn sm ghost" disabled={busy('phone-offer')} onClick={act.declinePhoneOffer}>{tx('home.phone_offer.dismiss')}</button>
  </div>;
}
// On a server, the invitation shows until ntfy is on or the owner dismisses it, and the dismissal is a setting.
function ServerPhoneOffer() {
  const [dismissing, setDismissing] = useState(false);
  if (!phoneInvitationOpen()) return null;
  const dismiss = async () => {
    setDismissing(true);
    const result = await dismissPhoneInvitation();
    setDismissing(false);
    if (result.refused) act.toast(result.refused, 'error');
  };
  return <div class="phone-offer" role="note" aria-busy={dismissing}>
    <Icon name="smartphone" size={14} />
    <span>{tx('home.phone_offer.notifications_are_off')}</span>
    <a class="btn sm" href={href('/notifications')}>{tx('home.phone_offer.set_up')}</a>
    <button type="button" class="btn sm ghost" disabled={dismissing} onClick={() => void dismiss()}>{tx('home.phone_offer.dismiss')}</button>
  </div>;
}

function RecentRepositories({ s }: { s: State }) {
  const latest = new Map<Id, number>();
  const projects = new Map<Id, Id>();
  const repositoryAgents = new Map<Id, Id>();
  const record = (repo: Id, at = 0) => latest.set(repo, Math.max(latest.get(repo) ?? 0, at));
  for (const p of s.projects) {
    projects.set(p.id, p.repo);
    record(p.repo, p.createdAt);
  }
  for (const r of s.repos) if (r.agent) repositoryAgents.set(r.agent, r.id);
  for (const agent of s.agents) {
    const repo = repositoryAgents.get(agent.id) ?? projects.get(agent.project);
    if (repo) record(repo, agent.lastOutputAt ?? agent.startedAt);
  }
  // New additions are appended to the repository list. Prefer them when activity times tie.
  const recent = s.repos.filter((r) => Object.keys(r.folders).length).reverse()
    .sort((a, b) => (latest.get(b.id) ?? 0) - (latest.get(a.id) ?? 0)).slice(0, 3);
  return <section class="home-recent" aria-labelledby="recent-title">
    <h2 id="recent-title">{tx('home.home.recent')}</h2>
    {recent.map((repo) => <button key={repo.id} type="button" class="btn sm"
      onClick={() => openRepositoryChat(repo.id)}>
      <Icon name="message-square" size={14} />
      <span title={repo.name}>{repo.name}</span>
      <strong>{repo.agent ? tx('home.home.resume') : tx('setup.done.talk_short')}</strong>
    </button>)}
    {!recent.length && <button type="button" class="btn sm" onClick={() => act.openDialog({ type: s.server.repositoryMode ? 'add-repository' : 'track-repository' })}>
      {tx('setup.repositories.add')}
    </button>}
  </section>;
}

// Home is a row of command centers. "Default" keeps the recent repositories and the offer of phone notifications above
// its widgets.
export function Home({ s, route }: { s: State; route: Route }) {
  useEffect(watchHome, []);
  const showRecommendations = settingsOffered() && route.query.get('view') === 'recommendations';
  // Older servers and sample mode expose the reports link outside the grid.
  const catalog = watchAddons();
  const legacyLink = !addonsOffered() || !!catalog && !catalog.addons.some(a => a.id === 'studio-recommendations');
  const { data: summary } = useRecommendations('', false, 0, legacyLink && !showRecommendations);
  if (showRecommendations) return <div class="view home">
    <div class="home-head rec-nav">
      <a class="link" href={href('/home')}>{tx('home.centers.title')}</a>
      <h1>{tx('recommend.title')}</h1>
    </div>
    <div class="view-body rec-home"><Recommendations s={s} /></div>
  </div>;
  return <CommandCenters s={s} route={route} top={<>
    {!live.on && (!s.server.repositoryMode || s.server.agentMode) && <RecentRepositories s={s} />}
    {legacyLink && settingsOffered() && <div class="home-head rec-nav">
      <a class="link" href={href('/home?view=recommendations')}>{tx('recommend.title')}
        {!!summary?.suggestionCount && <span class="count">{summary.suggestionCount}</span>}</a>
    </div>}
    <PhoneOffer s={s} />
  </>} />;
}

// ---- All projects ------------------------------------------------------------------
export function StageDots({ stage }: { stage: string }) {
  const i = STAGES.indexOf(stage);
  return <span class="stage-dots" title={tx('home.stage_dots.stage', { stage: stageWord(stage) })}>
    {STAGES.map((x, n) => <i key={x} class={cx(n < i && 'done', n === i && 'now')} />)}
    <span>{stageWord(stage)}</span>
  </span>;
}
// ---- projects of the server --------------------------------------------------------
// A project of the server shows the state of its merge in place of the sample's stage words, its lead's state and last
// output as its activity, its branch as the way into its code, and "Archive" once all its agents are final.
const MERGE_STATUS: Partial<Record<ProjectMergeState, Status>> = {
  [ProjectMergeState.WAITING_FOR_OWNER]: { word: tx('repositories.merge.waiting'), tone: 'warn' },
  [ProjectMergeState.MERGING]: { word: tx('repositories.merge.merging'), tone: 'ok' },
  [ProjectMergeState.MERGED]: { word: tx('repositories.merge.merged'), tone: null },
  [ProjectMergeState.REFUSED]: { word: tx('repositories.merge.refused'), tone: 'warn' },
  [ProjectMergeState.DECLINED]: { word: tx('repositories.merge.declined'), tone: null },
};
const LEAD_WORDS: Record<string, string> = {
  starting: tx('mission.state_word.starting'), working: tx('mission.state_word.working'), idle: tx('mission.state_word.idle'),
  stopped: tx('mission.state_word.stopped'), failed: tx('mission.state_word.failed'),
};
const serverProject = (s: State, p: Project): ProjectRecord | undefined => (s.server.agentMode ? server.projectRecord(p.id) : undefined);
/** The status of a project: an open request first, then its merge, then the state of its agents. */
function statusOf(s: State, p: Project): Status {
  const status = projectStatus(s, p);
  if (status.tone === 'warn' || p.archived) return status;
  const merge = serverProject(s, p)?.merge;
  return (merge && MERGE_STATUS[merge.state]) || status;
}
function leadActivity(lead: Agent, now: number): string {
  const word = LEAD_WORDS[lead.state] ?? lead.state;
  return lead.lastOutputAt ? tx('repositories.all_projects.activity', { state: word, ago: ago(lead.lastOutputAt, now) }) : word;
}
const finalState = (a: Agent) => a.state === 'stopped' || a.state === 'failed';
function archiveServerProject(p: Project) {
  act.openDialog({
    type: 'confirm', title: tx('repositories.archive.archive_name', { name: p.name }), body: tx('repositories.archive.body'),
    action: tx('repositories.archive.archive_project'), pendingLabel: tx('repositories.archive.archiving'), danger: false, waitForReply: true,
    onConfirm: async () => {
      const scope = server.captureSession();
      if (!scope) return false;
      try {
        await server.archiveProject(scope, p.id);
        if (scope.isCurrent()) act.toast(tx('repositories.archive.project_archived'));
        return scope.isCurrent();
      } catch (e) {
        if (scope.isCurrent()) act.toast(server.reason(e), 'error');
        return false;
      }
    },
  });
}

// An archived project of the server is restored from its row. Stage 2, part 9.
function RestoreServerProject({ p }: { p: Project }) {
  const [busy, setBusy] = useState(false);
  const restore = async () => {
    const scope = server.captureSession();
    if (!scope || busy) return;
    setBusy(true);
    try {
      await restoreProject(p.id);
      if (scope.isCurrent()) act.toast(tx('settings.project.restored', { name: p.name }));
    } catch (e) {
      if (scope.isCurrent()) act.toast(server.reason(e), 'error');
    } finally {
      if (scope.isCurrent()) setBusy(false);
    }
  };
  return <button type="button" class="btn sm" aria-label={tx('settings.project.restore_name', { name: p.name })} aria-busy={busy} disabled={busy}
    onClick={(e) => { e.stopPropagation(); void restore(); }}>{tx('home.project_table.restore')}</button>;
}

/** The phase of a project of the server, from its stage record, or a dash while it is not known. */
function ServerPhase({ project }: { project: Project }) {
  const name = projectPhaseName(project.id);
  return name ? <span>{name}</span> : <span class="muted">—</span>;
}

export function ProjectTable({ s, projects, showRepo = true }: { s: State; projects: Project[]; showRepo?: boolean }) {
  const now = useNow();
  const real = s.server.agentMode;
  useEveryStage(s, projects.filter((p) => !p.archived).map((p) => p.id));
  return <div class="project-list"><table class="table">
    <thead>
      <tr>
        <th>{tx('home.project_table.project')}</th>
        {showRepo && <th>{tx('home.project_table.repository')}</th>}
        <th>{tx('home.project_table.stage')}</th>
        <th>{tx('home.project_table.status')}</th>
        <th>{tx('home.project_table.project_lead')}</th>
        <th class="num">{tx('home.project_table.agents')}</th>
        <th>{tx('home.project_table.machine')}</th>
        <th>{tx('home.project_table.branch')}</th>
        <th />
      </tr>
    </thead>
    <tbody>
      {projects.map((p) => {
      const st = statusOf(s, p); const lead = leadOf(s, p); const ags = agentsOfProject(s, p.id); const working = ags.filter((a) => a.state === 'working').length;
      const record = serverProject(s, p);
      const archivable = real && !p.archived && record?.kind !== ProjectKind.REPOSITORY && ags.every(finalState);
      return <tr key={p.id} class={cx('click', st.tone === 'warn' && 's-warn', st.tone === 'ok' && 's-ok')} onClick={() => go(`/p/${p.id}/${homeTab()}`)}>
        <td class="state-cell">
          <a href={href(`/p/${p.id}/${homeTab()}`)} style="font-weight:var(--weight-medium)" onClick={(e) => e.stopPropagation()}>
            {p.name}
          </a>
        </td>
        {showRepo && <td class="mono muted"><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.repository')} />{repoOf(s, p).name}</td>}
        <td><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.stage')} />{p.archived ? <span class="muted">—</span> : real ? <ServerPhase project={p} /> : <StageDots stage={p.stage} />}</td>
        <td><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.status')} /><StateWord status={st} /></td>
        <td class="muted"><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.project_lead')} />{p.archived ? '—' : real ? leadActivity(lead, now) : (lead.activity || agentStatus(s, lead).word)}</td>
        <td class="num muted"><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.agents')} />{p.archived ? '—' : tx('home.project_table.working_of_ags', { working, ags: ags.length })}</td>
        <td class="muted"><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.machine')} />{machineOf(s, p.machine)?.name ?? record?.removedMachineName}</td>
        <td class="mono muted"><span class="table-key" aria-hidden="true" data-label={tx('home.project_table.branch')} />{real && p.branch ? <button type="button" class="link mono" aria-label={tx('repositories.code.code_of_name', { name: p.name })}
          onClick={(e) => { e.stopPropagation(); act.openDialog({ type: 'project-code', project: p.id }); }}>{p.branch}</button> : p.branch}</td>
        <td style="text-align:right">
          {archivable && <button type="button" class="btn sm" aria-label={tx('repositories.archive.archive_name_label', { name: p.name })}
            onClick={(e) => { e.stopPropagation(); archiveServerProject(p); }}>{tx('repositories.archive.archive')}</button>}
          {!real && p.archived && <button type="button" class="btn sm" aria-busy={board.busy('project:' + p.id)} disabled={board.busy('project:' + p.id)} onClick={(e) => { e.stopPropagation(); act.archiveProject(p.id, false); }}>
          {tx('home.project_table.restore')}
        </button>}
          {real && p.archived && settingsOffered() && record?.kind !== ProjectKind.REPOSITORY && <RestoreServerProject p={p} />}
        </td>
      </tr>;
    })}
      {projects.length === 0 && <tr><td colspan={9} class="muted" data-empty>{tx('home.project_table.no_project_matches')}</td></tr>}
    </tbody>
  </table></div>;
}
export function AllProjects({ s }: { s: State }) {
  const [q, setQ] = useState(''); const [status, setStatus] = useState('all');
  // On a server, All lists the projects that are not archived, and the Archived filter lists the others.
  const real = s.server.agentMode;
  let ps = [...s.projects].sort((a, b) => (a.archived ? 1 : 0) - (b.archived ? 1 : 0));
  const inAll = (p: Project) => !real || !p.archived;
  const counts: Record<string, number> = { all: ps.filter(inAll).length, needs: ps.filter((p) => statusOf(s, p).tone === 'warn').length, archived: ps.filter((p) => p.archived).length };
  ps = ps.filter((p) => (!q || `${p.name} ${repoOf(s, p).name} ${p.branch} ${p.goal}`.toLowerCase().includes(q.toLowerCase()))
    && ((status === 'all' && inAll(p)) || (status === 'needs' && statusOf(s, p).tone === 'warn') || (status === 'archived' && p.archived)));
  return <div class="view">
    <div class="home-head">
      <h1>{tx('home.all_projects.all_projects')}</h1>
      <span class="count">{counts.all}</span>
      <span class="grow" />
      <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'new-project' })}>
        <Icon name="plus" size={14} />
        {tx('home.all_projects.new_project')}
      </button>
    </div>
    <div class="toolbar">
      <div class="search">
        <Icon name="search" size={14} />
        <input class="input" placeholder={tx('home.all_projects.search')} aria-label={tx('home.all_projects.search_projects')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
      </div>
      <div class="seg" role="group" aria-label={tx('home.all_projects.status')}>
        {[['all', tx('home.project_filter.all')], ['needs', tx('home.all_projects.open_requests')], ['archived', tx('home.project_filter.archived')]].map(([k, l]) => <button type="button" key={k} aria-pressed={status === k} onClick={() => setStatus(k)}>
          {l}
          <span class="seg-n">{counts[k]}</span>
        </button>)}
      </div>
    </div>
    <div class="view-body" data-main><ProjectTable s={s} projects={ps} /></div>
  </div>;
}
export { Empty };
