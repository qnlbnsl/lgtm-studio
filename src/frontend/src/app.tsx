import { activityLabel, projectActivity, type Activity } from './project-activity';
import { pageHost } from './server/address';
import { ChatScope, ChatState } from '@lgtm/api/chats';
import { chatsOffered, promotionAwaitingJoin, useChats } from './server/chats';
import { ChatsPage, chatStatus } from './screens/scoped-chat';
import { VoiceHost } from './screens/lead-voice';
import { GlobalChat } from './screens/global-chat';
import { ModelsPage } from './screens/model-defaults';
import { setDraftNotice } from './drafts';
import { connectionWord } from './live/startup';
import { Workflows } from './screens/workflows';
import * as liveGit from './live/git';
import * as chat from './live/chat';
// The application shell: sidebar, top bar, the project tab row, the lead panel, and routing.
import { render, type ComponentChildren, type ComponentType } from 'preact';
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { FailedClientRequestKind } from '@lgtm/api/clients';
import {
  Icon, cx, clamp, store, update, useStore, useRoute, useQuery, go, href, ago, useNow, useKey, useMedia, HOUR, isMac, live, guardStore, engineWrite, refusal, refuse, swap, parseRoute,
} from './lib';
import { holdSideSlot, setSideSlot } from './side-slot';
import {
  seed, emptyState, projectOf, repoOf, agentOf, teamOf, teamName, teamsOf, agentsOfTeam, leadOf, answerableRequests, ownerDecisions, pendingProposals, importRetries, agentStatus, projectStatus,
  KIND_LABEL, requestLabel, routeForRequest, routeForAgent, byId, agentLabel, machineOf, HARNESSES, selectHarnessCatalog, questionsView, MAIN, isMain,
  agentTerminalPlace, stageWord,
} from './data';
import * as act from './actions';
import * as engine from './engine';
import { Avatar, Menu, DialogHost, Toasts, Resizer, Composer, Tabs, Kbd, StateWord, canMessage, ReadOnlyBar, Empty, NotConnected, PAGE_NAMES, installRowTips, type TabItem } from './ui';
import { ProjectCode } from './dialogs';
import { ThreadView, samplePageThread } from './thread';
import { Home, AllProjects } from './screens/home';
import { Board, SprintPage, TaskPage, TeamPage, AgentPage, RepoPage, ServerTeams, ServerTeamPage } from './screens/project';
import { ChatTab, RealAgentThread } from './screens/chat';
import { QuestionsTab, questionsOf, waitingQuestions } from './screens/questions';
import { ProjectShell, StageMark, TalkToggle, TalkPick, showLead, showSampleRequest, showView, EndResultView, leadAsShown } from './screens/mission';
import { seedDefine, homeTab } from './define';
import { GitTab, seedGit } from './screens/git';
import { FilesTab, ServerFilesTab } from './screens/files';
import { filesOffered, gitOffered } from './server/checkouts';
import { TerminalTab, TerminalPanel, termPlace, seedTerminal, ServerTerminalPanel, serverTermPlace, openServerAgentTerminal } from './screens/terminal';
import { terminalsOffered, type Place as TerminalPlace } from './server/terminals';
import { DesignTab, ServerDesignTab, seedMocks } from './screens/mocks';
import { RepoDesign } from './screens/design';
import { RepoView } from './screens/repo';
import { AgentFilesPage, agentFilesOffered, useRepositoryFileBellEntries } from './agent-files';
import { MachineWorktrees, ProjectCenter, ProjectWidgets, resetFilter } from './screens/center';
import { ImportCenter, ImportSteps, ImportTreeState, importNavigation, isImportProject } from './screens/import-center';
import { MessagesTab, AgentsTab, seedBoard } from './screens/messages';
import { WorkflowSettings, WorkflowTab, ActionsTab, StatusNav, actionsFailed, isFinishedPhase, seedWorkflow, ServerFinished, ServerStatusNav, ServerOverview, ServerReviews, useReviewBellEntries, useFailedFullRun } from './screens/workflow';
import { actionsOffered } from './server/actions';
import { inDefine, phaseName, projectStage, useStage, useEveryStage, useImportBoards, useWorkspaceTeams, workOffered } from './server/work-records';
import { Machines, Harnesses, Notifications, ServiceSettings, SettingsShell, ProjectSettings, RealProjectSettings, ServerProjectGeneral, seedService, Saved, machineAction } from './screens/service';
import { settingsOffered } from './server/settings';
import { addonsOffered } from './server/addons';
import { workflowsOffered } from './server/workflows';
import { browserAvailable, designPage, PreviewSettings, previewsOffered } from './screens/browser';
import { mapsOffered } from './screens/map';
import { mockupsOffered } from './server/mockups';
import { Login, FirstRun, seedAuth, serverFirstRunOpens, serverFirstRunPending } from './screens/auth';
import { Connect } from './screens/connect';
import { Welcome } from './screens/setup';
import { welcomePassed } from './welcome';
import * as server from './server/sync';
import { lostAgents, projectAwaitingJoin, projectWorkers, workerStateWord } from './server/agent-records';
import { RealHarnesses, agentRunsLine } from './harnesses';
import { Usage, seedUsage } from './screens/usage';
import { LiveUsage, useUsageWarnings } from './screens/live-usage';
import { usageOffered } from './server/usage';
import { emptyWorkflow } from './screens/workflow';
import { ServerActions, useProjectRuns, useTestBellEntries, waitingWord } from './screens/tests';
import { testsOffered } from './server/tests';
import { emptyMocks } from './screens/mocks';
import * as mocks from './live/mocks';
import type { Agent, Id, Project, Repo, Route, State } from './types';
import type { Connection } from './engine';
import { t as tx } from './texts';

// ---- named places ---------------------------------------------------------------
// A page that mounts the website can fill these places with its own components, without
// editing the website. Each component receives the store's state as `s` and the route.
// An empty place renders its fallback, which is the website's own content, or nothing.
//   sidebar.head        below the brand at the top of the sidebar
//   sidebar.account     above the owner's row at the foot of the sidebar
//   topbar.connection   the connection badge at the right of the top bar
/** A component a mounting page puts in one of the named places. */
export type SlotFill = ComponentType<{ s: State; route: Route }>;
let slots: Record<string, SlotFill> = {};
function Slot({ name, s, route, fallback = null }: { name: string; s: State; route: Route; fallback?: ComponentChildren }) {
  const Fill = slots[name];
  return Fill ? <Fill s={s} route={route} /> : fallback;
}

// ---- sidebar ------------------------------------------------------------------
function TreeActivity({ activity }: { activity: Activity }) {
  const { active } = activity;
  if (!active.length) return null;
  const label = [activityLabel(active), ...active.slice(0, 3).map((a) => a.name)].join(' · ');
  return <span role="img" aria-label={label} title={label} class={cx('dot', active.some((a) => a.state === 'working') ? 'working pulse' : 'starting')} />;
}

interface TreeRowProps {
  activity?: Activity | undefined;
  onLeadClick?: () => boolean;
  kind: string; depth: number; open?: boolean; onToggle?: () => void; to: string; current: boolean; icon: ComponentChildren; label: string;
  state?: ComponentChildren; tone?: string | null; children?: ComponentChildren; title?: string; action?: ComponentChildren;
}
function TreeRow({ activity, onLeadClick, kind, depth, open, onToggle, to, current, icon, label, state, tone, children, title, action }: TreeRowProps) {
  // A single click on the row opens it. The arrow, or a double click on the row, folds it.
  return <div class={cx('tree-row', kind)} aria-current={current ? 'page' : undefined} style={{ paddingLeft: 4 + depth * 14 + 'px' }} onDblClick={onToggle ? (e) => { if (!(e.target as Element).closest('.twist, .hover-act')) { e.preventDefault(); onToggle(); } } : undefined}>
    {onToggle
      ? <button type="button" class="twist" aria-expanded={!!open} aria-label={open ? tx('app.tree_row.collapse_label', { label: title || label }) : tx('app.tree_row.expand_label', { label: title || label })} onClick={onToggle}>
        <Icon name="chevron-right" size={13} />
      </button>
      : <span class="twist none" />}
    <a href={onLeadClick ? '#' + to : href(to)} title={title || label} onClick={onLeadClick && ((e) => {
      if (!e.defaultPrevented && !e.button && !e.metaKey && !e.ctrlKey && !e.altKey && !e.shiftKey && onLeadClick()) e.preventDefault();
    })}>{icon}<span class="label" data-space-waive="clipped-value">{label}</span></a>
    {activity && <TreeActivity activity={activity} />}
    {state && <span class={cx('state', tone, !!action && 'hover-hide')}>{state}</span>}
    {action}
  </div>;
}
// A worker of a server that waits on the owner shows the count of its open requests in place of its state.
function workerTreeState(s: State, worker: ReturnType<typeof projectWorkers>[number]): { state: ComponentChildren; tone: string | null } {
  const waiting = answerableRequests(s, { agent: worker.id }).length;
  // A worker whose program waits at a dialog shows as the roster shows it (issue 1931).
  const dialog = worker.dialog !== undefined && worker.state !== 'stopped' && worker.state !== 'failed';
  return waiting ? { state: tx('permissions.tree.count_requests', { count: waiting }), tone: 'warn' }
    : dialog ? { state: KIND_LABEL.question, tone: 'warn' }
    : { state: waitingWord(worker) ?? workerStateWord(worker), tone: worker.state === 'failed' ? 'error' : null };
}
// The repository agent stands first under its repository. On a server it shows its state, as a worker does.
function RepositoryAgentRow({ s, agent, repoId, current }: { s: State; agent: Agent; repoId: string; current: boolean }) {
  const real = !!s.server.agentMode;
  return <TreeRow kind="agent" depth={1} to={'/r/' + repoId + (real && chatsOffered() ? '/chats' : '')} current={current} icon={<Avatar agent={agent} s={s} size="sm" status={!real} />}
    label={tx('app.project_tree.repository_agent')} title={real ? tx('app.project_tree.repository_agent') + ' · ' + agentRunsLine(s, agent) : undefined}
    state={real ? waitingWord(agent) ?? workerStateWord(agent) : null} tone={real && agent.state === 'failed' ? 'error' : null} />;
}
function RepositoryChatRows({ s, repoId, path }: { s: State; repoId: string; path: string }) {
  const { chats } = useChats({ scope: ChatScope.REPOSITORY, repositoryId: repoId });
  const base = '/r/' + repoId + '/chats/';
  return <div class="tree-children" style="--guide:27px">
    <TreeRow kind="agent" depth={2} to={base + 'new'} current={path === base + 'new'}
      icon={<Icon name="plus" size={14} />} label={tx('chats.new')} />
    {chats.filter((chat) => chat.state !== ChatState.CLOSED).map((chat) => {
      const to = base + encodeURIComponent(chat.id);
      return <TreeRow key={chat.id} kind="agent" depth={2} to={to} current={path === to}
        icon={<Icon name="message-square" size={14} />} label={chat.title}
        state={chatStatus(s, chat)} tone={chat.promotion ? 'warn' : null} />;
    })}
  </div>;
}
// An agent of a project on a server below its lead: a worker or a team lead.
function ServerWorkerRow({ s, worker, depth, current, link }: { link?: LeadLink | undefined; s: State; worker: ReturnType<typeof projectWorkers>[number]; depth: number; current: boolean }) {
  return <TreeRow kind="agent" depth={depth} {...(link || { to: routeForAgent(s, worker) })} current={current}
    icon={<Avatar agent={worker} s={s} size="sm" status={false} />} label={worker.name} title={worker.name + ' · ' + agentRunsLine(s, worker)}
    {...workerTreeState(s, worker)} />;
}
// The most repositories that the sidebar lists while it holds more than that. Eight repository rows take
// 240 pixels in Compact, so they fit with an open project and its lead above the footer on a laptop screen of
// 900 pixels and in the phone's drawer, and the rest of the tree stays in view.
export const SIDEBAR_REPOSITORIES = 8;

// The repositories that the sidebar lists before "All repositories": the open repository, and up to
// SIDEBAR_REPOSITORIES of those with open requests, active work or projects, in that priority order.
// They keep the order of the whole list. A list that would leave out fewer than two repositories is shown whole,
// because the "All repositories" row would take the place of the row it saves.
function sidebarRepositories<T extends { r: Repo; projects: Project[] }>(s: State, rows: T[], open: Id | undefined, activity: Map<Id, Activity>): T[] {
  if (rows.length <= SIDEBAR_REPOSITORIES + 1) return rows;
  const latest = new Map<Id, number>();
  const seen = (id: Id, at: number | undefined) => { if (at && at > (latest.get(id) ?? 0)) latest.set(id, at); };
  for (const a of s.agents) seen(a.project, a.lastOutputAt ?? a.startedAt);
  const requests = new Map<Id, number>();
  for (const q of ownerDecisions(s)) { const repo = projectOf(s, q.project)?.repo; if (repo) requests.set(repo, (requests.get(repo) ?? 0) + 1); }
  const ranked = rows.map((row, at) => {
    const agent = row.r.agent ? byId(s.agents, row.r.agent) : undefined;
    const working = !!agent && ['working', 'waiting', 'starting'].includes(agent.state);
    const when = Math.max(0, ...row.projects.map((p) => Math.max(p.createdAt || 0, latest.get(p.id) ?? 0)),
      working ? agent!.lastOutputAt ?? agent!.startedAt ?? 0 : 0);
    return { row, at, asks: requests.get(row.r.id) ?? 0, busy: !!activity.get(row.r.id)?.active.length, active: row.projects.length > 0 || working, when };
  }).filter((x) => x.asks > 0 || x.busy || x.active);
  ranked.sort((a, b) => b.asks - a.asks || Number(b.busy) - Number(a.busy) || b.when - a.when || a.at - b.at);
  const kept = new Set(ranked.slice(0, SIDEBAR_REPOSITORIES).map((x) => x.row));
  return rows.filter((row) => kept.has(row) || row.r.id === open);
}
type LeadLink = Pick<TreeRowProps, 'to' | 'onLeadClick'>;

