import { PauseButton, ProjectNotices, teamWord } from './screens/project-notices';
import { reviewRows, stalledSince, teamHold } from './project-run';
import { useServerProgress } from './screens/import-center/progress-server';
import { ReviewMark } from './screens/import-center/plan';
import { activityLabel, projectActivity, type Activity } from './project-activity';
import { pageHost } from './server/address';
import { ChatScope, ChatState } from '@lgtm/api/chats';
import { chatsOffered, promotionAwaitingJoin, useChats } from './server/chats';
import { ChatsPage, chatStatus } from './screens/scoped-chat';
import { VoiceHost } from './screens/lead-voice';
import './screens/create-repository';
import { GlobalChat } from './screens/global-chat';
import { ModelsPage } from './screens/model-defaults';
import { connectionWord } from './live/startup';
import { Workflows } from './screens/workflows';
import { RunView } from './screens/workflows/run';
// The application shell: sidebar, top bar, the project tab row, the lead panel, and routing.
import { render, type ComponentChildren, type ComponentType } from 'preact';
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { FailedRunnerRequestKind } from '@lgtm/api/runners';
import {
  Icon, cx, store, update, useStore, useRoute, useQuery, go, href, ago, useNow, useKey, useMedia, HOUR, isMac, swap, parseRoute,
} from './lib';
import { holdSideSlot, setSideSlot } from './side-slot';
import {
  emptyState, projectOf, repoOf, agentOf, teamOf, teamName, teamsOf, agentsOfTeam, leadOf, answerableRequests, ownerDecisions, isDecision, pendingProposals, agentStatus, projectStatus,
  KIND_LABEL, requestLabel, routeForRequest, routeForAgent, byId, selectHarnessCatalog, MAIN, isMain,
  agentTerminalPlace, stageWord, resultRoute,
} from './data';
import * as act from './actions';
import { Avatar, Menu, DialogHost, Toasts, Resizer, Tabs, Kbd, Empty, NotConnected, PAGE_NAMES, installRowTips, type TabItem } from './ui';
import { ProjectCode } from './dialogs';
import { Home, AllProjects } from './screens/home';
import { Board, SprintPage, AgentPage, ServerTeams, ServerTeamPage } from './screens/project';
import { ChatTab, RealAgentThread } from './screens/chat';
import { QuestionsTab, waitingQuestions } from './screens/questions';
import { ProjectShell, TalkToggle, TalkPick, showLead, showView, EndResultView, leadAsShown } from './screens/mission';
import { homeTab } from './define';
import { GitTab } from './screens/git';
import { ServerFilesTab } from './screens/files';
import { filesOffered, gitOffered } from './server/checkouts';
import { termPlace, ServerTerminalPanel, serverTermPlace, openServerAgentTerminal } from './screens/terminal';
import { terminalsOffered, type Place as TerminalPlace } from './server/terminals';
import { ServerDesignTab } from './screens/mocks';
import { RepoView } from './screens/repo';
import { AgentFilesPage, agentFilesOffered, useRepositoryFileBellEntries } from './agent-files';
import { MachineWorktrees, ProjectCenter, ProjectWidgets, resetFilter } from './screens/center';
import { deliverableDecisions } from './screens/import-center/waits';
import { ImportCenter, ImportSteps, ImportTreeState, importNavigation, importWaits, isImportProject } from './screens/import-center';
import { discoveryStopped } from './screens/import-center/discover';
import { useRefusedSignIns } from './sign-in-notice';
import { MessagesTab, AgentsTab } from './screens/messages';
import { WorkflowSettings, ActionsTab, isFinishedPhase, ServerFinished, ServerStatusNav, ServerOverview, ServerReviews, useReviewBellEntries, useFailedFullRun } from './screens/workflow';
import { actionsOffered } from './server/actions';
import { inDefine, phaseName, projectStage, useStage, useEveryStage, useImportBoards, useWorkspaceTeams, workOffered } from './server/work-records';
import { Machines, Notifications, ServiceSettings, SettingsShell, RealProjectSettings, ServerProjectGeneral, Saved, machineAction } from './screens/service';
import { settingsOffered } from './server/settings';
import { addonsOffered } from './server/addons';
import { workflowsOffered } from './server/workflows';
import { browserAvailable, designPage, PreviewSettings, previewsOffered } from './screens/browser';
import { mapsOffered } from './screens/map';
import { mockupsOffered, useMockups } from './server/mockups';
import { Login, FirstRun, serverFirstRunOpens, serverFirstRunPending } from './screens/auth';
import { Connect } from './screens/connect';
import { Welcome } from './screens/setup';
import { welcomePassed } from './welcome';
import * as server from './server/sync';
import { lostAgents, projectAwaitingJoin, projectWorkers, workerStateWord } from './server/agent-records';
import { RealHarnesses, agentRunsLine } from './harnesses';
import { LiveUsage, useUsageWarnings } from './screens/live-usage';
import { usageOffered } from './server/usage';
import { ServerActions, useProjectRuns, useTestBellEntries, waitingWord } from './screens/tests';
import { testsOffered } from './server/tests';
import type { Agent, Id, Project, Repo, Route, State } from './types';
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
  if (worker.paused) return { state: tx('pause.word'), tone: null };
  return waiting ? { state: tx('permissions.tree.count_requests', { count: waiting }), tone: 'warn' }
    : dialog ? { state: KIND_LABEL.question, tone: 'warn' }
    : { state: waitingWord(worker) ?? workerStateWord(worker), tone: worker.state === 'failed' ? 'error' : null };
}
// The repository agent stands first under its repository. On a server it shows its state, as a worker does.
function RepositoryAgentRow({ s, agent, repoId, current }: { s: State; agent: Agent; repoId: string; current: boolean }) {
  return <TreeRow kind="agent" depth={1} to={'/r/' + repoId + (chatsOffered() ? '/chats' : '')} current={current} icon={<Avatar agent={agent} s={s} size="sm" status={false} />}
    label={tx('app.project_tree.repository_agent')} title={tx('app.project_tree.repository_agent') + ' · ' + agentRunsLine(s, agent)}
    state={waitingWord(agent) ?? workerStateWord(agent)} tone={agent.state === 'failed' ? 'error' : null} />;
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

/** The current candidate has one row for each independent review assignment. */
function ReviewTeam({ s, project, current }: { s: State; project: Project; current: string | null | undefined }) {
  const key = 'reviews:' + project.id; const open = s.expanded[key] ?? false;
  const { reviews } = useServerProgress(s, project);
  if (!reviews?.length) return null;
  return <div>
    <TreeRow kind="team" depth={2} open={open} onToggle={() => act.toggleExpanded(key)} to={resultRoute(project.id)} current={false}
      icon={<Icon name="eye" size={13} class="faint" />} label={tx('reviews.team')} />
    {open && <div class="tree-children" style="--guide:41px">
      {reviewRows(s, project.id, reviews).map(({ assignmentId, number, label, agent, state }) => <TreeRow key={assignmentId} kind="agent review" depth={3}
        to={agent ? routeForAgent(s, agent) : resultRoute(project.id)} current={!!agent && current === agent.id}
        icon={<span class="tree-num num">{number}</span>} label={label} title={[number + ' ' + label, agent?.name].filter(Boolean).join(' · ')}
        state={<ReviewMark state={state} agent={agent} />} tone={state === 'blocked' ? 'warn' : null} />)}
    </div>}
  </div>;
}

function ProjectTree({ s, route, activity }: { s: State; route: Route; activity: ReturnType<typeof projectActivity> }) {
  const [, setLead] = useQuery('lead');
  const panel = agentOf(s, s.ui.panelAgent);
  const path = route.path; const pinned = s.prefs.pinned || [];
  const [everyRepository, setEveryRepository] = useState(false);
  // The filter keeps the projects with open requests.
  const only = s.prefs.onlyNeedingYou;
  const none = s.projects.find((p) => p.withoutRepository && !p.archived);
  const repos = [...s.repos, ...(none ? [repoOf(s, none)] : [])].map((r) => ({ r, projects: s.projects.filter((p) => p.repo === r.id && !p.archived && (!only || ownerDecisions(s, p.id).length)) })).filter((x) => !only || x.projects.length);
  if (!repos.length) return <div class="empty" data-empty style="padding:12px 8px">
    <strong>{tx('app.project_tree.no_open_requests')}</strong>
  </div>;
  const openRepository = route.parts[0] === 'r' ? route.parts[1] : route.parts[0] === 'p' ? projectOf(s, route.parts[1])?.repo : undefined;
  // The projects without a repository stand under one row of their own, which has no page.
  const fewer = sidebarRepositories(s, repos, openRepository, activity.repos);
  const shown = everyRepository ? repos : fewer;
  const more = fewer.length < repos.length && <button type="button" class="tree-row more" aria-expanded={everyRepository} onClick={() => setEveryRepository(!everyRepository)}>
    <span class="twist none" /><Icon name={everyRepository ? 'chevron-up' : 'chevron-down'} size={14} class="faint" />
    <span class="label">{everyRepository ? tx('app.project_tree.fewer_repositories') : tx('app.project_tree.all_repositories', { count: repos.length })}</span>
  </button>;
  return <>{shown.map(({ r, projects }) => {
    const rk = 'repo:' + r.id; const ropen = s.expanded[rk] ?? false;
    const page = r.id ? '/r/' + r.id : '/projects';
    const inChats = ropen && !!r.id && path.startsWith(`/r/${r.id}/chats`) && chatsOffered();
    const rn = ownerDecisions(s).filter((q) => projectOf(s, q.project)?.repo === r.id).length;
    const hasFolders = !!r.folderRecords?.length;
    return <div key={r.id}>
      <TreeRow activity={activity.repos.get(r.id)} kind="repo" depth={0} open={ropen} onToggle={() => act.toggleExpanded(rk)} to={page} current={!!r.id && !inChats && (path === page || path.startsWith(page + '/'))} icon={<Icon name={r.id ? 'folder-git-2' : 'folder'} size={14} class="faint" />} label={r.name} state={!ropen && rn ? rn : null} tone={hasFolders ? 'warn' : null} action={hasFolders && <button type="button" class="icon-btn sm hover-act" aria-label={tx('app.project_tree.new_project_in_name', { name: r.name })} data-tip={tx('app.project_tree.new_project_here')} data-tip-side="left" onClick={() => act.openDialog({ type: 'new-project', repo: r.id })}>
          <Icon name="plus" size={13} />
        </button>} />
      {ropen && <div class="tree-children" style="--guide:13px">
        {r.agent && byId(s.agents, r.agent) && <RepositoryAgentRow s={s} agent={byId(s.agents, r.agent)!} repoId={r.id} current={inChats && !route.parts[3]} />}
        {chatsOffered() && r.agent && <RepositoryChatRows s={s} repoId={r.id} path={path} />}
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
          const mainLink = importing ? { to: home } : leadLink(null);
          const thread = inProject && route.parts[2] === 'conversation';
          const active = thread ? route.parts[3] || lead.id
            : beside && !importing ? (panel?.project === p.id ? panel.id : lead.id) : null;
          const projectSelected = inProject && (!popen || !active) && route.parts[2] !== 'team';
          // On a server the project lead's own team is the lead's row. Each team of a team lead has a row of its own,
          // with its lead and the lead's workers under it, and the project lead's workers stay beside the lead.
          const teams = teamsOf(s, p.id).filter((t) => t.lead !== p.lead);
          const inTeamRow = new Set(teams.map((t) => t.id));
          const stalled = !p.pause && !!p.stall?.work.length;
          return <div key={p.id}>
            <TreeRow activity={activity.projects.get(p.id)} kind={cx('project', p.naming && 'naming')} depth={1} open={popen} onToggle={() => act.toggleExpanded(pk)} {...mainLink} current={projectSelected} label={p.name} icon={null} state={p.pause ? <span class="tree-mark"><Icon name="pause" size={11} />{tx('pause.word')}</span>
              : stalled ? <span class="tree-stall"><span class="tree-mark" role="img" aria-label={tx('stall.word')} title={tx('stall.word')}><Icon name="triangle-alert" size={12} />{!ps.n && tx('stall.word')}</span>
                {!!ps.n && <span class="tree-mark num" title={tx('app.bell.count_open_requests', { count: ps.n })}><Icon name="circle-help" size={12} />{ps.n}</span>}</span>
              : importing ? <ImportTreeState s={s} project={p} /> : ps.n ? ps.n : <span class="faint">{stageWord(p.stage)}</span>} tone={!p.pause && (stalled || (importing ? importWaits(s, p) : ps.n)) ? 'warn' : null} action={<button type="button" class="icon-btn sm hover-act" aria-pressed={pinned.includes(p.id)} aria-label={pinned.includes(p.id) ? tx('app.project_tree.unpin_label', { name: p.name }) : tx('app.project_tree.pin_label', { name: p.name })} data-tip={pinned.includes(p.id) ? tx('app.project_tree.unpin') : tx('app.project_tree.pin')} data-tip-side="left" onClick={() => act.togglePin(p.id)}>
                <Icon name={pinned.includes(p.id) ? 'pin-off' : 'pin'} size={13} />
              </button>} />
            {popen && <div class="tree-children" style="--guide:27px">
              <TreeRow kind="agent" depth={2} {...(importing ? { to: `/p/${p.id}/conversation/${lead.id}` } : mainLink)} current={active === lead.id} icon={<Avatar agent={lead} s={s} size="sm" />} label={leadLabel} title={leadLabel + ' · ' + agentRunsLine(s, lead)} state={lead.paused ? tx('pause.word') : p.pause ? null : ls.tone ? ls.word.replace('Waiting on ', '') : null} tone={p.pause ? null : ls.tone} />
              {projectWorkers(s, p).filter((worker) => !inTeamRow.has(worker.team ?? '') && !worker.reviewTeamId).map((worker) => <ServerWorkerRow key={worker.id} s={s} worker={worker} depth={2}
                current={inProject && route.parts[2] === 'conversation' && route.parts[3] === worker.id} />)}
              {teams.map((t) => {
                const owner = t.lead ? agentOf(s, t.lead) : agentsOfTeam(s, t.id).find((a) => a.role === 'team-lead');
                const link = owner?.role === 'team-lead' && owner.project === p.id ? leadLink(owner.id) : undefined;
                const hold = teamHold(s, p, t); const word = teamWord(s, p, t); const tk = 'team:' + t.id; const topen = s.expanded[tk] ?? false; const tn = answerableRequests(s, { team: t.id }).length;
                return <div key={t.id}>
                  <TreeRow activity={activity.teams.get(t.id)} kind="team" depth={2} open={topen} onToggle={() => act.toggleExpanded(tk)} {...(link || { to: `/p/${p.id}/team/${t.id}` })} current={link ? !topen && active === owner?.id : inProject && route.parts[2] === 'team' && route.parts[3] === t.id} icon={<Icon name="users" size={13} class="faint" />} label={teamName(t)} title={hold?.until && word === tx('team_run.on_hold') ? teamName(t) + ' · ' + word + ' ' + tx('team_run.until', { work: hold.until }) : undefined}
                    state={!topen && tn ? tn : t.finished ? <span class="tree-mark"><Icon name="check" size={11} class="success-text" />{word}</span> : word} tone={!topen && tn ? 'warn' : null} />
                  {topen && <div class="tree-children" style="--guide:41px">
                    {agentsOfTeam(s, t.id).filter((a) => !a.reviewTeamId).map((a) => {
                    const agentLink = a.role === 'team-lead' ? leadLink(a.id) : undefined;
                    return <ServerWorkerRow link={agentLink} key={a.id} s={s} worker={a as ReturnType<typeof projectWorkers>[number]} depth={3}
                      current={active === a.id} />;
                  })}
                  </div>}
                </div>;
              })}
              {importing && s.agents.some(a => a.project === p.id && a.reviewTeamId) && <ReviewTeam s={s} project={p} current={active} />}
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
const serverTerminals = (s: State): boolean => terminalsOffered();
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
  if (!s.server.synced || s.session.status !== 'in') return;
  if (!terminalsOffered()) { toggleUnavailable(); return; }
  if (serverTerminalHere(s, route).fixed || terminalShown(s, route)) act.setPref('termOpen', !s.prefs.termOpen);
  else act.openDialog({ type: 'server-terminal-where' });
  return;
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
  // A Go server that offers the Usage service has the live Usage page.
  const usageLinked = (usageOffered());
  // The terminal sits with Home and the search, above the repositories.
  const terminalItem = (serverTerminals(s)) && <button type="button" class="nav-item" aria-pressed={terminalOpen} onClick={onTerminal}>
    <Icon name="square-terminal" size={15} />
    <span class="truncate">{tx('app.sidebar.terminal')}</span>
    <kbd style="margin-left:auto">{tx('app.shortcut.show_terminal')}</kbd>
  </button>;
  const rail = (to: string, icon: string, label: string, pip?: boolean) => <a class="icon-btn" href={href(to)} aria-label={label} data-tip={label} data-tip-side="right" aria-current={is(to) ? 'page' : undefined}>
    <Icon name={icon} size={16} />
    {pip && <i class="pip" />}
  </a>;
  // The folded sidebar keeps the pinned projects, and the open project when it is not pinned.
  const pins = (s.prefs.pinned || []).map((id) => s.projects.find((p) => p.id === id)).filter((p): p is Project => !!p && !p.archived);
  const here = route.parts[0] === 'p' ? s.projects.find((p) => p.id === route.parts[1]) : null;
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
      {rail('/machines', 'server', tx('app.sidebar.machines'))}
      {usageLinked && rail('/usage', 'gauge', tx('app.sidebar.usage'))}
      <a class="icon-btn" href={href('/settings')} aria-label={tx('app.sidebar.settings')} data-tip={tx('app.sidebar.settings')} data-tip-side="right" aria-current={inSettings ? 'page' : undefined}><Icon name="settings" size={16} />{failedNotes > 0 && <i class="pip" />}</a>
      {(serverTerminals(s)) && <button type="button" class="icon-btn" aria-label={tx('app.sidebar.terminal')} data-tip={tx('app.sidebar.terminal')} data-tip-side="right" aria-pressed={terminalOpen} onClick={onTerminal}><Icon name="square-terminal" size={16} /></button>}
    </div>
    <div class="side-top">
      {nav('/home', 'house', tx('app.sidebar.home'), n > 0 && <span class="count warn">{n}</span>)}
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
        <Menu class="icon-btn sm" label={tx('app.sidebar.add_a_repository')} tip={tx('app.sidebar.add_a_repository')}
          trigger={<Icon name="plus" size={14} />} width={270} items={[
            { icon: 'plus', label: tx('creation.title'), onSelect: () => act.openDialog({ type: 'create-repository' }) },
            { icon: 'folder-git-2', label: tx('creation.import'), onSelect: () => act.openDialog({ type: 'add-repository' }) },
          ]} />
      </div>
      <nav aria-label={tx('app.sidebar.repositories')}><ProjectTree s={s} route={route} activity={activity} /></nav>
    </div>
    <div class="side-foot">
      {nav('/machines', 'server', tx('app.sidebar.machines'), <span class="state faint" style="margin-left:auto;font-size:var(--text-xs)">
        {tx('app.sidebar.online_of_machines_online', { online: s.machines.filter((m) => m.status === 'online').length, machines: s.machines.length })}
      </span>)}
      {addonsOffered() && <a class="nav-item" href={href('/settings?section=addons')} aria-current={route.parts[0] === 'settings' && route.query.get('section') === 'addons' ? 'page' : undefined}>
        <Icon name="package" size={15} /><span class="truncate">{tx('addons.page.title')}</span>
      </a>}
      {usageLinked && nav('/usage', 'gauge', tx('app.sidebar.usage'))}
      {workflowsOffered() && nav('/workflows', 'workflow', tx('workflows.list.title'))}
      <Slot name="sidebar.account" s={s} route={route} />
      <div class="row" style="height:var(--row);padding:0 2px 0 8px;margin-top:4px;gap:8px">
        {/* One person uses this website, so it names no one. The foot says which server it talks to. */}
        <Icon name="server" size={15} class="faint" />
        <span class={cx('mono grow side-server', route.parts[0] !== 'workflows' && 'truncate')} title={tx('app.sidebar.connected_to_host', { host: s.server.label || pageHost() })}>{s.server.label || pageHost()}</span>
        {/* Settings holds the machines, the harnesses, the notifications and the workflows. */}
        <a class="icon-btn" href={href('/settings')} aria-label={tx('app.sidebar.settings')} data-tip={tx('app.sidebar.settings')} data-tip-side="top" aria-current={inSettings ? 'page' : undefined}>
          <Icon name="settings" size={15} />
          {failedNotes > 0 && <i class="pip" />}
        </a>
        <button type="button" class="icon-btn" aria-label={tx('app.sidebar.log_out')} data-tip={tx('app.sidebar.log_out')} data-tip-side="left" onClick={act.signOut}>
          <Icon name="log-out" size={15} />
        </button>
      </div>
    </div>
    {folded
      ? <>
        {!peek && <div class="peek-hot not-phone" onPointerEnter={() => later(() => setPeek(true), PEEK_DWELL)} onPointerLeave={() => clearTimeout(wait.current)} />}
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
  // Agents that a restart of the runner ended, one entry for each project, above the failed requests.
  const lost = lostAgents(s, now).map(({ projectId, projectName, machineName, count, lostAt, repoId }) => {
    const age = ago(lostAt, now);
    return {
      id: `lost:${projectId}`,
      label: tx('app.bell.count_agents_of_project_ended', { count, project: projectName }),
      hint: age === 'now'
        ? tx('app.bell.the_runner_on_machine_restarted_just_now', { machine: machineName })
        : tx('app.bell.the_runner_on_machine_restarted_ago', { machine: machineName, ago: age }),
      onSelect: () => (repoId ? go('/r/' + repoId) : openLeadColumn(store.state, projectId)),
    };
  });
  const failed = s.machines.flatMap((m) => (m.failedRequests ?? []).map(({ id, kind, failedAt }) => {
    const scan = kind === FailedRunnerRequestKind.SCAN_HARNESSES;
    const age = ago(failedAt, now);
    return {
      id: `failed:${JSON.stringify([m.id, id])}`,
      label: scan ? tx('app.bell.scan_harnesses_on_name_again', { name: m.name }) : tx('app.bell.restart_name_again', { name: m.name }),
      hint: age === 'now' ? tx('app.bell.did_not_finish_just_now') : tx('app.bell.did_not_finish_age_ago', { age }),
      onSelect: () => {
        const current = store.state.machines.find((machine) => machine.id === m.id);
        if (!current?.failedRequests?.some((request) => request.id === id && request.kind === kind)) return;
        const retry = scan ? server.scanRunnerHarnesses : server.reconnectRunner;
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
  // One entry for each sign-in that the provider refused. It opens the sign-in in Harnesses and goes when it works again.
  const signIns = useRefusedSignIns(s);
  // One entry for each agent whose program waits at a dialog in its terminal, beside the open requests, longest wait
  // first. It opens the agent's terminal in the place that shows it. An agent with an open request shows by the request
  // (issue 1931). The requests keep their cap and Home lists the rest; every dialog stays selectable here, because Home
  // has no row for it.
  const requestWaits = open.map((r) => ({ at: r.createdAt, entry: { id: `open:${r.id}`, label: <><span class={cx('kind', r.kind)} style="margin-right:6px">{KIND_LABEL[r.kind]}</span>{requestLabel(r)}</>, sub: isDecision(r) ? projectOf(s, r.project)?.name : <span class={now - r.createdAt >= HOUR ? 'warn-text' : ''}>{ago(r.createdAt, now)}</span>, onSelect: () => go(routeForRequest(s, r)) } }))
    .sort((x, y) => x.at - y.at);
  const dialogWaits = s.agents.filter((a) => a.dialog !== undefined && a.state !== 'stopped' && a.state !== 'failed' && !open.some((r) => !isDecision(r) && r.agent === a.id)).map((a) => {
    const at = a.dialogSince ?? now;
    const place: TerminalPlace = agentTerminalPlace(s, a);
    return { at, entry: { id: `dialog:${a.id}`, label: <><span class="kind question" style="margin-right:6px">{KIND_LABEL.question}</span>{a.name}: {a.dialog!.split('\n').map((line) => line.trim()).filter(Boolean).join(' · ')}</>,
      sub: <span class={now - at >= HOUR ? 'warn-text' : ''}>{ago(at, now)}</span>, onSelect: () => { go(routeForAgent(s, a)); openServerAgentTerminal(place, a.id); } } };
  });
  const waits = [...requestWaits, ...dialogWaits].sort((x, y) => x.at - y.at).map((w) => w.entry);
  const shownWaits = [...requestWaits.slice(0, 6), ...dialogWaits].sort((x, y) => x.at - y.at).map((w) => w.entry);
  // One entry for each project with stalled work, however many pieces it has.
  const stalls = s.projects.flatMap((p) => p.archived || p.pause || !p.stall?.work.length ? []
    : [{ id: 'stall:' + p.id, label: tx('stall.bell', { count: p.stall.work.length, project: p.name }), hint: ago(stalledSince(p.stall.work), now), onSelect: () => go('/p/' + p.id) }]);
  const count = stalls.length + lost.length + waits.length + failed.length + usage.length + reviews.entries.length + testBell.entries.length + repositoryFiles.length + signIns.length;
  const openLabel = waits.length ? tx('app.bell.count_open_requests', { count: waits.length }) : tx('app.bell.no_open_requests');
  const label = [
    stalls.length && tx('stall.bell_count', { count: stalls.length }),
    lost.length && tx('app.bell.agents_lost_in_count_projects', { count: lost.length }),
    failed.length && tx('app.bell.count_errored_requests', { count: failed.length }),
    usage.length && tx('usage.live.bell_accounts_near_limit', { count: usage.length }),
    reviews.stuck && tx('board.reviews.bell.stuck_count', { count: reviews.stuck }),
    reviews.rounds && tx('board.reviews.bell.rounds_count', { count: reviews.rounds }),
    testBell.proposals && tx('tests.bell.proposals_count', { count: testBell.proposals }),
    testBell.failed && tx('tests.bell.failed_count', { count: testBell.failed }),
    repositoryFiles.length && tx('agent_files.bell.count', { count: repositoryFiles.length }),
    signIns.length && tx('signins.bell.count', { count: signIns.length }),
    openLabel,
  ].filter(Boolean).join(', ');
  return <Menu class="icon-btn bell" label={count > 0 ? count + ' · ' + label : label} align="end" width={360}
    trigger={<><Icon name="bell" size={16} />{count > 0 && <span class={cx('count', lost.length || failed.length || signIns.length ? 'error' : 'warn')}>{count}</span>}</>}
    items={[
      ...lost,
      ...stalls,
      ...signIns.map(({ id, label, hint, onSelect }) => ({ id, label, hint, onSelect })),
      ...failed,
      ...usage,
      ...reviews.entries,
      ...testBell.entries,
      ...repositoryFiles,
      { id: 'open-requests', heading: waits.length ? tx('app.bell.open_requests_longest_wait_first') : tx('app.bell.no_open_requests') },
      ...shownWaits,
      { sep: true },
      { id: 'home', label: requestWaits.length > 6 ? tx('app.bell.view_all_request_waits', { request_waits: requestWaits.length }) : tx('app.bell.open_home'), icon: 'house', onSelect: () => go('/home') },
    ]} />;
}
function Live({ s }: { s: State }) {
  const now = useNow(5000); const c = s.conn;
  const word = connectionWord(c);
  const host = s.machines.find((m) => m.role === 'master');
  const serviceOn = host?.name;
  const connected = serviceOn ? tx('app.live.connected_to_the_service_on_service', { service_on: serviceOn }) : tx('app.live.connected_to_the_service');
  const lastHeard = c.lastHeard ? tx('app.live.last_heard_from_the_service_ago', { ago: ago(c.lastHeard, now) }) : tx('app.live.the_service_has_not_answered_yet');
  return <Menu class={cx('live', c.status)} align="end" width={280} label={tx('app.live.connection_word', { word })} trigger={<>
      <i class={cx('dot', c.status === 'live' ? 'working' : c.status === 'reconnecting' ? 'waiting' : 'failed')} />
      <span class="not-phone">{word}</span>
    </>} header={<div style="padding:8px 8px 6px;line-height:1.5">
      <b>{word}</b>
      <div class="muted" style="font-size:var(--text-sm)">
        {c.notice || (c.status === 'live' ? connected : lastHeard + (''))}
      </div>
    </div>} items={[
      ...(c.status === 'live' ? [{ label: tx('app.live.service_settings'), icon: 'settings', onSelect: () => go('/settings') }] : []),
      ...(server.canReconnect() ? [{ label: tx('app.live.reconnect_now'), icon: 'refresh-cw', onSelect: () => { void server.reconnectNow(); } }]
        : []),
    ]} />;
}
function TopBar({ s, route, project, onMenu }: { s: State; route: Route; project: Project | null; onMenu: () => void }) {
  const crumbs: { to?: string; label: ComponentChildren; cls?: string }[] = [];
  if (project) {
    const r = repoOf(s, project);
    crumbs.push({ ...(project.removedRepositoryName || !r.id ? {} : { to: '/r/' + r.id }), label: r.name, cls: 'repo' },
      { to: `/p/${project.id}/${homeTab(s, project)}`, label: project.name });
    if (route.parts[2] === 'team') { const t = teamOf(s, route.parts[3]!); if (t) crumbs.push({ to: route.path, label: teamName(t) }); }
    if (route.parts[2] === 'conversation' && route.parts[3]) { const a = agentOf(s, route.parts[3]); if (a) { const t = a.team ? byId(s.teams, a.team) : undefined; if (t) crumbs.push({ to: `/p/${project.id}/team/${t.id}`, label: teamName(t) }); crumbs.push({ to: route.path, label: <><Avatar agent={a} s={s} size="sm" status={false} />{a.name}</>, cls: 'agent' }); } }
    if (route.parts[2] === 'sprint') { const sp = byId(s.sprints, route.parts[3]); const k = route.parts[5] ? byId(s.tasks, route.parts[5]) : undefined;
      if (sp) crumbs.push({ to: k ? `/p/${project.id}/sprint/${sp.id}/tasks` : route.path, label: sp.label }); if (sp && k) crumbs.push({ to: route.path, label: k.label }); }
    if (route.parts[2] === 'task') { const t = byId(s.tasks, route.parts[3]); if (t) crumbs.push({ to: route.path, label: t.label }); }
  } else if (route.parts[0] === 'r') { const r = byId(s.repos, route.parts[1]); crumbs.push({ to: '/r/' + route.parts[1], label: r?.name || tx('app.top_bar.repository'), cls: 'repo' }); }
  else if (route.parts[0] === 'workflows' && route.parts[1]) { crumbs.push({ to: '/settings', label: tx('app.top_bar.settings') }, { to: '/workflows', label: tx('workflows.list.title') }, { label: route.parts[3] ?? '' }); }
  else { if (['machines', 'subscriptions', 'harnesses', 'notifications', 'workflows', 'settings'].includes(route.parts[0]!)) crumbs.push({ to: '/settings', label: tx('app.top_bar.settings') });
    crumbs.push({ to: route.path, label: ({ home: tx('app.top_bar.home'), projects: tx('app.top_bar.all_projects'), machines: tx('app.top_bar.machines'), subscriptions: tx('app.top_bar.harnesses'), harnesses: tx('app.top_bar.harnesses'), usage: tx('app.top_bar.usage'), notifications: tx('app.top_bar.notifications'), settings: tx('app.top_bar.service'), workflows: tx('app.top_bar.workflows') } as Record<string, string>)[route.parts[0]!] || tx('app.top_bar.home') }); }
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
    {project && !isMain(project) && <PauseButton s={s} project={project} />}
    <Bell s={s} />
    <Slot name="topbar.connection" s={s} route={route} fallback={<Live s={s} />} />
  </header>;
}

// ---- the project workspace ------------------------------------------------------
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
function RealProjectShell({ s, lead, column, label, route, home, tabrow, notice, flush, list = false, children }: {
  s: State; lead?: Agent | undefined; column?: ComponentChildren; label?: string; route: Route; home: boolean; tabrow: ComponentChildren; notice?: ComponentChildren; flush: boolean;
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
    (designPage(route) === 'browser' || (!route.parts[3] && !mockupsOffered() && !previewsOffered() && !mapsOffered()));
  const side = !narrow || pane === 'doc' || browser;
  // Keep the drawing in memory when switching between the editor and chat.
  const keepDesign = route.parts[2] === 'design' && mockupsOffered();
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
    {notice}
    <div ref={cols} class={cx('mc-cols', !both && 'solo')} style={resizable && s.prefs.talkWidth ? { '--talk-w': s.prefs.talkWidth + 'px' } : undefined}>
      {talk && <section ref={talkEl} class="mc-talk" aria-label={viewSide ? viewSide.label : label ?? lead?.name}>
        {viewSide ? <div key={viewSide.id} class="mc-side-slot" ref={setSideSlot} />
          : column ?? (scope && lead && <RealAgentThread key={lead.id} s={s} agent={lead} scope={scope} />)}
        {resizable && <Resizer side="right" label={tx('mission.project_shell.resize_the_conversation')} tip={false}
          value={widths.talk} min={320} max={Math.max(320, widths.all - 360)} reset={null} onChange={(v) => act.setPref('talkWidth', v)} />}
      </section>}
      {(side || keepDesign) && <div class={cx('mc-pane', !list && 'no-list')} hidden={!side} style={!side ? { display: 'none' } : list && s.prefs.listWidth ? { '--list-w': s.prefs.listWidth + 'px' } : undefined}>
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
    ...(settingsOffered() ? [['models', tx('model_defaults.models_page.models'), '/models'] as [string, string, string]] : []),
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
// The lead starts beside progress, and beside a discovery that its end stopped, because its reason and Resume are
// there. A manual toggle belongs to this step and never changes the conversation preference shared by ordinary projects.
function ImportWorkspace({ s, project, path, tabs, navigation, children }: {
  s: State; project: Project; path: string; tabs: TabItem[]; navigation: ReturnType<typeof importNavigation>; children: ComponentChildren;
}) {
  const beside = useMedia('(min-width: 1101px)');
  const stopped = beside && !navigation.settled && discoveryStopped(s, project);
  // On a narrow screen the conversation replaces the progress pane. Leave
  // progress visible unless a person opens the conversation or a request.
  const [manual, setTalk] = useState<boolean>();
  const talk = manual ?? (beside && (navigation.shown === 'import' || stopped));
  useEffect(() => { if (stopped) setTalk(true); }, [stopped]);
  const [requested, setRequested] = useQuery('req');
  useEffect(() => {
    if (!requested || navigation.shown !== 'import') return;
    setTalk(true);
    // Connected threads already focus the request named in the address.
    return;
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
    } notice={<ProjectNotices s={s} project={project} />}>{children}</ProjectShell>
  </div></div>;
}

function ProjectView({ s, route, project }: { s: State; route: Route; project: Project }) {
  // Closing the filter of the command center lasts until the owner leaves the project.
  useEffect(() => () => resetFilter(), [project.id]);
  const importing = isImportProject(project);
  const home = homeTab(s, project);
  const tab = route.parts[2] || home; const lead = leadOf(s, project);
  // A project of the real workspace keeps every address it is given. Its views show only what the server sends.
  const real = true;
  const deliverables = importing && tab === 'deliverables' && !route.parts[3];
  const realPage = (tab !== 'chats' || chatsOffered()) ? realView(tab, route.parts.slice(3), project) : null;
  // Past Define, a project opens in the command center and shows its end result under Status.
  useStage(s, project.id);
  // The project's test runs stay open while it is shown, so its idle agents can show "Waiting for tests".
  useProjectRuns(project, real);
  // The project's action runs stay open while it is shown, so the Actions tab can carry the failed-full-run mark.
  const realFullRunFailed = useFailedFullRun(project, real);
  // An import shows Design once it has recorded a screen.
  const drawn = !!useMockups({ projectId: project.id }, importing && mockupsOffered()).value?.screens.length;
  const realDefined = !inDefine(project.id);
  const realStage = projectStage(project.id);
  const p3 = route.parts[3]; const q = route.query.toString();
  const finishedPage = tab === 'status' && p3 === 'result' && isFinishedPhase(realStage?.phaseId);
  const chatAgent = tab === 'conversation' ? byId(s.agents, p3 || lead.id) : null;
  const chatName = chatAgent?.project === project.id ? chatAgent.name : undefined;
  // An address without a view opens the page for the project's stage.
  // The requirements of an import stand in its Deliverables, so their earlier address moves there.
  const moved = !route.parts[2] && home ? home + (q ? '?' + q : '')
    : importing && tab === 'end-result' ? 'deliverables' + (q ? '?' + q : '') : null;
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
    if (!realPage) return tx('app.project_view.not_found');
    if (tab === 'center' && importing) return tx('import_center.tab');
    if (tab === 'sprint') return (route.parts[5] && byId(s.tasks, route.parts[5])?.label) || byId(s.sprints, p3)?.label || tx('app.project_page_titles.sprint');
    if (tab === 'task') return byId(s.tasks, p3)?.label || tx('app.project_page_titles.task');
    if (tab === 'team') { const tm = teamOf(s, p3!); return tm ? teamName(tm) : tx('app.project_page_titles.team'); }
    if (tab === 'chats') return tx('chats.tab');
    if (tab === 'conversation') return chatName || tx(importing ? 'import_center.lead' : 'app.project_view.project_lead');
    if (tab === 'agents') return tx('app.project_page_titles.agents');
    if (tab === 'status') return finishedPage ? tx('workflow.finished.title') : p3 === 'review' ? tx('app.project_page_titles.reviews') : tx('app.project_page_titles.status');
    if (tab === 'settings') return ({ agents: tx('app.project_view.page_name.agents'), workflow: tx('app.project_view.page_name.workflow'), previews: tx('app.project_view.page_name.previews') } as Record<string, string>)[p3 || ''] || tx('app.project_page_titles.settings');
    if (tab === 'design') return ({ architecture: tx('app.project_view.page_name.architecture'), browser: tx('app.project_view.page_name.browser'), previews: tx('browser.preview_settings.previews'), file: tx('design.openpencil') } as Record<string, string>)[designPage(route) || ''] || tx('app.project_page_titles.design');
    return ({ center: tx('app.project_view.page_name.center'), board: tx('app.project_view.page_name.board'), 'end-result': tx('app.project_view.page_name.end_result'), questions: tx('app.project_view.page_name.questions'), actions: tx('app.project_view.page_name.actions'), 'message-board': tx('app.project_view.page_name.message_board'), files: tx('app.project_view.page_name.files'), git: tx('app.project_view.page_name.git') } as Record<string, string>)[tab] || tx('app.project_view.not_found');
  };
  useEffect(() => { document.title = tx('app.document_title.project', { page: pageName(), project: project.name }); return () => { document.title = tx('app.document_title.default'); }; }, [route.path, project.name, chatName, finishedPage]);
  const narrow = useMedia('(max-width: 1180px)');
  // An address that is moving shows nothing for the one frame before it moves.
  if (moved) return null;
  // An address without a view waits for the project's stage.
  if (!tab) return <div class="page" data-main aria-busy="true" />;
  const other = s.ui.panelAgent && agentOf(s, s.ui.panelAgent);
  const side = other && other.project === project.id && other.id !== chatAgent?.id ? other : null;
  const tabs: TabItem[] = importing ? [
    { id: 'center', label: tx('import_center.tab'), icon: 'layers' },
    { id: 'deliverables', label: tx('workflow.result.deliverables'), count: deliverableDecisions(s, project), tone: 'warn' },
    { id: 'board', label: tx('app.project_navigation.board') },
    ...(drawn ? [{ id: 'design', label: tx('app.project_navigation.design') }] : []),
    { id: 'design/architecture', label: tx('import_center.map') },
    { id: 'questions', label: tx('app.project_navigation.questions'), count: waitingQuestions(s, project.id).length, tone: 'warn' },
    { id: 'files', label: tx('app.project_navigation.files') },
    { id: 'git', label: tx('app.project_navigation.git') },
    { id: 'settings', label: tx('app.project_navigation.settings') },
  ] : [
    { id: 'center', label: tx('app.project_view.page_name.center'), icon: 'layout-dashboard', short: true },
    chatsOffered() && { id: 'chats', label: tx('chats.tab') },
    { id: 'board', label: tx('app.project_navigation.board') },
    (pendingProposals(s, project).length || homeTab(s, project) === 'end-result') && { id: 'end-result', count: pendingProposals(s, project).length, tone: 'warn', label: tx('app.project_navigation.end_result') },
    // The mock has a view for the questions of a project. The live website does not have it yet.
    { id: 'questions', label: tx('app.project_navigation.questions'), count: waitingQuestions(s, project.id).length, tone: 'warn' },
    // The view says where the project is, so its tab carries the stage. The address keeps its old name.
    { id: 'status', label: <>{tx('app.project_navigation.status')}<span class="tab-word">{realStage ? phaseName(project.id, realStage.phaseId) : stageWord(project.stage)}</span></> },
    // The server's Message board has its own tab. In the mock it is a page of Status.
    { id: 'message-board', label: tx('app.project_navigation.messages') },
    // Actions says in a word when the last full run failed. Its old address was a tab of Status.
    { id: 'actions', label: (realFullRunFailed) ? <>{tx('app.project_navigation.actions')}<i class="dot failed" role="img" aria-label={tx('action_runs.tab_mark')} data-tip={tx('action_runs.tab_mark')} /></> : tx('app.project_navigation.actions') },
    { id: 'design', label: tx('app.project_navigation.design') },
    // The mock has no Chat tab: the conversation keeps to the left of every view.
    // In the mock the message board is a tab of Status, and the terminal is a panel under the view.
    (workOffered()) && { id: 'agents', label: tx('app.project_navigation.agents') },
    { id: 'files', label: tx('app.project_navigation.files') },
    { id: 'git', label: tx('app.project_navigation.git') },
    { id: 'settings', label: tx('app.project_navigation.settings') },
  ].filter(Boolean);
  // An address that names an agent the project does not have says so.
  const lost = tab === 'conversation' && !!p3 && (!chatAgent || chatAgent.project !== project.id);
  // Another agent's page stands beside its conversation.
  const viewed = tab === 'conversation' && chatAgent && chatAgent.project === project.id && chatAgent.id !== lead.id ? chatAgent : null;
  const serverAgentDetails = (workOffered() || filesOffered() && gitOffered()) ? viewed : null;
  // On a server that answers terminals, the panel holds the project's terminals.
  // Changing the editor's ancestors would reload the iframe and discard unsaved work.
  const hasTerminals = terminalsOffered();
  const serverTerm = hasTerminals && !!s.prefs.termOpen;
  const withServerTerm = (view: ComponentChildren, fill: boolean) => hasTerminals && (serverTerm || tab === 'design') ? <div class="with-term">
    <div class={cx('wt-view', fill && 'fill')}>{view}</div>
    {serverTerm && <ServerTerminalPanel s={s} place={{ projectId: project.id }} />}
  </div> : view;
  const current = deliverables ? 'deliverables' : importing && tab === 'design' && p3 === 'architecture' ? 'design/architecture'
    : (realPage && REAL_TABS.includes(tab) ? (tab === 'end-result' && realDefined ? 'status' : tab) : realPage && tab === 'sprint' ? 'board' : realPage && tab === 'team' ? 'status' : null);
  const wizard = current === 'center' && tab === 'center' && importing ? importNavigation(s, project, p3) : null;
  const leadChat = importing && tab === 'conversation' && !viewed && !lost && (!!realPage);
  if (leadChat || realPage && (tab === 'chats' || tab === 'conversation' && !serverAgentDetails)) return <div class="workspace">
    <div class="view">
      <nav class="tabrow" aria-label={tx('app.project_view.project_views')} onClick={(e) => { if ((e.target as Element).closest('.tab')) showView(); }}>
        {importing && <a class="btn sm ghost tab-start" href={href(`/p/${project.id}/conversation`)} aria-current={leadChat ? 'page' : undefined}>
          <Icon name="message-square" size={14} />{tx('import_center.lead')}
        </a>}
        <Tabs tabs={tabs} current={tab === 'chats' ? tab : null} base={`/p/${project.id}/`} />
      </nav>
      <ProjectNotices s={s} project={project} />
      <div class="view-body" style="overflow:hidden;display:flex;flex-direction:column">
        {withServerTerm(tab === 'chats'
          ? <ChatsPage key={project.id} s={s} lead={lead} parent={{ scope: ChatScope.PROJECT, projectId: project.id }} project={project} route={route} />
          : <ChatTab s={s} project={project} agentId={p3 || lead.id} route={route} />, true)}
      </div>
    </div>
  </div>;
  const serverDesign = !!realPage && tab === 'design' && (mockupsOffered() || browserAvailable() || mapsOffered());
  let body: ComponentChildren;
  if (deliverables) body = <EndResultView s={s} project={project} />;
  else if (wizard) body = <ImportCenter s={s} project={project} navigation={wizard} />;
  else body = realPage && finishedPage ? <div class="wf" data-main>
      <ServerStatusNav project={project} current="finished" />
      <ServerFinished key={project.id} s={s} p={project} />
    </div>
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
      <RunView project={project} />
      {projectStage(project.id) && <ServerOverview s={s} p={project} />}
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
  const serverCode = !!realPage && (tab === 'files' && filesOffered() || tab === 'git' && gitOffered());
  const flush = deliverables || !!realPage && ['end-result', 'questions', 'board', 'sprint', 'message-board'].includes(tab) || serverCode || serverDesign;
  // With the terminal open, the view keeps the upper part and the terminal takes the lower part.
  const fill = !viewed && (!!wizard || flush || tab === 'conversation');
  body = withServerTerm(body, fill);
  if (wizard) return <ImportWorkspace key={project.id + '/' + wizard.shown} s={s} project={project} path={route.path} tabs={tabs} navigation={wizard}>{body}</ImportWorkspace>;
  {
    const home = current === 'end-result' && homeTab(s, project) === 'end-result';
    // A team lead chosen in the switch takes the project lead's place in the conversation's column.
    const talkTo = serverAgentDetails || (side && side.role === 'team-lead' ? side : lead);
    const column = serverAgentDetails && <ChatTab s={s} project={project} agentId={serverAgentDetails.id} route={route} />;
    return <div class="workspace"><div class="view">
      <RealProjectShell s={s} notice={<ProjectNotices s={s} project={project} />} lead={talkTo} column={column} route={route} home={home} flush={fill || serverTerm} list={!!realPage && (tab === 'message-board' || tab === 'questions') || serverCode} tabrow={<nav class="tabrow"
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
  // Another agent's thread takes the lead's place in the conversation's column, from its address or from "Open thread".
  // Git, Files, the message board and Questions have a list of their own. It sits on the far right, and it can be hidden.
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
  const [drawer, setDrawer] = useState(false); const [peek, setPeek] = useState(false);
  const mobile = useMedia('(max-width: 860px)');
  // Keep the desktop preference, and close the drawer when a dialog opens or the window grows.
  useLayoutEffect(() => { if (!mobile || s.dialog) setDrawer(false); }, [mobile, s.dialog]);
  const [repositoryTerminal, setRepositoryTerminal] = useState(false);
  const repositoryReady = s.server.status === 'ready' && s.session.status === 'in' && s.server.synced;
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
    if (e.ctrlKey && e.code === 'Backquote') { e.preventDefault(); onTerminal(); }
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
    if (route.parts[0] === 'p' || route.parts[0] === 'r') return;
    const name = top === 'projects' ? tx('app.sidebar.all_projects') : top === 'agent-files' ? tx('agent_files.title') : top === 'r' ? undefined : PAGE_NAMES[top === 'subscriptions' ? 'harnesses' : top];
    document.title = name ? tx('app.document_title.page', { page: name }) : tx('app.document_title.default');
  }, [route.parts[0]]);
  // A server with no repository opens its first run after the sign-in, until the run is finished or skipped.
  useEffect(() => { if (s.session.status === 'in' && s.server.synced && top !== 'setup' && top !== 'harnesses' && serverFirstRunOpens(s)) go('/setup'); });
  // Every screen that reads a team names it, so a server's teams stay open for every project.
  useWorkspaceTeams(s);
  useEveryStage(s);
  useImportBoards(s);
  // A signed-in page reads the server's records before it shows a screen that needs them.
  useEffect(() => { if (s.server.status === 'ready' && s.session.status === 'in' && !s.server.synced) server.ensureReading(); }, [s.server.status, s.session.status, s.server.synced]);
  // The website has no server until one answers at an address. Before the first address, the welcome asks how Studio runs.
  if (s.server.status === 'ask' && !welcomePassed()) return <><Welcome s={s} /><Toasts s={s} /></>;
  if (s.server.status !== 'ready') return <><Connect s={s} /><Toasts s={s} /></>;
  if (s.session.status === 'in' && !s.server.synced && s.conn.watchError) return <main class="auth">
    <div class="auth-card" role="status">
      <Empty icon="wifi-off" title={tx('app.app.records_did_not_arrive')}>{s.conn.watchError}</Empty>
    </div>
  </main>;
  // The live website asks the engine whether this browser is signed in before it shows anything.
  if (s.session.status === 'checking' || (s.session.status === 'in' && !s.server.synced)) return <main class="auth" aria-busy="true">
    <div role="status"><Empty title={tx('app.app.loading')} /></div>
  </main>;
  if (top === 'login' || (s.session.status !== 'in')) return <><Login s={s} /><Toasts s={s} /></>;
  if (top === 'setup' && serverFirstRunPending()) return <><FirstRun s={s} /><DialogHost s={s} /><Toasts s={s} /></>;
  const project = top === 'p' ? projectOf(s, route.parts[1]) : null;
  let content: ComponentChildren;
  if (top === 'setup' && serverFirstRunPending() === false && settingsOffered()) {
    queueMicrotask(() => {
      // Finishing setup may already have opened the new project before the route hook sees the hash change.
      if (parseRoute().parts[0] === 'setup') swap('/home');
    });
    content = null;
  }
  else if (top === 'setup' && serverFirstRunPending() === undefined) content = <div class="view-body"><div class="page" role="status" aria-busy="true"><Empty title={tx('app.app.loading')} /></div></div>;
  else if (top === 'setup') content = <div class="view-body"><NotConnected what="This page" /></div>;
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
  else if (top === 'r') content = <RepoView s={s} repoId={route.parts[1]!} route={route} shell={RealProjectShell} />;
  else if (top === 'projects') content = <AllProjects s={s} />;
  else if (top === 'agent-files' && agentFilesOffered()) content = <SettingsShell s={s} current={top}><div class="svc-page"><AgentFilesPage s={s} levelKey={{}} /></div></SettingsShell>;
  else if (top === 'workflows' && route.parts[1]) content = <Workflows s={s} route={route} />;
  else if (['machines', 'subscriptions', 'harnesses', 'notifications', 'workflows'].includes(top)) content = <SettingsShell s={s} current={top === 'subscriptions' ? 'harnesses' : top}>
    <div class="svc-page">{top === 'machines' ? <><Machines s={s} /><MachineWorktrees s={s} /></> : top === 'notifications' ? <Notifications s={s} /> : top === 'workflows' ? <Workflows s={s} route={route} /> : <RealHarnesses s={s} />}</div>
  </SettingsShell>;
  else if (top === 'usage' && usageOffered()) content = <LiveUsage s={s} route={route} />;
  else if (top === 'usage') content = <div class="view-body"><NotConnected what="This page" /></div>;
  else if (top === 'settings') content = <ServiceSettings s={s} route={route} />;
  else if (top === 'home') content = <Home s={s} route={route} />;
  else content = <div class="view-body">
    <div class="page">
      <Empty title={tx('app.app.this_page_does_not_exist')}><a class="link" href={href('/home')}>{tx('app.app.go_to_home')}</a></Empty>
    </div>
  </div>;
  // On Design the unavailable-terminal notice must also leave the iframe in place.
  const designWorkspace = (top === 'p' || top === 'r') && route.parts[2] === 'design';
  const terminalNotice = repositoryReady && repositoryTerminal && <NotConnected what="The terminal" />;
  if (terminalNotice && !designWorkspace) content = <div class="with-term"><div class="wt-view fill">{content}</div>{terminalNotice}</div>;
  // On a server that answers terminals, a page outside a project and a repository shows the place the owner chose.
  const looseServer = repositoryReady && serverTerminals(s) && top !== 'p' && top !== 'r' && terminalShown(s, route) ? serverTerminalHere(s, route).place : null;
  if (looseServer) content = <div class="with-term"><div class="wt-view fill">{content}</div><ServerTerminalPanel s={s} place={looseServer} /></div>;
  // Focus hides the sidebar, the top bar, the tab row and the lead panel, so the board fills the window.
  const focus = s.ui.focus && (top === 'p' && ((route.parts[2] || homeTab()) === 'board' || route.parts[2] === 'design' && route.parts[3] === 'architecture') || top === 'r' && route.parts[2] === 'board');
  return <div class={cx('app', !mobile && s.prefs.sidebarFolded && 'folded', !mobile && s.prefs.sidebarFolded && peek && 'peek', mobile && drawer && 'drawer-open', focus && 'focus')} style={{ '--sidebar-w': s.prefs.sidebarWidth + 'px' }}>
    <button type="button" class="btn skip" onClick={() => { const m = document.querySelector<HTMLElement>('.view-body'); m?.setAttribute('tabindex', '-1'); m?.focus(); }}>
      {tx('app.app.skip_to_content')}
    </button>
    <Sidebar s={s} route={route} onNavigate={() => setDrawer(false)} peek={peek} setPeek={setPeek} inactive={mobile && !drawer} terminalOpen={!terminalsOffered() ? repositoryTerminal : terminalShown(s, route)} onTerminal={onTerminal} />
    {mobile && drawer && <div class="drawer-scrim" onClick={() => setDrawer(false)} />}
    <VoiceHost s={s} onNavigate={revealSpeaker}>
      <main class="main" id="main-content" tabindex={-1}>
        <TopBar s={s} route={route} project={project} onMenu={() => setDrawer(true)} />
        {content}
        {designWorkspace && terminalNotice}
      </main>
      {repositoryReady && chatsOffered() && <GlobalChat s={s} hideForVoice={hideStudioChat} />}
    </VoiceHost>
    <DialogHost s={s} />
    <Toasts s={s} />
  </div>;
}

// ---- start ----------------------------------------------------------------------
// The mock starts through mount(), so that another page can load it as a package.
// This folder's own page calls it from main.js. A page that loads the package can pass:
//   slots        components for the named places above, by name
export { App };
export interface MountOptions { slots?: Record<string, SlotFill> }
function selectWorkspace(state: State): void {
  store.state = state;
  selectHarnessCatalog(state);
}

export function mount(el: Element, { slots: fills }: MountOptions = {}) {
  server.stop();
  slots = fills || {};
  installRowTips();
  selectWorkspace(emptyState());
  act.applyPrefs();
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', act.applyPrefs);
  server.start(() => {
    const previous = store.state;
    const next = emptyState();
    next.server = { ...previous.server };
    next.prefs = { ...previous.prefs, pinned: next.prefs.pinned };
    selectWorkspace(next);
  });
  render(<App />, el);
  return { store, act };
}

// Takes the interface out of the element.
export function unmount(el: Element): void {
  server.stop();
  render(null, el);
  slots = {};
}