function ProjectTree({ s, route, activity }: { s: State; route: Route; activity: ReturnType<typeof projectActivity> }) {
  const [, setLead] = useQuery('lead');
  const panel = agentOf(s, s.ui.panelAgent);
  const path = route.path; const pinned = s.prefs.pinned || [];
  const repositoryMode = s.server.repositoryMode;
  const [everyRepository, setEveryRepository] = useState(false);
  // The filter keeps the projects with open requests, on the sample and on a server that runs agents.
  const only = (!repositoryMode || !!s.server.agentMode) && s.prefs.onlyNeedingYou;
  const repos = s.repos.map((r) => ({ r, projects: s.projects.filter((p) => p.repo === r.id && !p.archived && (!only || ownerDecisions(s, p.id).length)) })).filter((x) => !only || x.projects.length);
  if (!repos.length) return <div class="empty" data-empty style="padding:12px 8px">
    <strong>{tx('app.project_tree.no_open_requests')}</strong>
  </div>;
  const openRepository = route.parts[0] === 'r' ? route.parts[1] : route.parts[0] === 'p' ? projectOf(s, route.parts[1])?.repo : undefined;
  const fewer = sidebarRepositories(s, repos, openRepository, activity.repos);
  const shown = everyRepository ? repos : fewer;
  const more = fewer.length < repos.length && <button type="button" class="tree-row more" aria-expanded={everyRepository} onClick={() => setEveryRepository(!everyRepository)}>
    <span class="twist none" /><Icon name={everyRepository ? 'chevron-up' : 'chevron-down'} size={14} class="faint" />
    <span class="label">{everyRepository ? tx('app.project_tree.fewer_repositories') : tx('app.project_tree.all_repositories', { count: repos.length })}</span>
  </button>;
  return <>{shown.map(({ r, projects }) => {
    const rk = 'repo:' + r.id; const ropen = s.expanded[rk] ?? false;
    const inChats = ropen && path.startsWith(`/r/${r.id}/chats`) && chatsOffered();
    const rn = ownerDecisions(s).filter((q) => projectOf(s, q.project)?.repo === r.id).length;
    const hasFolders = repositoryMode ? !!r.folderRecords?.length : Object.keys(r.folders).length > 0;
    return <div key={r.id}>
      <TreeRow activity={activity.repos.get(r.id)} kind="repo" depth={0} open={ropen} onToggle={() => act.toggleExpanded(rk)} to={'/r/' + r.id} current={!inChats && (path === '/r/' + r.id || path.startsWith(`/r/${r.id}/`))} icon={<Icon name="folder-git-2" size={14} class="faint" />} label={r.name} state={!hasFolders && !repositoryMode ? <span class="faint">{tx('app.project_tree.not_set_up')}</span> : !ropen && rn ? rn : null} tone={hasFolders ? 'warn' : null} action={hasFolders && <button type="button" class="icon-btn sm hover-act" aria-label={tx('app.project_tree.new_project_in_name', { name: r.name })} data-tip={tx('app.project_tree.new_project_here')} data-tip-side="left" onClick={() => act.openDialog({ type: 'new-project', repo: r.id })}>
          <Icon name="plus" size={13} />
        </button>} />
      {ropen && <div class="tree-children" style="--guide:13px">
        {!live.on && r.agent && byId(s.agents, r.agent) && <RepositoryAgentRow s={s} agent={byId(s.agents, r.agent)!} repoId={r.id} current={inChats && !route.parts[3]} />}
        {s.server.agentMode && chatsOffered() && r.agent && <RepositoryChatRows s={s} repoId={r.id} path={path} />}
        {projects.length === 0 && <div class="tree-row" style="padding-left:38px"><span class="faint">{tx('app.project_tree.no_projects')}</span></div>}
        {projects.map((p) => {
          const pk = 'project:' + p.id; const popen = s.expanded[pk] ?? false;
          const ps = projectStatus(s, p); const lead = leadAsShown(leadOf(s, p)); const ls = agentStatus(s, lead);
          const inProject = route.parts[0] === 'p' && route.parts[1] === p.id;
          // A conversation address owns the entire view. Other views can keep
          // their tab, filters and scroll position while the conversation changes.
          const beside = inProject && !!route.parts[2] && route.parts[2] !== 'conversation';
          const home = `/p/${p.id}/${homeTab(s, p)}`;
          const leadLink = (id: string | null): LeadLink => {
            const query = new URLSearchParams(beside ? route.query : undefined);
            if (id) query.set('lead', id); else query.delete('lead');
            const base = beside ? '/' + route.parts.map(encodeURIComponent).join('/') : home;
            return {
              to: base + (query.size ? '?' + query : ''),
              onLeadClick: () => {
                if (beside) setLead(id);
                else leadColumnArrival = home.replace(/\/$/, '');
                showLead(s, id);
                return beside;
              },
            };
          };
          const importing = isImportProject(p);
          const leadLabel = tx(importing ? 'import_center.lead' : 'app.project_tree.project_lead');
          const mainLink = live.on || importing ? { to: home } : leadLink(null);
          const thread = inProject && route.parts[2] === 'conversation';
          const active = thread ? route.parts[3] || lead.id
            : beside && !live.on && !importing ? (panel?.project === p.id ? panel.id : lead.id) : null;
          const projectSelected = inProject && (!popen || !active) && !['chat', 'team'].includes(route.parts[2]!);
          // On a server the project lead's own team is the lead's row. Each team of a team lead has a row of its own,
          // with its lead and the lead's workers under it, and the project lead's workers stay beside the lead.
          const teams = teamsOf(s, p.id).filter((t) => !s.server.agentMode || t.lead !== p.lead);
          const inTeamRow = new Set(s.server.agentMode ? teams.map((t) => t.id) : []);
          return <div key={p.id}>
            <TreeRow activity={activity.projects.get(p.id)} kind={cx('project', p.naming && 'naming')} depth={1} open={popen} onToggle={() => act.toggleExpanded(pk)} {...mainLink} current={projectSelected} label={p.name} icon={null} state={importing ? <ImportTreeState s={s} project={p} /> : ps.n ? ps.n : <span class="faint">{stageWord(p.stage)}</span>} tone={!importing && ps.n ? 'warn' : null} action={!live.on && <button type="button" class="icon-btn sm hover-act" aria-pressed={pinned.includes(p.id)} aria-label={pinned.includes(p.id) ? tx('app.project_tree.unpin_label', { name: p.name }) : tx('app.project_tree.pin_label', { name: p.name })} data-tip={pinned.includes(p.id) ? tx('app.project_tree.unpin') : tx('app.project_tree.pin')} data-tip-side="left" onClick={() => act.togglePin(p.id)}>
                <Icon name={pinned.includes(p.id) ? 'pin-off' : 'pin'} size={13} />
              </button>} />
            {popen && <div class="tree-children" style="--guide:27px">
              <TreeRow kind="agent" depth={2} {...(live.on || importing ? { to: `/p/${p.id}/conversation/${lead.id}` } : mainLink)} current={active === lead.id} icon={<Avatar agent={lead} s={s} size="sm" />} label={leadLabel} title={s.server.agentMode ? leadLabel + ' · ' + agentRunsLine(s, lead) : undefined} state={ls.tone ? ls.word.replace('Waiting on ', '') : null} tone={ls.tone} />
              {s.server.agentMode && projectWorkers(s, p).filter((worker) => !inTeamRow.has(worker.team ?? '')).map((worker) => <ServerWorkerRow key={worker.id} s={s} worker={worker} depth={2}
                current={inProject && route.parts[2] === 'conversation' && route.parts[3] === worker.id} />)}
              {teams.map((t) => {
                const owner = t.lead ? agentOf(s, t.lead) : agentsOfTeam(s, t.id).find((a) => a.role === 'team-lead');
                const link = !live.on && owner?.role === 'team-lead' && owner.project === p.id ? leadLink(owner.id) : undefined;
                const tk = 'team:' + t.id; const topen = s.expanded[tk] ?? false; const tn = answerableRequests(s, { team: t.id }).length;
                return <div key={t.id}>
                  <TreeRow activity={activity.teams.get(t.id)} kind="team" depth={2} open={topen} onToggle={() => act.toggleExpanded(tk)} {...(link || { to: `/p/${p.id}/team/${t.id}` })} current={link ? !topen && active === owner?.id : inProject && route.parts[2] === 'team' && route.parts[3] === t.id} icon={<Icon name="users" size={13} class="faint" />} label={teamName(t)} state={!topen && tn ? tn : null} tone="warn" />
                  {topen && <div class="tree-children" style="--guide:41px">
                    {agentsOfTeam(s, t.id).map((a) => {
                    const agentLink = a.role === 'team-lead' && !live.on ? leadLink(a.id) : undefined;
                    if (s.server.agentMode) return <ServerWorkerRow link={agentLink} key={a.id} s={s} worker={a as ReturnType<typeof projectWorkers>[number]} depth={3}
                      current={active === a.id} />;
                    const st = agentStatus(s, a);
                    return <TreeRow key={a.id} kind="agent" depth={3} {...(agentLink || { to: routeForAgent(s, a) })} current={active === a.id} icon={<Avatar agent={a} s={s} size="sm" />} label={a.name} title={a.activity || st.word} state={st.tone ? st.word.replace('Stopped · ', '') : null} tone={st.tone} />;
                  })}
                  </div>}
                </div>;
              })}
            </div>}
          </div>;
        })}
      </div>}
    </div>;
  })}{more}</>;
}
// Where the terminal of the open address opens. A project and a repository that is set up have one place.
// Any other page has the place the owner chose, or none yet.
function terminalHere(s: State, route: Route): { fixed: boolean; place: Project | null } {
  if (route.parts[0] === 'p') return { fixed: true, place: projectOf(s, route.parts[1]) || null };
  const own = route.parts[0] === 'r' ? termPlace(s, MAIN + route.parts[1]) : null;
  return own ? { fixed: true, place: own } : { fixed: false, place: termPlace(s, s.ui.termPlace) };
}
// On a server that answers terminals, a project's terminals open in its checkouts and a repository's in its main checkout.
const serverTerminals = (s: State): boolean => s.server.repositoryMode && terminalsOffered();
function serverTerminalHere(s: State, route: Route): { fixed: boolean; place: TerminalPlace | null } {
  if (route.parts[0] === 'p') { const p = projectOf(s, route.parts[1]); return { fixed: true, place: p && !isMain(p) ? { projectId: p.id } : null }; }
  if (route.parts[0] === 'r') { const r = byId(s.repos, route.parts[1]); return { fixed: true, place: r?.folderRecords?.length ? { repositoryId: r.id } : null }; }
  return { fixed: false, place: serverTermPlace(s, s.ui.termPlace) };
}
const terminalShown = (s: State, route: Route): boolean => {
  if (serverTerminals(s)) return !!s.prefs.termOpen && !!serverTerminalHere(s, route).place;
  const t = terminalHere(s, route); return !!s.prefs.termOpen && !!t.place;
};
function toggleTerminal(s: State, route: Route, toggleUnavailable: () => void): void {
  if (s.server.repositoryMode) {
    if (!s.server.synced || s.session.status !== 'in') return;
    if (!terminalsOffered()) { toggleUnavailable(); return; }
    if (serverTerminalHere(s, route).fixed || terminalShown(s, route)) act.setPref('termOpen', !s.prefs.termOpen);
    else act.openDialog({ type: 'server-terminal-where' });
    return;
  }
  const t = terminalHere(s, route);
  if (t.fixed || terminalShown(s, route)) act.setPref('termOpen', !s.prefs.termOpen);
  else act.openDialog({ type: 'terminal-where' });
}
function MockControls({ s }: { s: State }) {
  return <Menu class="icon-btn" label={tx('app.mock_controls.mock_controls')} align="end" side="top" width={260} trigger={<Icon name="sliders-horizontal" size={15} />} items={[
      { heading: tx('app.mock_controls.show_a_state') },
      { label: tx('app.mock_controls.connection_live'), checked: s.conn.status === 'live', onSelect: () => act.setConnection('live') },
      { label: tx('app.mock_controls.connection_reconnecting'), checked: s.conn.status === 'reconnecting', onSelect: () => act.setConnection('reconnecting') },
      { label: tx('app.mock_controls.connection_offline'), checked: s.conn.status === 'offline', onSelect: () => act.setConnection('offline') },
      { sep: true },
      { label: tx('app.mock_controls.peek_at_the_folded_sidebar'), checked: s.prefs.peek, onSelect: () => act.setPref('peek', !s.prefs.peek) },
      { sep: true },
      { label: tx('app.mock_controls.login_page'), icon: 'log-in', onSelect: () => { act.setSession('out'); go('/login'); } },
      { label: tx('app.mock_controls.login_rejected'), onSelect: () => { act.setSession('rejected'); go('/login'); } },
      { label: tx('app.mock_controls.session_expired'), onSelect: () => { act.setSession('expired'); go('/login'); } },
      { label: tx('app.mock_controls.service_unavailable'), onSelect: () => { act.setSession('unavailable'); go('/login'); } },
      { label: tx('app.mock_controls.first_run'), icon: 'sparkles', onSelect: () => go('/setup') },
      { sep: true },
      { label: tx('app.mock_controls.reset_the_sample'), icon: 'rotate-ccw', hint: 'Puts every request, message and setting back.', onSelect: act.resetMock },
    ]} />;
}
// The pointer rests on the left edge for this long before the folded sidebar peeks, so a pass over the edge opens nothing.
const PEEK_DWELL = 1500;
interface SidebarProps { s: State; route: Route; onNavigate?: () => void; peek: boolean; setPeek: (on: boolean) => void; terminalOpen: boolean; onTerminal: () => void; inactive: boolean }
function Sidebar({ s, route, onNavigate, peek, setPeek, terminalOpen, onTerminal, inactive }: SidebarProps) {
  const n = ownerDecisions(s).length; const failedNotes = (s.notifications || []).filter((x) => x.delivery === 'failed').length;
  const is = (p: string) => route.path === p || route.path.startsWith(p + '/');
  const nav = (to: string, icon: string, label: string, extra?: ComponentChildren) => <a class="nav-item" href={href(to)} aria-current={is(to) ? 'page' : undefined}>
    <Icon name={icon} size={15} />
    <span class="truncate">{label}</span>
    {extra}
  </a>;
  const folded = s.prefs.sidebarFolded;
  const inSettings = ['settings', 'machines', 'harnesses', 'subscriptions', 'notifications', 'workflows'].includes(route.parts[0] || '');
  // A real server watches its machines, so the sidebar links them. The Go server has no terminal, so the
  // sidebar leaves it out, and it links Usage only when the server offers the Usage service.
  const machinesLinked = live.on || s.server.repositoryMode;
  const sampleOnly = !live.on && !s.server.agentMode;
  // A Go server that offers the Usage service has the live Usage page.
  const usageLinked = sampleOnly || (!!s.server.agentMode && usageOffered());
  // The terminal sits with Home and the search, above the repositories.
  const terminalItem = (sampleOnly || serverTerminals(s)) && <button type="button" class="nav-item" aria-pressed={terminalOpen} onClick={onTerminal}>
    <Icon name="square-terminal" size={15} />
    <span class="truncate">{tx('app.sidebar.terminal')}</span>
    <kbd style="margin-left:auto">{tx('app.shortcut.show_terminal')}</kbd>
  </button>;
  const rail = (to: string, icon: string, label: string, pip?: boolean) => <a class="icon-btn" href={href(to)} aria-label={label} data-tip={label} data-tip-side="right" aria-current={is(to) ? 'page' : undefined}>
    <Icon name={icon} size={16} />
    {pip && <i class="pip" />}
  </a>;
  // The folded sidebar keeps the pinned projects, and the open project when it is not pinned.
  const pins = live.on ? [] : (s.prefs.pinned || []).map((id) => s.projects.find((p) => p.id === id)).filter((p): p is Project => !!p && !p.archived);
  const here = !live.on && route.parts[0] === 'p' ? s.projects.find((p) => p.id === route.parts[1]) : null;
  const activity = projectActivity(s);
  const railProjects = here && !pins.includes(here) ? [...pins, here] : pins;
  // A strip shows on the sidebar's edge while the pointer is on it. Its arrow keeps to the pointer's height.
  // The arrow sits above the pointer, so the pointer's own shape never covers it.
  const onEdge = (e: PointerEvent) => { const el = e.currentTarget as HTMLElement; const r = el.getBoundingClientRect(); const y = e.clientY - r.top; el.style.setProperty('--y', (y < 48 ? y + 30 : y - 30) + 'px'); };
  // A drag to the right on the folded sidebar's edge opens it.
  const dragOpen = (e: PointerEvent) => {
    const x0 = e.clientX;
    const done = () => { removeEventListener('pointermove', move); removeEventListener('pointerup', done); };
    const move = (ev: PointerEvent) => { if (ev.clientX - x0 > 24) { done(); act.setPref('sidebarFolded', false); } };
    addEventListener('pointermove', move); addEventListener('pointerup', done);
  };
  // The peek: with the sidebar folded, the pointer at the left edge of the window slides the whole
  // sidebar over the page. It slides away soon after the pointer leaves it.
  const wait = useRef<ReturnType<typeof setTimeout> | number>(0);
  const later = (fn: () => void, ms: number) => { clearTimeout(wait.current); wait.current = setTimeout(fn, ms); };
  useEffect(() => {
    if (!folded) { clearTimeout(wait.current); setPeek(false); return undefined; }
    // The peek closes when the pointer leaves the window, and when the window loses the keyboard.
    const out = () => later(() => setPeek(false), 280);
    const gone = () => { clearTimeout(wait.current); setPeek(false); };
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') setPeek(false); };
    document.documentElement.addEventListener('mouseleave', out); addEventListener('blur', gone); addEventListener('keydown', key);
    return () => { document.documentElement.removeEventListener('mouseleave', out); removeEventListener('blur', gone); removeEventListener('keydown', key); };
  }, [folded]);
  const arrow = <span class="strip-icon"><Icon name={folded ? 'arrow-right-from-line' : 'arrow-left-to-line'} size={12} /></span>;
  return <aside class="sidebar" inert={inactive} aria-label={tx('app.sidebar.navigation')} onPointerEnter={() => clearTimeout(wait.current)} onPointerLeave={() => { if (peek) later(() => setPeek(false), 280); }} onClick={(e) => { if ((e.target as Element).closest('a')) onNavigate?.(); }}>
    <div class="side-head">
      <a class="brand" href={href('/home')}><span class="brand-mark">{tx('app.sidebar.lg')}</span><span>{tx('app.sidebar.lgtm_studio')}</span></a>
      <button type="button" class="icon-btn not-phone" aria-label={folded ? tx('app.sidebar.open_the_sidebar') : tx('app.sidebar.fold_the_sidebar')} data-tip={tx(folded ? 'app.sidebar.open_shortcut' : 'app.sidebar.fold_shortcut', { shortcut: isMac ? '⌘B' : tx('app.sidebar.ctrl_b') })} data-tip-side={folded ? 'right' : 'bottom'} onClick={() => act.setPref('sidebarFolded', !folded)}>
        <Icon name="panel-left" size={16} />
      </button>
    </div>
    <Slot name="sidebar.head" s={s} route={route} />
    <div class="side-rail">
      {rail('/home', 'house', n ? tx('app.sidebar.home_open_requests', { count: n }) : tx('app.top_bar.home'), n > 0)}
      {rail('/projects', 'table-2', tx('app.sidebar.all_projects'))}
      <button type="button" class="icon-btn" aria-label={tx('app.sidebar.find_project_or_agent')} data-tip={tx('app.sidebar.find_project_or_agent')} data-tip-side="right" onClick={() => act.openDialog({ type: 'switcher' })}>
        <Icon name="search" size={16} />
      </button>
      <button type="button" class="icon-btn" aria-label={tx('app.sidebar.new_project')} data-tip={tx('app.sidebar.new_project')} data-tip-side="right" onClick={() => act.openDialog({ type: 'new-project' })}>
        <Icon name="plus" size={16} />
      </button>
      {railProjects.length > 0 && <div class="rail-projects" role="group" aria-label={tx('app.sidebar.pinned_projects')}>
        {railProjects.map((p) => { const pn = projectStatus(s, p).n; // the same count as the project's row in the open sidebar
        return <a key={p.id} class={cx('rail-proj', !pins.includes(p) && 'loose')} href={href(`/p/${p.id}/${homeTab(s, p)}`)} aria-current={here === p ? 'page' : undefined} aria-label={pn ? tx('app.sidebar.project_open', { name: p.name, count: pn }) : p.name} data-tip={pn ? tx('app.sidebar.project_open', { name: p.name, count: pn }) : tx('app.sidebar.project_stage', { name: p.name, stage: stageWord(p.stage) })} data-tip-side="right">
          {(p.prefix || p.name.slice(0, 2)).toUpperCase()}
          {pn! > 0 ? <i class="pip" /> : activity.projects.has(p.id) && <TreeActivity activity={activity.projects.get(p.id)!} />}
        </a>; })}
      </div>}
      <span class="spacer" />
      {workflowsOffered() && rail('/workflows', 'workflow', tx('workflows.list.title'))}
      {machinesLinked && rail('/machines', 'server', 'Machines')}
      {live.on && rail('/harnesses', 'key-round', 'Harnesses')}
      {usageLinked && rail('/usage', 'gauge', 'Usage')}
      {live.on && rail('/notifications', 'smartphone', 'Notifications', failedNotes > 0)}
      {live.on ? rail('/settings', 'settings', 'Service settings') : <a class="icon-btn" href={href('/settings')} aria-label={tx('app.sidebar.settings')} data-tip={tx('app.sidebar.settings')} data-tip-side="right" aria-current={inSettings ? 'page' : undefined}><Icon name="settings" size={16} />{failedNotes > 0 && <i class="pip" />}</a>}
      {(sampleOnly || serverTerminals(s)) && <button type="button" class="icon-btn" aria-label={tx('app.sidebar.terminal')} data-tip={tx('app.sidebar.terminal')} data-tip-side="right" aria-pressed={terminalOpen} onClick={onTerminal}><Icon name="square-terminal" size={16} /></button>}
    </div>
    <div class="side-top">
      {nav('/home', 'house', 'Home', n > 0 && <span class="count warn">{n}</span>)}
      <button type="button" class="nav-item" onClick={() => act.openDialog({ type: 'switcher' })}>
        <Icon name="search" size={15} />
        <span class="truncate">{tx('app.sidebar.find_project_or_agent')}</span>
        <Kbd k="K" />
      </button>
      {terminalItem}
    </div>
    <div class="side-scroll">
      <div class="side-label" style="margin-top:0">
        <span>{tx('app.sidebar.repositories')}</span>
        <a class="icon-btn sm" href={href('/projects')} aria-label={tx('app.sidebar.all_projects')} data-tip={tx('app.sidebar.all_projects')} data-tip-side="left" aria-current={is('/projects') ? 'page' : undefined}>
          <Icon name="table-2" size={14} />
        </a>
        <button type="button" class="icon-btn sm" aria-pressed={s.prefs.onlyNeedingYou} aria-label={tx('app.sidebar.only_projects_needing_you')} data-tip={tx('app.sidebar.only_projects_needing_you')} data-tip-side="left" onClick={() => update((st) => { st.prefs.onlyNeedingYou = !st.prefs.onlyNeedingYou; })}>
          <Icon name="filter" size={13} />
        </button>
        {live.on
          ? <button type="button" class="icon-btn sm" aria-label={tx('app.sidebar.new_project')} data-tip={tx('app.sidebar.new_project')} data-tip-side="left" onClick={() => act.openDialog({ type: 'new-project' })}>
            <Icon name="plus" size={14} />
          </button>
          : <button type="button" class="icon-btn sm" aria-label={tx('app.sidebar.add_a_repository')} data-tip={tx('app.sidebar.add_a_repository')} data-tip-side="left" onClick={() => act.openDialog({ type: s.server.repositoryMode ? 'add-repository' : 'track-repository' })}>
            <Icon name="plus" size={14} />
          </button>}
      </div>
      <nav aria-label={tx('app.sidebar.repositories')}><ProjectTree s={s} route={route} activity={activity} /></nav>
    </div>
    <div class="side-foot">
      {machinesLinked && nav('/machines', 'server', 'Machines', <span class="state faint" style="margin-left:auto;font-size:var(--text-xs)">
        {s.machines.filter((m) => m.status === 'online').length}
        {' of '}
        {s.machines.length}
        {' online'}
      </span>)}
      {live.on && nav('/harnesses', 'key-round', 'Harnesses')}
      {addonsOffered() && <a class="nav-item" href={href('/settings?section=addons')} aria-current={route.parts[0] === 'settings' && route.query.get('section') === 'addons' ? 'page' : undefined}>
        <Icon name="package" size={15} /><span class="truncate">{tx('addons.page.title')}</span>
      </a>}
      {usageLinked && nav('/usage', 'gauge', 'Usage')}
      {live.on && nav('/notifications', 'smartphone', 'Notifications', failedNotes > 0 && <span class="count error">{failedNotes}</span>)}
      {workflowsOffered() && nav('/workflows', 'workflow', tx('workflows.list.title'))}
      {live.on && nav('/settings', 'settings', 'Service settings')}
      <Slot name="sidebar.account" s={s} route={route} />
      <div class="row" style="height:var(--row);padding:0 2px 0 8px;margin-top:4px;gap:8px">
        {/* One person uses this website, so it names no one. The foot says which server it talks to. */}
        <Icon name="server" size={15} class="faint" />
        <span class={cx('mono grow side-server', route.parts[0] !== 'workflows' && 'truncate')} title={tx('app.sidebar.connected_to_host', { host: s.server.label || pageHost() })}>{s.server.label || pageHost()}</span>
        {/* Settings holds the machines, the harnesses, the notifications and the workflows. */}
        {!live.on && <a class="icon-btn" href={href('/settings')} aria-label={tx('app.sidebar.settings')} data-tip={tx('app.sidebar.settings')} data-tip-side="top" aria-current={inSettings ? 'page' : undefined}>
          <Icon name="settings" size={15} />
          {failedNotes > 0 && <i class="pip" />}
        </a>}
        {/* The controls draw states of the sample. A real connection reports its own, so it has none. */}
        {!live.on && !s.server.repositoryMode && <MockControls s={s} />}
        <button type="button" class="icon-btn" aria-label={tx('app.sidebar.log_out')} data-tip={tx('app.sidebar.log_out')} data-tip-side="left" onClick={act.signOut}>
          <Icon name="log-out" size={15} />
        </button>
      </div>
    </div>
    {folded
      ? <>
        {!peek && s.prefs.peek && <div class="peek-hot not-phone" onPointerEnter={() => later(() => setPeek(true), PEEK_DWELL)} onPointerLeave={() => clearTimeout(wait.current)} />}
        <button type="button" class="resizer right edge not-phone" aria-label={tx('app.sidebar.open_the_sidebar')} onPointerMove={onEdge} onPointerDown={dragOpen} onClick={() => act.setPref('sidebarFolded', false)}>
          {arrow}
        </button>
      </>
      : <Resizer side="right" class="edge not-phone" label={tx('app.sidebar.fold_or_resize_the_sidebar')} value={s.prefs.sidebarWidth} min={220} max={420} reset={264} onChange={(v) => act.setPref('sidebarWidth', v)} onTap={() => act.setPref('sidebarFolded', true)} onUnder={(w) => { act.setPref('sidebarWidth', w); act.setPref('sidebarFolded', true); }} onPointerMove={onEdge}>
        {arrow}
      </Resizer>}
  </aside>;
}

// ---- top bar ------------------------------------------------------------------
// The project whose lead column the bell or sidebar asked for. The real project's shell keeps the column open when it arrives
// there, instead of showing the view as a change of address on a narrow screen otherwise does.
let leadColumnArrival: string | undefined;
function openLeadColumn(s: State, projectId: string) {
  const project = s.projects.find((p) => p.id === projectId);
  if (!project) return;
  if (isImportProject(project)) { go(`/p/${project.id}/conversation/${project.lead}`); return; }
  const path = `/p/${project.id}/${homeTab(s, project)}`;
  // An address without a view moves on to the project's first view, and the column stays open on that one.
  leadColumnArrival = path.replace(/\/$/, '');
  update((x) => { x.ui.mcPane = 'talk'; });
  act.setPref('panelOpen', true);
  go(path);
}
function Bell({ s }: { s: State }) {
  const now = useNow();
  const open = ownerDecisions(s);
  const scope = server.captureSession();
  // Agents that a restart of the client ended, one entry for each project, above the failed requests.
  const lost = lostAgents(s, now).map(({ projectId, projectName, machineName, count, lostAt, repoId }) => {
    const age = ago(lostAt, now);
    return {
      id: `lost:${projectId}`,
      label: tx('app.bell.count_agents_of_project_ended', { count, project: projectName }),
      hint: age === 'now'
        ? tx('app.bell.the_client_on_machine_restarted_just_now', { machine: machineName })
        : tx('app.bell.the_client_on_machine_restarted_ago', { machine: machineName, ago: age }),
      onSelect: () => (repoId ? go('/r/' + repoId) : openLeadColumn(store.state, projectId)),
    };
  });
  const failed = s.machines.flatMap((m) => (m.failedRequests ?? []).map(({ id, kind, failedAt }) => {
    const scan = kind === FailedClientRequestKind.SCAN_HARNESSES;
    const age = ago(failedAt, now);
    return {
      id: `failed:${JSON.stringify([m.id, id])}`,
      label: scan ? `Scan harnesses on ${m.name} again` : `Restart ${m.name} again`,
      hint: age === 'now' ? 'Did not finish just now.' : `Did not finish ${age} ago.`,
      onSelect: () => {
        const current = store.state.machines.find((machine) => machine.id === m.id);
        if (!current?.failedRequests?.some((request) => request.id === id && request.kind === kind)) return;
        const retry = scan ? server.scanClientHarnesses : server.reconnectClient;
        machineAction(scope, (scope) => retry(scope, m.id));
      },
    };
  }));
  // One entry for each account whose reading warns now. It opens that account's row on the Usage page.
  const usage = useUsageWarnings(s, now);
  // One entry for each review round whose stuck statements wait for the owner, and one for each round that waits for approval.
  const reviews = useReviewBellEntries(s);
  // One entry for each open proposal of a test definition, and one for each failed run that the owner started.
  const testBell = useTestBellEntries(s);
  // One entry for each repository file that waits for the owner's approval (stage 2, part 10, rule 34b).
  const repositoryFiles = useRepositoryFileBellEntries(s);
  // One entry for each agent whose program waits at a dialog in its terminal, beside the open requests, longest wait
  // first. It opens the agent's terminal in the place that shows it. An agent with an open request shows by the request
  // (issue 1931). The requests keep their cap and Home lists the rest; every dialog stays selectable here, because Home
  // has no row for it.
  const requestWaits = open.map((r) => ({ at: r.createdAt, entry: { id: `open:${r.id}`, label: <><span class={cx('kind', r.kind)} style="margin-right:6px">{KIND_LABEL[r.kind]}</span>{requestLabel(r)}</>, sub: (r.proposalNumber !== undefined || r.importRetry) ? projectOf(s, r.project)?.name : <span class={now - r.createdAt >= HOUR ? 'warn-text' : ''}>{ago(r.createdAt, now)}</span>, onSelect: () => go(routeForRequest(s, r)) } }))
    .sort((x, y) => x.at - y.at);
  const dialogWaits = s.agents.filter((a) => a.dialog !== undefined && a.state !== 'stopped' && a.state !== 'failed' && !open.some((r) => r.proposalNumber === undefined && !r.importRetry && r.agent === a.id)).map((a) => {
    const at = a.dialogSince ?? now;
    const place: TerminalPlace = agentTerminalPlace(s, a);
    return { at, entry: { id: `dialog:${a.id}`, label: <><span class="kind question" style="margin-right:6px">{KIND_LABEL.question}</span>{a.name}: {a.dialog!.split('\n').map((line) => line.trim()).filter(Boolean).join(' · ')}</>,
      sub: <span class={now - at >= HOUR ? 'warn-text' : ''}>{ago(at, now)}</span>, onSelect: () => { go(routeForAgent(s, a)); openServerAgentTerminal(place, a.id); } } };
  });
  const waits = [...requestWaits, ...dialogWaits].sort((x, y) => x.at - y.at).map((w) => w.entry);
  const shownWaits = [...requestWaits.slice(0, 6), ...dialogWaits].sort((x, y) => x.at - y.at).map((w) => w.entry);
  const count = lost.length + waits.length + failed.length + usage.length + reviews.entries.length + testBell.entries.length + repositoryFiles.length;
  const openLabel = waits.length ? tx('app.bell.count_open_requests', { count: waits.length }) : tx('app.bell.no_open_requests');
  const label = [
    lost.length && tx('app.bell.agents_lost_in_count_projects', { count: lost.length }),
    failed.length && tx('app.bell.count_errored_requests', { count: failed.length }),
    usage.length && tx('usage.live.bell_accounts_near_limit', { count: usage.length }),
    reviews.stuck && tx('board.reviews.bell.stuck_count', { count: reviews.stuck }),
    reviews.rounds && tx('board.reviews.bell.rounds_count', { count: reviews.rounds }),
    testBell.proposals && tx('tests.bell.proposals_count', { count: testBell.proposals }),
    testBell.failed && tx('tests.bell.failed_count', { count: testBell.failed }),
    repositoryFiles.length && tx('agent_files.bell.count', { count: repositoryFiles.length }),
    openLabel,
  ].filter(Boolean).join(', ');
  return <Menu class="icon-btn bell" label={count > 0 ? count + ' · ' + label : label} align="end" width={360}
    trigger={<><Icon name="bell" size={16} />{count > 0 && <span class={cx('count', lost.length || failed.length ? 'error' : 'warn')}>{count}</span>}</>}
    items={[
      ...lost,
      ...failed,
      ...usage,
      ...reviews.entries,
      ...testBell.entries,
      ...repositoryFiles,
      { id: 'open-requests', heading: waits.length ? tx('app.bell.open_requests_longest_wait_first') : tx('app.bell.no_open_requests') },
      ...shownWaits,
      { sep: true },
      { id: 'home', label: requestWaits.length > 6 ? `View all ${requestWaits.length}` : tx('app.bell.open_home'), icon: 'house', onSelect: () => go('/home') },
    ]} />;
}
function Live({ s }: { s: State }) {
  const now = useNow(5000); const c = s.conn;
  const word = connectionWord(c);
  const host = s.machines.find((m) => m.here);
  const serviceOn = s.server.repositoryMode ? host?.name : (host || s.machines[0])?.name || tx('app.machine.this_computer');
  const connected = serviceOn ? tx('app.live.connected_to_the_service_on_service', { service_on: serviceOn }) : tx('app.live.connected_to_the_service');
  const lastHeard = c.lastHeard ? tx('app.live.last_heard_from_the_service_ago', { ago: ago(c.lastHeard, now) }) : tx('app.live.the_service_has_not_answered_yet');
  return <Menu class={cx('live', c.status)} align="end" width={280} label={tx('app.live.connection_word', { word })} trigger={<>
      <i class={cx('dot', c.status === 'live' ? 'working' : c.status === 'reconnecting' ? 'waiting' : 'failed')} />
      <span class="not-phone">{word}</span>
    </>} header={<div style="padding:8px 8px 6px;line-height:1.5">
      <b>{word}</b>
      <div class="muted" style="font-size:var(--text-sm)">
        {c.notice || (c.status === 'live' ? connected : lastHeard + (c.lastHeard && !s.server.repositoryMode ? (" " + tx('app.live.you_can_read_and_changes_wait')) : ''))}
      </div>
    </div>} items={[
      ...(c.status === 'live' ? [{ label: tx('app.live.service_settings'), icon: 'settings', onSelect: () => go('/settings') }] : []),
      ...(server.canReconnect() ? [{ label: tx('app.live.reconnect_now'), icon: 'refresh-cw', onSelect: () => { void server.reconnectNow(); } }]
        : c.status !== 'live' && !s.server.repositoryMode ? [{ label: tx('app.live.reconnect_now'), icon: 'refresh-cw', onSelect: () => { act.setConnection('live'); if (!live.on) act.toast('Connected'); } }] : []),
    ]} />;
}
function TopBar({ s, route, project, onMenu }: { s: State; route: Route; project: Project | null; onMenu: () => void }) {
  const crumbs: { to?: string; label: ComponentChildren; cls?: string }[] = [];
  if (project) {
    const r = repoOf(s, project);
    crumbs.push({ ...(project.removedRepositoryName ? {} : { to: '/r/' + r.id }), label: r.name, cls: 'repo' },
      { to: `/p/${project.id}/${homeTab(s, project)}`, label: project.name });
    if (route.parts[2] === 'team') { const t = teamOf(s, route.parts[3]!); if (t) crumbs.push({ to: route.path, label: teamName(t) }); }
    if (route.parts[2] === 'conversation' && route.parts[3]) { const a = agentOf(s, route.parts[3]); if (a) { const t = a.team ? byId(s.teams, a.team) : undefined; if (t) crumbs.push({ to: `/p/${project.id}/team/${t.id}`, label: teamName(t) }); crumbs.push({ to: route.path, label: <><Avatar agent={a} s={s} size="sm" status={false} />{a.name}</>, cls: 'agent' }); } }
    if (route.parts[2] === 'sprint') { const sp = byId(s.sprints, route.parts[3]); const k = route.parts[5] ? byId(s.tasks, route.parts[5]) : undefined;
      if (sp) crumbs.push({ to: k ? `/p/${project.id}/sprint/${sp.id}/tasks` : route.path, label: sp.label }); if (sp && k) crumbs.push({ to: route.path, label: k.label }); }
    if (route.parts[2] === 'task') { const t = byId(s.tasks, route.parts[3]); if (t) crumbs.push({ to: route.path, label: t.label }); }
  } else if (route.parts[0] === 'r') { const r = byId(s.repos, route.parts[1]); crumbs.push({ to: '/r/' + route.parts[1], label: r?.name || tx('app.top_bar.repository'), cls: 'repo' }); }
  else if (route.parts[0] === 'workflows' && route.parts[1]) { crumbs.push({ to: '/settings', label: tx('app.top_bar.settings') }, { to: '/workflows', label: tx('workflows.list.title') }, { label: route.parts[1] === 'default' ? tx('workflows.place.shipped') : route.parts[1] === 'server' ? tx('workflows.place.server') : s.repos.find((r) => r.id === route.parts[2])?.name ?? route.parts[2] ?? tx('workflows.list.repository') }); }
  else { if (!live.on && ['machines', 'subscriptions', 'harnesses', 'notifications', 'workflows', 'settings'].includes(route.parts[0]!)) crumbs.push({ to: '/settings', label: tx('app.top_bar.settings') });
    crumbs.push({ to: route.path, label: ({ home: tx('app.top_bar.home'), projects: tx('app.top_bar.all_projects'), machines: tx('app.top_bar.machines'), subscriptions: tx('app.top_bar.harnesses'), harnesses: tx('app.top_bar.harnesses'), usage: tx('app.top_bar.usage'), notifications: tx('app.top_bar.notifications'), settings: live.on ? tx('app.top_bar.service_settings') : tx('app.top_bar.service'), workflows: tx('app.top_bar.workflows') } as Record<string, string>)[route.parts[0]!] || tx('app.top_bar.home') }); }
  return <header class="topbar">
    <button type="button" class="icon-btn only-phone" aria-label={tx('app.top_bar.open_navigation')} onClick={onMenu}><Icon name="menu" size={18} /></button>
    <nav class={cx('crumbs', route.parts[0] === 'workflows' && 'wfb-crumbs')} aria-label={tx('app.top_bar.where_you_are')}>
      {crumbs.map((c, i) => <>
        {i > 0 && <Icon name="chevron-right" size={12} class="sep" />}
        {i === crumbs.length - 1 ? <span class={cx('here', c.cls)} aria-current="page">{c.label}</span>
          : c.to ? <a class={c.cls} href={href(c.to)}>{c.label}</a> : <span class={c.cls}>{c.label}</span>}
      </>)}
    </nav>
    {project && isImportProject(project) && (route.parts[2] || 'center') === 'center'
      && project.importDiscovery?.some(part => part.part === 'architecture' && (part.state === 'mapped' || part.state === 'reused'))
      && importNavigation(s, project, route.parts[3]).shown === 'products'
      && <span class="badge success"><Icon name="circle-check" size={12} />{tx('import_center.discover.complete')}</span>}
    <Bell s={s} />
    <Slot name="topbar.connection" s={s} route={route} fallback={<Live s={s} />} />
  </header>;
}

// ---- the project workspace ------------------------------------------------------
// The panel beside a project view. It shows the project lead, or, after "Open thread" on a
// question, the asking agent's thread with a way back to the lead.
// `inline` puts the thread in the conversation's column of the project, in place of the lead's.
interface SidePanelProps { s: State; agent: Agent; project: Project; inline?: boolean; onBack?: () => void; focusReq?: string | null }
function SidePanel({ s, agent, project, inline = false, onBack = act.closeSidePanel, focusReq = null }: SidePanelProps) {
  const st = agentStatus(s, agent); const isLead = agent.role === 'project-lead';
  const t = agent.team && teamOf(s, agent.team); const now = useNow();
  useEffect(() => chat.watchThread(agent.id), [agent.id]);
  const close = () => (matchMedia('(max-width: 1180px)').matches ? update((x) => { x.ui.panelDrawer = false; }) : act.setPref('panelOpen', false));
  // A div or an aside. Both take the same attributes here, so the type names one of them.
  const Root = (inline ? 'div' : 'aside') as 'div';
  return <Root class={inline ? 'mc-other' : 'panel'} aria-label={tx('app.side_panel.name_thread', { name: agent.name })} style={inline ? undefined : { '--panel-w': s.prefs.panelWidth + 'px' }}>
    {!inline && <Resizer side="left" label={tx('app.side_panel.resize_the_thread_panel')} value={s.prefs.panelWidth} min={340} max={640} reset={420} onChange={(v) => act.setPref('panelWidth', v)} />}
    <div class={cx('panel-head', !isLead && 'other')}>
      {!isLead && <button type="button" class="icon-btn" aria-label={tx('app.side_panel.back_to_the_project_lead')} data-tip={tx('app.side_panel.back_to_the_project_lead')} data-tip-side="right" onClick={onBack}>
        <Icon name="arrow-left" size={16} />
      </button>}
      <Avatar agent={agent} s={s} />
      <span class="who truncate">{agent.name}</span>
      {t && <span class="muted truncate" style="font-size:var(--text-sm)">{teamName(t)}</span>}
      <span class="what truncate grow"><StateWord status={st} /></span>
      {inline
        ? <Menu class="icon-btn" align="end" label={tx('app.side_panel.agent_actions')} trigger={<Icon name="ellipsis" size={16} />} items={[
          agent.state !== 'stopped' && agent.state !== 'failed' && { label: tx('app.side_panel.stop_agent'), icon: 'circle-stop', onSelect: () => act.stopAgent(agent.id) },
          agent.state === 'stopped' && { label: tx('app.side_panel.resume'), icon: 'play', onSelect: () => act.resumeAgent(agent.id) },
          { label: tx('app.side_panel.open_its_terminal'), icon: 'square-terminal', onSelect: () => (live.on ? go(`/p/${project.id}/terminal`) : act.setPref('termOpen', true)) },
          { label: tx('app.side_panel.open_its_worktree_in_git'), icon: 'git-branch', onSelect: () => go(`/p/${project.id}/git`) },
        ].filter(Boolean)} />
        : <>
          <a class="icon-btn" href={href(routeForAgent(s, agent) + (s.ui.panelReq && !isLead ? '?req=' + s.ui.panelReq : ''))} aria-label={tx('app.side_panel.open_this_thread_in_the_main')} data-tip={tx('app.side_panel.open_in_the_main_view')} data-tip-side="left">
            <Icon name="maximize-2" size={14} />
          </a>
          <button type="button" class="icon-btn only-phone" aria-label={tx('app.side_panel.close')} onClick={close}><Icon name="x" size={16} /></button>
        </>}
    </div>
    <ThreadView key={agent.id} {...samplePageThread(s, agent.id, now, act.openSidePanel)} focusId={!isLead && (focusReq || s.ui.panelReq) ? 'req-' + (focusReq || s.ui.panelReq) : null} />
    {canMessage(s, agent) ? <Composer s={s} agentId={agent.id} /> : <ReadOnlyBar s={s} agent={agent} onLead={onBack} />}
  </Root>;
}
// The Agents view of the mock: the agents, and the board the agents write to each other on.
// The message board of a project in the mock. A link from the lead to one message opens that message's channel and thread.
function BoardView({ s, project, route }: { s: State; project: Project; route: Route }) {
  const post = route.parts[3] === 'post' ? s.posts.find((p) => p.id === route.parts[4]) : null;
  useEffect(() => {
    if (post) { go(`/p/${project.id}/message-board/${post.channel}?t=${post.id}`); setTimeout(() => document.getElementById('post-' + post.id)?.scrollIntoView({ block: 'center' }), 80); }
  }, [post?.id]);
  return <div class="ag-view">
    <StatusNav s={s} project={project} current="messages" />
    <MessagesTab s={s} project={project} route={route} />
  </div>;
}
// The addresses of a real project, by their view and the further parts each view knows. `ANY` stands
// for one part of any name, such as a sprint or an agent. A view with a name is one the server does not
// send yet: each of its addresses keeps the address and says so. Any other address is a missing page.
const ANY = '*';
const REAL_VIEWS: Record<string, { name: string; subs: string[][] }> = {
  'end-result': { name: '', subs: [[]] }, questions: { name: '', subs: [[], [ANY]] },
  center: { name: tx('app.command_center_navigation.command_center'), subs: [[]] },
  status: { name: '', subs: [[], ['overview'], ['review'], ['messages'], ['result'], ['runs']] },
  actions: { name: tx('app.command_center_navigation.actions'), subs: [[]] },
  design: { name: tx('app.command_center_navigation.design'), subs: [[], ...['screens', 'changes', 'components', 'data', 'file', 'browser', 'previews', 'architecture'].map((v) => [v]), ['screen', ANY], ['file', ANY], ['file', ANY, ANY]] },
  files: { name: tx('app.command_center_navigation.files'), subs: [[]] }, git: { name: tx('app.command_center_navigation.git'), subs: [[]] },
  settings: { name: tx('app.command_center_navigation.settings'), subs: [[], ['general'], ['agents'], ['models'], ['workflow'], ['previews'], ['agent-files']] },
  board: { name: '', subs: [[], ['table'], ['roadmap']] },
  sprint: { name: '', subs: [[ANY], [ANY, 'requests'], [ANY, 'tasks'], [ANY, 'acceptance'], [ANY, 'plan'], [ANY, 'tasks', ANY]] },
  task: { name: tx('app.command_center_navigation.task'), subs: [[ANY]] }, team: { name: '', subs: [[], [ANY]] }, agents: { name: tx('app.command_center_navigation.agents'), subs: [[]] },
  chats: { name: tx('chats.tab'), subs: [[], [ANY]] },
  conversation: { name: tx('app.command_center_navigation.conversation'), subs: [[], [ANY]] },
  'message-board': { name: '', subs: [[], [ANY], ['post', ANY]] },
  terminal: { name: tx('app.command_center_navigation.the_terminal'), subs: [[]] },
};
const realView = (tab: string, rest: string[], project: Project) => {
  // The import shell owns step validation and replaces stale or inaccessible steps.
  if (tab === 'center' && isImportProject(project) && rest.length === 1) return REAL_VIEWS.center;
  if (!Object.hasOwn(REAL_VIEWS, tab)) return null;
  const view = REAL_VIEWS[tab];
  return view.subs.some((sub) => sub.length === rest.length && sub.every((part, i) => part === ANY || part === rest[i])) ? view : null;
};
const REAL_TABS = ['end-result', 'center', 'board', 'questions', 'status', 'message-board', 'agents', 'actions', 'design', 'files', 'git', 'settings'];

// `column` takes the place of the agent's conversation, such as the start of a repository agent that does not exist yet.
function RealProjectShell({ s, lead, column, label, route, home, tabrow, flush, list = false, children }: {
  s: State; lead?: Agent | undefined; column?: ComponentChildren; label?: string; route: Route; home: boolean; tabrow: ComponentChildren; flush: boolean;
  list?: boolean; children: ComponentChildren;
}) {
  const scope = server.captureSession();
  const narrow = useMedia('(max-width: 1100px)');
  const pane = s.ui.mcPane || (home ? 'talk' : 'doc');
  // A view such as Architecture can draw its own conversation in the column of a wide window, in place of the agent.
  // A narrow window shows one half at a time, so the view keeps its conversation over itself there.
  const viewSide = !narrow && s.ui.sideView ? s.ui.sideView : null;
  const talk = narrow ? pane === 'talk' : !!s.prefs.panelOpen || !!viewSide;
  useEffect(() => (narrow ? undefined : holdSideSlot()), [narrow]);
  // The native browser closes its tabs on unmount. Keep it beside the chat
  // on both repository and project views so the owner can share an open tab.
  const { path } = route;
  const browser = !!window.studioBrowser && route.parts[2] === 'design' &&
    (designPage(route) === 'browser' || (!route.parts[3] && !mockupsOffered()));
  const side = !narrow || pane === 'doc' || browser;
  const both = talk && side;
  const resizable = both && !narrow;
  const previousPath = useRef(path);
  const root = useRef<HTMLDivElement>(null);
  const cols = useRef<HTMLDivElement>(null);
  const talkEl = useRef<HTMLElement>(null);
  const [widths, setWidths] = useState({ talk: 520, all: 1200 });
  useEffect(() => {
    if (narrow && previousPath.current !== path && leadColumnArrival !== path) showView();
    leadColumnArrival = undefined;
    previousPath.current = path;
    const row = root.current?.querySelector<HTMLElement>(':scope > .tabrow');
    const tab = row?.querySelector('.tab[aria-current="page"]');
    if (!row || !tab) return;
    const bounds = tab.getBoundingClientRect();
    const left = row.querySelector('.tab-start')?.getBoundingClientRect().right ?? row.getBoundingClientRect().left;
    const right = row.getBoundingClientRect().right;
    if (bounds.right > right - 16) row.scrollLeft += bounds.right - right + 16;
    else if (bounds.left < left + 10) row.scrollLeft += bounds.left - left - 10;
  }, [path, narrow]);
  useLayoutEffect(() => {
    const all = cols.current; const column = talkEl.current;
    if (!resizable || !all || !column || typeof ResizeObserver === 'undefined') return;
    const measure = () => setWidths((old) => {
      const talk = column.offsetWidth; const width = all.offsetWidth;
      return old.talk === talk && old.all === width ? old : { talk, all: width };
    });
    const observer = new ResizeObserver(measure);
    measure();
    observer.observe(all);
    observer.observe(column);
    return () => observer.disconnect();
  }, [resizable]);
  return <div ref={root} class={cx('mc', narrow && 'narrow', narrow && browser && talk && 'browser-split')}>
    {tabrow}
    <div ref={cols} class={cx('mc-cols', !both && 'solo')} style={resizable && s.prefs.talkWidth ? { '--talk-w': s.prefs.talkWidth + 'px' } : undefined}>
      {talk && <section ref={talkEl} class="mc-talk" aria-label={viewSide ? viewSide.label : label ?? lead?.name}>
        {viewSide ? <div key={viewSide.id} class="mc-side-slot" ref={setSideSlot} />
          : column ?? (scope && lead && <RealAgentThread key={lead.id} s={s} agent={lead} scope={scope} />)}
        {resizable && <Resizer side="right" label={tx('mission.project_shell.resize_the_conversation')} tip={false}
          value={widths.talk} min={320} max={Math.max(320, widths.all - 360)} reset={null} onChange={(v) => act.setPref('talkWidth', v)} />}
      </section>}
      {side && <div class={cx('mc-pane', !list && 'no-list')} style={list && s.prefs.listWidth ? { '--list-w': s.prefs.listWidth + 'px' } : undefined}>
        <div class="view-body" style={flush ? 'overflow:hidden;display:flex;flex-direction:column' : ''}>{children}</div>
      </div>}
    </div>
  </div>;
}

// Project Settings → General of a project on a server: its name and goal, its Code (the branch, the worktree, the
// machine and the merge target), and archiving, restoring and deleting it.
function RealProjectGeneral({ s, project }: { s: State; project: Project }) {
  return <ServerProjectGeneral s={s} project={project} code={<section style="max-width:720px" aria-label={tx('repositories.page.code')}><ProjectCode s={s} project={project} /></section>} />;
}
// The pages of a project's Settings on a server, with the row of its pages. Workflow is a page when the server keeps the
// project's settings.
function RealProjectSettingsPages({ s, project, page }: { s: State; project: Project; page: string }) {
  const pages: [id: string, label: string, path: string][] = [['general', tx('app.project_settings_tabs.general'), ''], ['agents', tx('app.project_settings_tabs.agents'), '/agents'],
    ...(settingsOffered() ? [['models', 'Models', '/models'] as [string, string, string]] : []),
    ...(settingsOffered() ? [['workflow', tx('app.project_settings_tabs.workflow'), '/workflow'] as [string, string, string]] : []),
    ...(previewsOffered() ? [['previews', tx('app.project_settings_tabs.previews'), '/previews'] as [string, string, string]] : []),
    ...(agentFilesOffered() ? [['agent-files', tx('agent_files.nav'), '/agent-files'] as [string, string, string]] : [])];
  return <div class="wf" data-main>
    <nav class="wf-nav" aria-label={tx('app.project_view.settings_pages')}>
      {pages.map(([id, label, path]) => <a key={id} class="wf-tab" aria-current={page === id ? 'page' : undefined} href={href(`/p/${project.id}/settings${path}`)}>{label}</a>)}
      <span class="grow" />
      <Saved s={s} />
    </nav>
    {page === 'general' ? <RealProjectGeneral s={s} project={project} />
      : page === 'models' && settingsOffered() ? <ModelsPage key={project.id} s={s} projectId={project.id} />
      : page === 'agents' ? <RealProjectSettings s={s} project={project} />
      : page === 'workflow' && settingsOffered() ? <WorkflowSettings s={s} project={project} />
      : page === 'previews' && previewsOffered() ? <PreviewSettings s={s} project={project} />
      : page === 'agent-files' && agentFilesOffered() ? <AgentFilesPage s={s} levelKey={{ projectId: project.id }} repositoryId={project.repo} />
      : <NotConnected what={page === 'previews' ? tx('app.project_view.page_name.previews') : 'Settings'} />}
  </div>;
}
// The lead starts beside progress only. A manual toggle belongs to this step and
// never changes the conversation preference shared by ordinary projects.
function ImportWorkspace({ s, project, path, tabs, navigation, children }: {
  s: State; project: Project; path: string; tabs: TabItem[]; navigation: ReturnType<typeof importNavigation>; children: ComponentChildren;
}) {
  const [talk, setTalk] = useState(navigation.shown === 'import');
  const [requested, setRequested] = useQuery('req');
  useEffect(() => {
    if (!requested || navigation.shown !== 'import') return;
    setTalk(true);
    // Connected threads already focus the request named in the address.
    if (s.server.agentMode) return;
    const request = s.requests.find(r => r.id === requested && r.project === project.id && r.status === 'open');
    if (request) showSampleRequest(request);
    setRequested(null);
  }, [requested, project.id, navigation.shown]);
  return <div class="workspace"><div class="view">
    <ProjectShell s={s} project={project} path={path} flush talkOpen={talk} tabrow={
      <nav class="tabrow ic-nav" aria-label={tx('app.project_view.project_views')}>
        <button type="button" class="btn sm ghost tab-start" aria-pressed={talk} onClick={() => setTalk(!talk)}>
          <Icon name="message-square" size={14} />{tx('import_center.lead')}
        </button>
        <Tabs tabs={tabs} current="center" base={`/p/${project.id}/`} />
        <ImportSteps navigation={navigation} />
      </nav>
    }>{children}</ProjectShell>
  </div></div>;
}

function ProjectView({ s, route, project }: { s: State; route: Route; project: Project }) {
  // Closing the filter of the command center lasts until the owner leaves the project.
  useEffect(() => () => resetFilter(), [project.id]);
  useEffect(() => { if (live.on && route.parts[2] !== 'design') void mocks.loadMocks(project.id); }, [project.id, s.boardRevision]);
  const importing = isImportProject(project);
  const home = homeTab(s, project);
  const tab = route.parts[2] || home; const lead = leadOf(s, project);
  // A project of the real workspace keeps every address it is given. Its views show only what the server sends.
  const real = !!s.server.agentMode;
  const deliverables = importing && tab === 'deliverables' && !route.parts[3];
  const realPage = real && (tab !== 'chats' || chatsOffered()) ? realView(tab, route.parts.slice(3), project) : null;
  // The phase of a project on a server. Past 1 Define, the End result is a view of Status and the Command center is the first view.
  useStage(s, real ? project.id : null);
  // The project's test runs stay open while it is shown, so its idle agents can show "Waiting for tests".
  useProjectRuns(project, real);
  // The project's action runs stay open while it is shown, so the Actions tab can carry the failed-full-run mark.
  const realFullRunFailed = useFailedFullRun(project, real);
  const realDefined = real && !inDefine(project.id);
  const realStage = real ? projectStage(project.id) : undefined;
  // An old address moves to the address of the page that took its place, so a page has one address.
  const oldTask = tab === 'task' ? byId(s.tasks, route.parts[3]) : undefined;
  // The four words that were in an address before 2026-11-23. Each keeps the rest of its address.
  const renamed = ({ workflow: 'status', project: 'end-result', messages: 'message-board', mocks: 'design' } as Record<string, string>)[tab];
  const p3 = route.parts[3]; const q = route.query.toString();
  const finishedPage = tab === 'status' && p3 === 'result' && isFinishedPhase(realStage?.phaseId);
  const chatAgent = tab === 'conversation' ? byId(s.agents, p3 || lead.id) : null;
  const chatName = chatAgent?.project === project.id ? chatAgent.name : undefined;
  // An address without a view moves to the project's first view once the project's stage names it.
  const moved = real ? (!route.parts[2] && home ? home + (q ? '?' + q : '') : null) : oldTask ? `sprint/${oldTask.sprint}/tasks/${oldTask.id}`
    : renamed ? [renamed, ...route.parts.slice(3).map(encodeURIComponent)].join('/') + (q ? '?' + q : '')
    : live.on ? null : tab === 'map' ? 'design/architecture' : tab === 'agents' ? 'status' : tab === 'status' && p3 === 'runs' ? 'actions' : tab === 'status' && p3 === 'result' ? 'end-result'
    : tab === 'terminal' ? 'board' : (tab === 'board' || tab === 'center') && homeTab(s, project) === 'end-result' ? 'end-result' : null;
  useEffect(() => {
    if (!moved) return;
    if (tab === 'terminal') act.setPref('termOpen', true);
    if (leadColumnArrival === `/p/${project.id}` && !route.parts[2]) leadColumnArrival = `/p/${project.id}/${home}`;
    swap(`/p/${project.id}/${moved}`);
  }, [moved, project.id]);
  // The name of the page in the browser's tab and history.
  const pageName = (): string => {
    if (deliverables) return tx('workflow.result.deliverables');
    if (importing && tab === 'design' && p3 === 'architecture') return tx('import_center.map');
    if (real && !realPage) return tx('app.project_view.not_found');
    if (tab === 'center' && importing) return tx('import_center.tab');
    if (tab === 'sprint') return (route.parts[5] && byId(s.tasks, route.parts[5])?.label) || byId(s.sprints, p3)?.label || tx('app.project_page_titles.sprint');
    if (tab === 'task') return byId(s.tasks, p3)?.label || tx('app.project_page_titles.task');
    if (tab === 'team') { const tm = teamOf(s, p3!); return tm ? teamName(tm) : tx('app.project_page_titles.team'); }
    if (tab === 'chats') return tx('chats.tab');
    if (tab === 'conversation') return chatName || tx(importing ? 'import_center.lead' : 'app.project_view.project_lead');
    if (tab === 'agents') return tx('app.project_page_titles.agents');
    if (tab === 'status') return finishedPage ? tx('workflow.finished.title') : p3 === 'review' ? tx('app.project_page_titles.reviews') : tx('app.project_page_titles.status');
    if (tab === 'settings') return ({ agents: tx('app.project_view.page_name.agents'), workflow: tx('app.project_view.page_name.workflow'), previews: tx('app.project_view.page_name.previews') } as Record<string, string>)[p3 || ''] || tx('app.project_page_titles.settings');
    if (tab === 'design') return ({ architecture: tx('app.project_view.page_name.architecture'), browser: tx('app.project_view.page_name.browser'), previews: tx('browser.preview_settings.previews'), file: tx('app.project_view.page_name.file') } as Record<string, string>)[designPage(route) || ''] || tx('app.project_page_titles.design');
    return ({ center: tx('app.project_view.page_name.center'), board: tx('app.project_view.page_name.board'), 'end-result': tx('app.project_view.page_name.end_result'), questions: tx('app.project_view.page_name.questions'), actions: tx('app.project_view.page_name.actions'), 'message-board': tx('app.project_view.page_name.message_board'), files: tx('app.project_view.page_name.files'), git: tx('app.project_view.page_name.git') } as Record<string, string>)[tab] || tx('app.project_view.not_found');
  };
  useEffect(() => { document.title = tx('app.document_title.project', { page: pageName(), project: project.name }); return () => { document.title = tx('app.document_title.default'); }; }, [route.path, project.name, chatName, finishedPage]);
  const narrow = useMedia('(max-width: 1180px)');
  // An address that is moving shows nothing for the one frame before it moves.
  if (moved) return null;
  // An address without a view waits for the project's stage.
  if (real && !tab) return <div class="page" data-main aria-busy="true" />;
  const other = s.ui.panelAgent && agentOf(s, s.ui.panelAgent);
  const side = other && other.project === project.id && other.id !== chatAgent?.id ? other : null;
  const open = answerableRequests(s, { project: project.id }).length;
  const proposals = pendingProposals(s, project).length + importRetries(s, project).length;
  const tabs: TabItem[] = importing ? [
    { id: 'center', label: tx('import_center.tab'), icon: 'layers' },
    { id: 'deliverables', label: tx('workflow.result.deliverables') },
    { id: 'board', label: tx('app.project_navigation.board') },
    { id: 'design/architecture', label: tx('import_center.map') },
    { id: 'questions', label: tx('app.project_navigation.questions'), count: waitingQuestions(s, project.id).length, tone: 'warn' },
    { id: 'files', label: tx('app.project_navigation.files') },
    { id: 'git', label: tx('app.project_navigation.git') },
    { id: 'settings', label: tx('app.project_navigation.settings') },
  ] : [
    // One place: the end result while the project is being defined, and the board from then on.
    // A defined project's end result opens from Status.
    // The command center is the first view of a project that is past Define.
    !live.on && (real || homeTab(s, project) === 'center') && { id: 'center', label: tx('app.project_view.page_name.center'), icon: 'layout-dashboard', short: true },
    real && chatsOffered() && { id: 'chats', label: tx('chats.tab') },
    (live.on || real || homeTab(s, project) !== 'end-result') && { id: 'board', label: tx('app.project_navigation.board') },
    !live.on && (proposals || homeTab(s, project) === 'end-result') && { id: 'end-result', count: proposals, tone: 'warn', label: tx('app.project_navigation.end_result') },
    // The mock has a view for the questions of a project. The live website does not have it yet.
    !live.on && { id: 'questions', label: tx('app.project_navigation.questions'), count: waitingQuestions(s, project.id).length, tone: 'warn' },
    // The view says where the project is, so its tab carries the stage. The address keeps its old name.
    { id: 'status', label: <>{tx('app.project_navigation.status')}<span class="tab-word">{realStage ? phaseName(project.id, realStage.phaseId) : stageWord(project.stage)}</span></> },
    // The server's Message board has its own tab. In the mock it is a page of Status.
    real && { id: 'message-board', label: tx('app.project_navigation.messages') },
    // Actions says in a word when the last full run failed. Its old address was a tab of Status.
    { id: 'actions', label: (real ? realFullRunFailed : actionsFailed(s, project)) ? <>{tx('app.project_navigation.actions')}<i class="dot failed" role="img" aria-label={tx('action_runs.tab_mark')} data-tip={tx('action_runs.tab_mark')} /></> : tx('app.project_navigation.actions') },
    // Design holds the drawn screens, the design file, the running product and the architecture.
    (!live.on || project.hasMocks || project.stage === 'Design' || s.mocks[project.id]?.screens.length) && { id: 'design', label: tx('app.project_navigation.design') },
    // The mock has no Chat tab: the conversation keeps to the left of every view.
    live.on && (chatAgent && chatAgent.role !== 'project-lead'
      ? { id: 'conversation', label: agentLabel(s, chatAgent, { withTeam: true }), icon: 'eye' }
      : { id: 'conversation', label: tx('app.project_navigation.chat'), count: open, tone: 'warn' }),
    // In the mock the message board is a tab of Status, and the terminal is a panel under the view.
    live.on && { id: 'message-board', label: tx('app.project_navigation.messages') },
    (live.on || real && workOffered()) && { id: 'agents', label: tx('app.project_navigation.agents') },
    live.on && { id: 'terminal', label: tx('app.project_navigation.terminal') },
    { id: 'files', label: tx('app.project_navigation.files') },
    { id: 'git', label: tx('app.project_navigation.git') },
    { id: 'settings', label: tx('app.project_navigation.settings') },
  ].filter(Boolean);
  const actions = tab === 'actions' || tab === 'status' && route.parts[3] === 'runs';
  // An address that names an agent the project does not have says so.
  const lost = !live.on && tab === 'conversation' && !!p3 && (!chatAgent || chatAgent.project !== project.id);
  // Another agent's page stands beside its conversation.
  const viewed = !live.on && tab === 'conversation' && chatAgent && chatAgent.project === project.id && chatAgent.id !== lead.id ? chatAgent : null;
  const serverAgentDetails = real && (workOffered() || filesOffered() && gitOffered()) ? viewed : null;
  // After Define the end result is a tab of Status, and the lead's own address shows the board.
  const defined = !live.on && homeTab(s, project) === 'center';
  const status = tab === 'status' || !live.on && (tab === 'agents' || tab === 'message-board') || defined && tab === 'end-result';
  // The terminal is a panel under the view, as in a code editor. Its old address opens the board with the panel.
  const term = !live.on && !real && (!!s.prefs.termOpen || tab === 'terminal');
  // On a server that answers terminals, the panel holds the project's terminals.
  const serverTerm = real && terminalsOffered() && !!s.prefs.termOpen;
  const withServerTerm = (view: ComponentChildren, fill: boolean) => serverTerm ? <div class="with-term">
    <div class={cx('wt-view', fill && 'fill')}>{view}</div>
    <ServerTerminalPanel s={s} place={{ projectId: project.id }} />
  </div> : view;
  const current = deliverables ? 'deliverables' : importing && tab === 'design' && p3 === 'architecture' ? 'design/architecture'
    : real ? (realPage && REAL_TABS.includes(tab) ? (tab === 'end-result' && realDefined && !importing ? 'status' : tab) : realPage && tab === 'sprint' ? 'board' : realPage && tab === 'team' ? 'status' : null) : actions ? 'actions' : viewed ? null : status ? 'status' : ['sprint', 'task'].includes(tab) ? 'board' : tab === 'team' ? (live.on ? null : 'status') : lost ? null : !live.on && tab === 'conversation' ? (defined ? 'center' : 'end-result') : tab;
  const wizard = current === 'center' && tab === 'center' && importing ? importNavigation(s, project, p3) : null;
  // The panel docks the lead beside every view except Chat, which is the thread itself.
  // The Project view holds the lead's conversation itself.
  const docked = side || (tab === 'conversation' || tab === 'end-result' ? null : lead);
  const wantPanel = docked && s.prefs.panelOpen && !(narrow && s.ui?.panelAuto !== true);
  const showPanel = docked && (narrow ? s.ui?.panelDrawer : s.prefs.panelOpen || !!side);
  const togglePanel = () => (narrow ? update((st) => { st.ui = { ...(st.ui || {}), panelDrawer: !st.ui?.panelDrawer }; }) : act.setPref('panelOpen', !s.prefs.panelOpen));
  const leadChat = importing && tab === 'conversation' && !viewed && !lost && (!real || !!realPage);
  if (leadChat || realPage && (tab === 'chats' || tab === 'conversation' && !serverAgentDetails)) return <div class="workspace">
    <div class="view">
      <nav class="tabrow" aria-label={tx('app.project_view.project_views')} onClick={(e) => { if ((e.target as Element).closest('.tab')) showView(); }}>
        {importing && <a class="btn sm ghost tab-start" href={href(`/p/${project.id}/conversation`)} aria-current={leadChat ? 'page' : undefined}>
          <Icon name="message-square" size={14} />{tx('import_center.lead')}
        </a>}
        <Tabs tabs={tabs} current={tab === 'chats' ? tab : null} base={`/p/${project.id}/`} />
      </nav>
      <div class="view-body" style="overflow:hidden;display:flex;flex-direction:column">
        {withServerTerm(tab === 'chats'
          ? <ChatsPage key={project.id} s={s} lead={lead} parent={{ scope: ChatScope.PROJECT, projectId: project.id }} project={project} route={route} />
          : <ChatTab s={s} project={project} agentId={p3 || lead.id} route={route} />, true)}
      </div>
    </div>
  </div>;
  const serverDesign = !!realPage && tab === 'design' && (mockupsOffered() || browserAvailable() || mapsOffered());
  let body: ComponentChildren;
  // Import scope approval and review keep their own end-result address.
  // The import project has a separate, empty Deliverables tab.
  if (deliverables) body = <div class="page" data-main />;
  else if (wizard) body = <ImportCenter s={s} project={project} navigation={wizard} />;
  else if (real) body = realPage && finishedPage ? <div class="wf" data-main>
      <ServerStatusNav project={project} current="finished" />
      <ServerFinished key={project.id} s={s} p={project} />
    </div>
    : realPage && importing && tab === 'end-result' ? <EndResultView s={s} project={project} />
    : realPage && (tab === 'end-result' && realDefined || tab === 'status' && p3 === 'result') ? <div class="ag-view">
      <ServerStatusNav project={project} current="result" />
      <EndResultView s={s} project={project} />
    </div>
    : realPage && tab === 'end-result' ? <EndResultView s={s} project={project} />
    // A server without the Board's service sends no phases, sprints, teams or reviews.
    : realPage && tab === 'status' && p3 === 'review' && workOffered() ? <div class="wf" data-main>
      <ServerStatusNav project={project} current="review" />
      <ServerReviews s={s} p={project} />
    </div>
    : realPage && tab === 'status' && (!p3 || p3 === 'overview') && workOffered() ? <div class="wf" data-main>
      <ServerStatusNav project={project} current="overview" />
      <ServerOverview s={s} p={project} />
    </div>
    : realPage && tab === 'status' ? <NotConnected what="Status" />
    : realPage && tab === 'team' && workOffered() ? (p3 ? <ServerTeamPage s={s} project={project} teamId={p3} /> : <ServerTeams s={s} project={project} />)
    : realPage && tab === 'team' ? <NotConnected what="Team" />
    : realPage && serverAgentDetails ? <AgentPage key={serverAgentDetails.id} s={s} project={project} agent={serverAgentDetails} />
    : realPage && tab === 'questions' ? <QuestionsTab s={s} project={project} route={route} />
    : realPage && tab === 'center' ? <ProjectCenter s={s} project={project} />
    : realPage && tab === 'board' ? <Board s={s} project={project} route={route} />
    : realPage && tab === 'sprint' ? <SprintPage s={s} project={project} sprintId={route.parts[3]!} tab={route.parts[4]} task={route.parts[5]} />
    : realPage && tab === 'message-board' ? <MessagesTab s={s} project={project} route={route} />
    : realPage && tab === 'agents' && workOffered() ? <AgentsTab key={project.id} s={s} project={project} />
    : realPage && tab === 'settings' ? <RealProjectSettingsPages s={s} project={project} page={p3 || 'general'} />
    // Files and Git show the project's checkouts when the server answers them.
    : realPage && tab === 'files' && filesOffered() ? <ServerFilesTab s={s} place={{ projectId: project.id }} base={`/p/${project.id}`} name={project.name} route={route} />
    : realPage && tab === 'git' && gitOffered() ? <GitTab s={s} project={project} place={{ projectId: project.id }} />
    // The Actions tab shows the project's test runs when the server runs tests (stage 2, part 11).
    // The Actions tab shows the project's action files and their runs when the server runs them (part 9, sprint F).
    : realPage && tab === 'actions' && actionsOffered() ? <ActionsTab s={s} project={project} route={route} />
    : realPage && tab === 'actions' && testsOffered() ? <ServerActions s={s} project={project} route={route} />
    // The Design view shows the running product and the map of the code when the server answers them.
    : serverDesign ? <ServerDesignTab s={s} place={project} base={`/p/${project.id}/design`} route={route} back />
    : realPage ? <NotConnected what={realPage.name} />
    : <div class="page">
      <Empty title={tx('app.project_view.this_page_does_not_exist')}>
        <a class="link" href={href(`/p/${project.id}/${homeTab(s, project)}`)}>{tx('app.project_view.open_project')}</a>
      </Empty>
    </div>;
  else if (lost) body = <div class="page">
    <Empty title={tx('app.project_view.this_agent_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/status`)}>{tx('app.project_view.project_agents')}</a>
    </Empty>
  </div>;
  else if (viewed) body = <AgentPage s={s} project={project} agent={viewed} />;
  else if (defined && tab === 'end-result') body = <div class="ag-view">
    <StatusNav s={s} project={project} current="result" />
    <EndResultView s={s} project={project} />
  </div>;
  else if (defined && (tab === 'conversation' || tab === 'center')) body = <ProjectCenter s={s} project={project} />;
  else if ((tab === 'end-result' || tab === 'conversation') && !live.on) body = <EndResultView s={s} project={project} />;
  else if (tab === 'board') body = <Board s={s} project={project} route={route} />;
  else if (tab === 'sprint') body = <SprintPage s={s} project={project} sprintId={route.parts[3]!} tab={route.parts[4]} task={route.parts[5]} />;
  else if (tab === 'task') body = <TaskPage s={s} project={project} taskId={route.parts[3]!} />;
  else if (tab === 'team') body = <TeamPage s={s} project={project} teamId={route.parts[3]!} />;
  else if (!live.on && tab === 'questions') body = <QuestionsTab s={s} project={project} route={route} />;
  else if (actions) body = <ActionsTab s={s} project={project} route={route} />;
  else if (status && tab !== 'message-board' && tab !== 'end-result') body = <WorkflowTab s={s} project={project} route={route} />;
  else if (tab === 'design') body = <DesignTab s={s} project={project} route={route} />;
  else if (tab === 'conversation') body = <ChatTab s={s} project={project} agentId={chatAgent?.id || route.parts[3]} route={route} />;
  else if (!live.on && tab === 'message-board') body = <BoardView s={s} project={project} route={route} />;
  else if (!live.on && tab === 'terminal') body = <Board s={s} project={project} route={route} />;
  else if (tab === 'message-board') body = <MessagesTab s={s} project={project} route={route} />;
  else if (tab === 'agents') body = <AgentsTab s={s} project={project} />;
  else if (live.on && ['terminal', 'files'].includes(tab)) body = <NotConnected what={tab === 'files' ? 'Files' : 'The terminal'} />;
  else if (tab === 'terminal') body = <TerminalTab s={s} project={project} route={route} />;
  else if (tab === 'files') body = <FilesTab s={s} project={project} route={route} />;
  else if (tab === 'git') body = <GitTab s={s} project={project} />;
  else if (tab === 'settings') { const page = live.on ? '' : ['agents', 'models', 'workflow', 'previews'].includes(p3 || '') ? p3! : 'general';
    // Settings has four short pages, so no page needs a long scroll: the project and its code, who
    // works on it, the rules of its workflow, and what the Browser page can run.
    body = live.on ? <ProjectSettings s={s} project={project} /> : <div class="wf" data-main>
      <nav class="wf-nav" aria-label={tx('app.project_view.settings_pages')}>
        {[['general', tx('app.project_settings_tabs.general'), ''], ['agents', tx('app.project_settings_tabs.agents'), '/agents'], ['models', 'Models', '/models'], ['workflow', tx('app.project_settings_tabs.workflow'), '/workflow'], ['previews', tx('app.project_settings_tabs.previews'), '/previews']].map(([id, label, path]) => <a key={id} class="wf-tab" aria-current={page === id ? 'page' : undefined} href={href(`/p/${project.id}/settings${path}`)}>
          {label}
        </a>)}
        <span class="grow" />
        <Saved s={s} />
      </nav>
      {page === 'models' ? <ModelsPage key={project.id} s={s} projectId={project.id} /> : page === 'workflow' ? <WorkflowSettings s={s} project={project} /> : page === 'previews' ? <PreviewSettings s={s} project={project} />
        : <ProjectSettings s={s} project={project} page={page as 'general' | 'agents'} />}
    </div>; }
  else if (tab === 'board' || live.on) body = <Board s={s} project={project} route={route} />;
  else body = <div class="page">
    <Empty title={tx('app.project_view.this_page_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/${homeTab(s, project)}`)}>{tx('app.project_view.open_project')}</a>
    </Empty>
  </div>;
  const serverCode = !!realPage && (tab === 'files' && filesOffered() || tab === 'git' && gitOffered());
  const flush = real ? !!realPage && ['end-result', 'questions', 'board', 'sprint', 'message-board'].includes(tab) || serverCode || serverDesign : ['end-result', 'conversation', 'terminal', 'git', 'files', 'message-board', 'design', 'board', 'sprint', 'questions'].includes(tab);
  // With the terminal open, the view keeps the upper part and the terminal takes the lower part.
  const fill = !viewed && (!!wizard || flush || tab === 'conversation');
  if (term) body = <div class="with-term">
    <div class={cx('wt-view', fill && 'fill')}>{body}</div>
    <TerminalPanel s={s} place={project} onClose={() => { if (tab === 'terminal') go(`/p/${project.id}/board`); }} />
  </div>;
  else body = withServerTerm(body, fill);
  if (wizard) return <ImportWorkspace key={project.id + '/' + wizard.shown} s={s} project={project} path={route.path} tabs={tabs} navigation={wizard}>{body}</ImportWorkspace>;
  const focus = !!s.ui.focus && (tab === 'board' || tab === 'design' && p3 === 'architecture');
  if (real) {
    const home = current === 'end-result' && homeTab(s, project) === 'end-result';
    // A team lead chosen in the switch takes the project lead's place in the conversation's column.
    const talkTo = serverAgentDetails || (side && side.role === 'team-lead' ? side : lead);
    const column = serverAgentDetails && <ChatTab s={s} project={project} agentId={serverAgentDetails.id} route={route} />;
    return <div class="workspace"><div class="view">
      <RealProjectShell s={s} lead={talkTo} column={column} route={route} home={home} flush={fill || serverTerm} list={!!realPage && (tab === 'message-board' || tab === 'questions') || serverCode} tabrow={<nav class="tabrow"
        aria-label={tx('app.project_view.project_views')} onClick={(e) => { if ((e.target as Element).closest('.tab')) showView(); }}>
        <TalkToggle s={s} home={home} locked={false} {...(importing && { who: tx('import_center.lead') })} {...(talkTo.id !== lead.id && { who: talkTo.name, short: talkTo.name })} />
        {!importing && !serverAgentDetails && <TalkPick s={s} project={project} current={talkTo} />}
        <Tabs tabs={tabs} current={current} base={`/p/${project.id}/`} />
        {current === 'center' && <div class="tab-end not-phone"><ProjectWidgets s={s} project={project} /></div>}
      </nav>}>
        {body}
      </RealProjectShell>
    </div></div>;
  }
  if (!live.on) {
    // Another agent's thread takes the lead's place in the conversation's column, from its address or from "Open thread".
    const named = tab === 'conversation' && chatAgent && chatAgent.project === project.id && chatAgent.id !== lead.id ? chatAgent : null;
    const otherAgent = named || side;
    const back = () => { act.closeSidePanel(); if (named) { if (history.length > 1) history.back(); else go(`/p/${project.id}/${homeTab(s, project)}`); } };
    // Git, Files, the message board and Questions have a list of their own. It sits on the far right, and it can be hidden.
    const hasList = ['git', 'files', 'message-board'].includes(tab) || (tab === 'questions' && questionsOf(s, project.id).length > 0);
    return <div class="workspace">
      <div class="view">
        <ProjectShell s={s} project={project} path={route.path} home={current === 'end-result' && homeTab(s, project) === 'end-result'} flush={term || fill} focus={focus} other={otherAgent && <SidePanel s={s} agent={otherAgent} project={project} inline onBack={back} focusReq={route.query.get('req')} />} list={hasList && s.prefs.listOpen} tabrow={<nav class="tabrow" aria-label={tx('app.project_view.project_views')} onClick={(e) => { if ((e.target as Element).closest('.tab')) showView(); }}>
          <TalkToggle s={s} home={current === 'end-result' && homeTab(s, project) === 'end-result'} locked={!!otherAgent} who={otherAgent ? agentLabel(s, otherAgent, { withTeam: true }) : importing ? tx('import_center.lead') : 'Project lead'} short={otherAgent ? otherAgent.name : 'Lead'} />
          {!importing && !named && <TalkPick s={s} project={project} current={otherAgent || lead} />}
          <Tabs tabs={tabs} current={current} base={`/p/${project.id}/`} />
          <div class="tab-end not-phone">
              {current === 'center' && <ProjectWidgets s={s} project={project} />}
              <StageMark s={s} project={project} mid={hasList && <button type="button" class="icon-btn" aria-pressed={!!s.prefs.listOpen} aria-label={s.prefs.listOpen ? tx('app.project_view.hide_the_list') : tx('app.project_view.show_the_list')} title={s.prefs.listOpen ? tx('app.project_view.hide_the_list') : tx('app.project_view.show_the_list')} onClick={() => act.setPref('listOpen', !s.prefs.listOpen)}>
                <Icon name="panel-right" size={15} />
              </button>} />
          </div>
        </nav>}>
          {body}
        </ProjectShell>
      </div>
    </div>;
  }
  return <div class="workspace">
    <div class="view">
      {!focus && <nav class="tabrow" aria-label={tx('app.project_view.project_views')}>
        <Tabs tabs={tabs} current={current} base={`/p/${project.id}/`} />
        {docked && !side && <div class="tab-end">
          <button type="button" class="btn sm" aria-pressed={!!showPanel} onClick={togglePanel} data-tip={showPanel ? tx('app.project_view.hide_the_project_lead') : tx('app.project_view.show_the_project_lead')} data-tip-side="left">
            <Avatar agent={lead} s={s} size="sm" />
            <span>{tx('app.project_view.project_lead')}</span>
            <Icon name="panel-right" size={14} />
          </button>
        </div>}
      </nav>}
      <div class="view-body" style={flush ? 'overflow:hidden;display:flex;flex-direction:column' : ''}>{body}</div>
    </div>
    {showPanel && !focus && <>
      {narrow && <div class="drawer-scrim" style="z-index:71" onClick={togglePanel} />}
      <SidePanel s={s} agent={docked!} project={project} />
    </>}
  </div>;
}

// ---- the app --------------------------------------------------------------------
function App() {
  const s = useStore(); const route = useRoute();
  const hideStudioChat = useRef<(() => void) | null>(null);
  const revealSpeaker = (lead: Agent, path: string) => {
    if (lead.project) hideStudioChat.current?.();
    // Repository and team routes can arrive with only the other pane visible.
    // Returning to a parent also clears any team pinned in the project column.
    if (lead.role === 'team-lead' || lead.role === 'project-lead' || lead.role === 'repository-agent') {
      leadColumnArrival = path;
      showLead(store.state, lead.role === 'team-lead' ? lead.id : null);
    }
  };
  const top = route.parts[0] || 'home';
  const compatibility = !live.on && !s.server.repositoryMode;
  // The mock has the Questions view, so a question's card opens there.
  questionsView.on = compatibility;
  const [drawer, setDrawer] = useState(false); const [peek, setPeek] = useState(false);
  const mobile = useMedia('(max-width: 860px)');
  // Keep the desktop preference, and close the drawer when a dialog opens or the window grows.
  useLayoutEffect(() => { if (!mobile || s.dialog) setDrawer(false); }, [mobile, s.dialog]);
  const [repositoryTerminal, setRepositoryTerminal] = useState(false);
  const repositoryReady = s.server.repositoryMode && s.server.status === 'ready' && s.session.status === 'in' && s.server.synced;
  useEffect(() => { if (!repositoryReady) setRepositoryTerminal(false); }, [repositoryReady]);
  const onTerminal = () => toggleTerminal(store.state, parseRoute(), () => {
    setRepositoryTerminal((open) => !open);
    setDrawer(false);
  });
  useKey((e) => {
    if (e.key === 'Escape') setDrawer(false);
    const mod = isMac ? e.metaKey : e.ctrlKey;
    if (mod && e.key.toLowerCase() === 'k') { e.preventDefault(); act.openDialog({ type: 'switcher' }); }
    if (mod && e.key.toLowerCase() === 'b') { e.preventDefault(); act.setPref('sidebarFolded', !store.state.prefs.sidebarFolded); }
    // Control and the backtick key open and close the terminal, on every keyboard, as in a code editor.
    if (!live.on && e.ctrlKey && e.code === 'Backquote') { e.preventDefault(); onTerminal(); }
  }, []);
  useEffect(() => {
    if (!route.parts.length) go('/home');
    if (route.parts[0] === 'subscriptions') go('/harnesses');
    // The old Home tabs keep working: Projects moved to its own page, and Questions and
    // Approvals became the Type filter on Needs attention.
    if (route.path === '/home/projects') go('/projects');
  }, [route.path]);
  // A project's page and a repository's page name themselves. Every other page of the menu names itself here, so
  // the browser's tabs and history tell the pages apart. A page without a name keeps the product's name.
  useEffect(() => {
    if (route.parts[0] === 'p' || !live.on && route.parts[0] === 'r') return;
    const name = top === 'projects' ? tx('app.sidebar.all_projects') : top === 'agent-files' ? tx('agent_files.title') : top === 'r' ? undefined : PAGE_NAMES[top === 'subscriptions' ? 'harnesses' : top];
    document.title = name ? tx('app.document_title.page', { page: name }) : tx('app.document_title.default');
  }, [route.parts[0]]);
  // A server with no repository opens its first run after the sign-in, until the run is finished or skipped.
  useEffect(() => { if (s.server.repositoryMode && s.session.status === 'in' && s.server.synced && top !== 'setup' && top !== 'harnesses' && serverFirstRunOpens(s)) go('/setup'); });
  // The live website opens Home once the engine says this browser is signed in.
  useEffect(() => { if (live.on && s.session.status === 'in' && (route.parts[0] === 'login' || s.session.firstRun && route.parts[0] !== 'setup')) go(s.session.firstRun ? '/setup' : '/home'); }, [s.session.status, s.session.firstRun, route.path]);
  // Every screen that reads a team names it, so a server's teams stay open for every project.
  useWorkspaceTeams(s);
  useEveryStage(s);
  useImportBoards(s);
  // A signed-in page reads the server's records before it shows a screen that needs them.
  useEffect(() => { if (!live.on && s.server.status === 'ready' && s.session.status === 'in' && !s.server.synced) server.ensureReading(); }, [s.server.status, s.session.status, s.server.synced]);
  // The website has no server until one answers at an address. Before the first address, the welcome asks how Studio runs.
  if (!live.on && s.server.status === 'ask' && !welcomePassed()) return <><Welcome s={s} /><Toasts s={s} /></>;
  if (!live.on && s.server.status !== 'ready') return <><Connect s={s} /><Toasts s={s} /></>;
  if (!live.on && s.session.status === 'in' && !s.server.synced) return <main class="auth" aria-busy={!s.conn.watchError}>
    {s.conn.watchError && <div class="auth-card" role="status">
      <Empty icon="wifi-off" title={tx('app.app.records_did_not_arrive')}>{s.conn.watchError}</Empty>
    </div>}
  </main>;
  // The live website asks the engine whether this browser is signed in before it shows anything.
  if (s.session.status === 'checking') return <main class="auth" aria-busy="true" />;
  if (top === 'login' || (s.session.status !== 'in' && (top !== 'setup' || !compatibility))) return <><Login s={s} /><Toasts s={s} /></>;
  const waiting = live.on && !s.snapshotReady;
  if (top === 'setup' && !s.server.repositoryMode && !waiting) return <><FirstRun s={s} /><DialogHost s={s} /><Toasts s={s} /></>;
  if (top === 'setup' && s.server.repositoryMode && serverFirstRunPending()) return <><FirstRun s={s} /><DialogHost s={s} /><Toasts s={s} /></>;
  const project = top === 'p' ? projectOf(s, route.parts[1]) : null;
  let content: ComponentChildren;
  if (waiting) content = <div class="view-body">
    <div class="page" role="status" aria-busy={!s.conn.notice || !!s.conn.starting}>
      <Empty title={!s.conn.starting && s.conn.notice || tx('app.app.loading')} />
    </div>
  </div>;
  // A first run that is done opens Home, and a server without its mark keeps the page unconnected.
  else if (top === 'setup' && s.server.repositoryMode && serverFirstRunPending() === false && settingsOffered()) {
    queueMicrotask(() => {
      // Finishing setup may already have opened the new project before the route hook sees the hash change.
      if (parseRoute().parts[0] === 'setup') swap('/home');
    });
    content = null;
  }
  else if (top === 'setup' && s.server.repositoryMode && serverFirstRunPending() === undefined) content = <div class="view-body"><div class="page" role="status" aria-busy="true"><Empty title={tx('app.app.loading')} /></div></div>;
  else if (top === 'setup' && s.server.repositoryMode) content = <div class="view-body"><NotConnected what="This page" /></div>;
  // The repository's own project of a server has the repository's page.
  else if (top === 'p' && project && isMain(project) && !route.parts[1]!.startsWith(MAIN)) { queueMicrotask(() => swap('/r/' + project.repo)); content = null; }
  else if (top === 'p' && project) content = <ProjectView s={s} route={route} project={project} />;
  else if (top === 'p' && (projectAwaitingJoin(route.parts[1]!) || promotionAwaitingJoin(route.parts[1]!))) content = <div class="view-body">
    <div class="page" role="status" aria-busy="true"><Empty title={tx('app.app.loading')} /></div>
  </div>;
  else if (top === 'p') content = <div class="view-body">
    <div class="page">
      <div class="empty" data-empty>
        <strong>{tx('app.app.this_project_does_not_exist')}</strong>
        <span><a class="link" href={href('/home')}>{tx('app.app.go_to_home')}</a></span>
      </div>
    </div>
  </div>;
  // The live website keeps the older repository page until the engine knows a repository agent.
  else if (top === 'r') content = !live.on ? <RepoView s={s} repoId={route.parts[1]!} route={route} shell={RealProjectShell} /> : route.parts[2] === 'design' ? <RepoDesign s={s} repoId={route.parts[1]!} route={route} /> : <RepoPage s={s} repoId={route.parts[1]!} />;
  else if (top === 'projects') content = <AllProjects s={s} />;
  else if (!live.on && top === 'agent-files' && agentFilesOffered()) content = <SettingsShell s={s} current={top}><div class="svc-page"><AgentFilesPage s={s} levelKey={{}} /></div></SettingsShell>;
  else if (top === 'workflows' && route.parts[1]) content = <Workflows s={s} route={route} />;
  else if (!live.on && ['machines', 'subscriptions', 'harnesses', 'notifications', 'workflows'].includes(top)) content = <SettingsShell s={s} current={top === 'subscriptions' ? 'harnesses' : top}>
    <div class="svc-page">{top === 'machines' ? <><Machines s={s} />{s.server.agentMode && <MachineWorktrees s={s} />}</> : top === 'notifications' ? <Notifications s={s} /> : s.server.agentMode && top !== 'workflows' ? <RealHarnesses s={s} /> : top === 'workflows' ? <Workflows s={s} route={route} /> : s.server.repositoryMode ? <NotConnected what="This page" /> : <Harnesses s={s} />}</div>
  </SettingsShell>;
  else if (top === 'machines') content = <Machines s={s} />;
  else if (top === 'subscriptions' || top === 'harnesses') content = <Harnesses s={s} />;
  else if (top === 'usage' && s.server.agentMode && usageOffered()) content = <LiveUsage s={s} route={route} />;
  else if (top === 'usage' && !live.on) content = s.server.repositoryMode ? <div class="view-body"><NotConnected what="This page" /></div> : <Usage s={s} />;
  else if (top === 'notifications') content = <Notifications s={s} />;
  else if (top === 'workflows') content = <Workflows s={s} route={route} />;
  else if (top === 'settings') content = <ServiceSettings s={s} route={route} />;
  else if (top === 'home' || top === 'usage') content = <Home s={s} route={route} />;
  else content = <div class="view-body">
    <div class="page">
      <Empty title={tx('app.app.this_page_does_not_exist')}><a class="link" href={href('/home')}>{tx('app.app.go_to_home')}</a></Empty>
    </div>
  </div>;
  // Outside a project and a repository, the terminal opens under the page, in the place the owner chose.
  const loose = compatibility && !waiting && top !== 'p' && !terminalHere(s, route).fixed && terminalShown(s, route) ? terminalHere(s, route).place : null;
  if (loose) content = <div class="with-term"><div class="wt-view fill">{content}</div><TerminalPanel s={s} place={loose} /></div>;
  if (repositoryReady && repositoryTerminal) content = <div class="with-term"><div class="wt-view fill">{content}</div><NotConnected what="The terminal" /></div>;
  // On a server that answers terminals, a page outside a project and a repository shows the place the owner chose.
  const looseServer = repositoryReady && serverTerminals(s) && top !== 'p' && top !== 'r' && terminalShown(s, route) ? serverTerminalHere(s, route).place : null;
  if (looseServer) content = <div class="with-term"><div class="wt-view fill">{content}</div><ServerTerminalPanel s={s} place={looseServer} /></div>;
  // Focus hides the sidebar, the top bar, the tab row and the lead panel, so the board fills the window.
  const focus = s.ui.focus && (top === 'p' && ((route.parts[2] || homeTab()) === 'board' || route.parts[2] === 'design' && route.parts[3] === 'architecture') || top === 'r' && route.parts[2] === 'board');
  return <div class={cx('app', !mobile && s.prefs.sidebarFolded && 'folded', !mobile && s.prefs.sidebarFolded && peek && 'peek', mobile && drawer && 'drawer-open', focus && 'focus')} style={{ '--sidebar-w': s.prefs.sidebarWidth + 'px' }}>
    <button type="button" class="btn skip" onClick={() => { const m = document.querySelector<HTMLElement>('.view-body'); m?.setAttribute('tabindex', '-1'); m?.focus(); }}>
      {tx('app.app.skip_to_content')}
    </button>
    <Sidebar s={s} route={route} onNavigate={() => setDrawer(false)} peek={peek} setPeek={setPeek} inactive={mobile && !drawer} terminalOpen={s.server.repositoryMode && !terminalsOffered() ? repositoryTerminal : terminalShown(s, route)} onTerminal={onTerminal} />
    {mobile && drawer && <div class="drawer-scrim" onClick={() => setDrawer(false)} />}
    <VoiceHost s={s} onNavigate={revealSpeaker}>
      <main class="main" id="main-content" tabindex={-1}><TopBar s={s} route={route} project={project} onMenu={() => setDrawer(true)} />{content}</main>
      {repositoryReady && s.server.agentMode && chatsOffered() && <GlobalChat s={s} hideForVoice={hideStudioChat} />}
    </VoiceHost>
    <DialogHost s={s} />
    <Toasts s={s} />
  </div>;
}

// ---- start ----------------------------------------------------------------------
// The mock starts through mount(), so that another page can load it as a package.
// This folder's own page calls it from main.js. A page that loads the package can pass:
//   connection   receives every engine call and pushed update; see engine.js
//   slots        components for the named places above, by name
export { App };
export interface MountOptions { connection?: Connection | null; slots?: Record<string, SlotFill>; mode?: 'mock' | 'live' | string }
function selectWorkspace(state: State): void {
  store.state = state;
  selectHarnessCatalog(state);
}

export function mount(el: Element, { connection, slots: fills, mode = 'mock' }: MountOptions = {}) {
  server.stop();
  setDraftNotice(() => act.toast(tx('app.mount.this_draft_is_too_long_to'), 'error'));
  engine.setConnection(connection);
  slots = fills || {};
  installRowTips();
  act.stopSimulation();
  live.on = mode === 'live';
  if (live.on) return mountLive(el);
  selectWorkspace(emptyWorkspace());
  act.applyPrefs();
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', act.applyPrefs);
  let hasSampleWorkspace = false;
  server.start((repositoryMode) => {
    if (!repositoryMode && hasSampleWorkspace) return;
    act.stopSimulation();
    const previous = store.state;
    const next = repositoryMode ? emptyWorkspace() : sampleWorkspace();
    next.server = { ...previous.server };
    next.prefs = { ...previous.prefs, pinned: next.prefs.pinned };
    selectWorkspace(next);
    hasSampleWorkspace = !repositoryMode;
    if (hasSampleWorkspace) {
      act.startSimulation();
      engine.call('snapshot', {});
      engine.call('subscribe', { after: 0 });
    }
  });
  render(<App />, el);
  return { store, act };
}

function sampleWorkspace(): State {
  const state = seed() as State;
  state.ui = {};
  for (const add of [seedDefine, seedGit, seedTerminal, seedMocks, seedBoard, seedWorkflow, seedService, seedUsage, seedAuth]) add(state);
  return state;
}

function emptyWorkspace(): State {
  const state = emptyState() as State;
  seedTerminal(state);
  return Object.assign(state, {
    ui: {}, define: {}, worktrees: [], gitUi: {}, boardRead: {}, boardUnread: {}, boardRevision: 0,
    boardDetails: {}, taskDetails: {}, setupData: null, boardAgents: {}, projectLeadSettings: {}, notifications: [],
    workflow: {}, mocks: {}, design: {}, machineDetails: null,
    usage: { rows: [], limits: {}, review: { ranAt: 0, findings: [] } },
  });
}

// ---- live mode -------------------------------------------------------------------
// The page that loads the website chooses live mode with mount(el, { connection, mode: 'live' }).
// The store starts empty, nothing from seed() is read, and the simulation never starts. The
// connection fills the store from the engine. It calls the function it is given with a patch
// of whole store keys, such as { repos, projects, agents } or { session } or { conn }, already
// in the store's shape. See engine.js for what the connection provides.
/** A patch from the connection: store keys, and a few signals that are not store keys. */
type LivePatch = Partial<State> & { chatEvent?: Parameters<typeof chat.receive>[0]; git?: Parameters<typeof liveGit.observe>[0]['git'] };
function mountLive(el: Element) {
  const state = emptyWorkspace();
  for (const key of Object.keys(state.settings)) state.settings[key] = typeof state.settings[key] === 'boolean' || typeof state.settings[key] === 'number' ? null : typeof state.settings[key] === 'string' ? '' : {};
  state.settings.quiet = { on: null, from: '', to: '', failed: null };
  selectWorkspace(guardStore(state));
  act.applyPrefs();
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', act.applyPrefs);
  // A screen that changes an engine record outside update() is refused the same way.
  addEventListener('error', onRefusedError);
  addEventListener('unhandledrejection', onRefusedError);
  engine.connection().open?.((patch: LivePatch) => {
    if (patch.session && patch.session.status !== 'checking' && patch.session.status !== 'in') {
      chat.reset(patch.session.status); engineWrite({ threads: {}, pending: {} });
    }
    if (patch.snapshotReady === undefined && patch.projects) patch.snapshotReady = true;
    if (patch.chatEvent) { if (patch.git) liveGit.observe({ git: patch.git }); chat.receive(patch.chatEvent); return; }
    chat.enrich(patch);
    // The Workflow and Mocks tabs keep one record per project. Each live project gets an
    // empty one, frozen like the rest, so the tabs show their empty structure.
    if (patch.projects) Object.assign(patch, {
      workflow: Object.fromEntries(patch.projects.map((p) => [p.id, store.state.workflow[p.id] || emptyWorkflow()])),
      mocks: Object.fromEntries(patch.projects.map((p) => [p.id, store.state.mocks[p.id] || emptyMocks()])),
    });
    // A harness the page has no words for is named by the engine's id for it.
    for (const x of [...(patch.agents || []), ...(patch.subscriptions || [])]) {
      if (x.harness && !HARNESSES[x.harness]) HARNESSES[x.harness] = { name: x.harness, models: [], efforts: [], noEffort: [], runMode: 'ACP' };
    }
    liveGit.observe(patch);
    engineWrite(patch);
    if (patch.conn?.status === 'live') chat.connected();
    // The sidebar opens each repository the first time the engine names it, as the sample does.
    if (patch.repos) for (const r of patch.repos) if (store.state.expanded['repo:' + r.id] === undefined) store.state.expanded['repo:' + r.id] = true;
  });
  render(<App />, el);
  return { store, act };
}
function onRefusedError(e: Event) {
  const error = (e as ErrorEvent).error || (e as PromiseRejectionEvent).reason;
  if (live.on && refusal(error)) { e.preventDefault(); refuse(); }
}

// Takes the website out of the element and returns to the default connection.
export function unmount(el: Element): void {
  server.stop();
  render(null, el);
  act.stopSimulation();
  if (live.on) { chat.reset(); engine.connection().close?.(); removeEventListener('error', onRefusedError); removeEventListener('unhandledrejection', onRefusedError); live.on = false; }
  engine.setConnection(null);
  slots = {};
}
