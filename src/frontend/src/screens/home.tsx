import { Recommendations, useRecommendations } from './recommendations';
import { watchHome, loadRequest, busy } from '../live/chat';
import { openRepositoryChat } from '../repository-chat';
import { useState, useEffect } from 'preact/hooks';
import { Icon, cx, href, go, ago, clock, useNow, HOUR, live } from '../lib';
import {
  answerableRequests, projectOf, repoOf, agentOf, teamOf, machineOf, KIND_LABEL, projectStatus, leadOf, agentStatus,
  agentsOfProject, byId, threadRouteForRequest, questionRoute, inQuestionsView, STAGES, stageWord,
} from '../data';
import { homeTab } from '../define';
import * as act from '../actions';
import * as board from '../live/board';
import { RequestBlock, Avatar, Menu, Empty, StateWord } from '../ui';
import { ServerRequestCard, isServerRequest } from '../thread';
import { ProjectKind, ProjectMergeState, type Project as ProjectRecord } from '@lgtm/api/projects';
import * as server from '../server/sync';
import { projectPhaseName, useEveryStage } from '../server/work-records';
import { restoreProject, settingsOffered } from '../server/settings';
import { dismissPhoneInvitation, notificationsOffered, phoneInvitationOpen } from '../server/notifications';
import { agentFilesOffered, RepositoryFileApprovalRow, useRepositoryFileBellEntries, type RepositoryFileBellEntry } from '../agent-files';
import type { Agent, Id, Project, Request, Route, State, Status } from '../types';
import { t as tx } from '../texts';

const KINDS = ['question', 'approval', 'merge', 'failed'];
const REPOSITORY_FILE = 'repository-file';
// The old Questions and Approvals tabs are now the Type filter on this page.
const KIND_FROM_ROUTE: Record<string, string> = { questions: 'question', approvals: 'approval' };

// The stage of a request is the stage of the sprint its task belongs to, else the project's.
function stageOf(s: State, r: Request): string {
  const t = r.task ? byId(s.tasks, r.task) : undefined; const sp = t ? byId(s.sprints, t.sprint) : undefined;
  const linked = r.sprint ? byId(s.sprints, r.sprint) : undefined;
  return linked ? linked.phase : sp ? sp.phase : projectOf(s, r.project)?.stage ?? '—';
}
function requestRepository(s: State, r: Request): string {
  const project = projectOf(s, r.project);
  return project ? repoOf(s, project).name : !r.project ? tx('chats.global.title') : '—';
}
interface Col { id: string; label: string; key: (s: State, r: Request) => string | number; num?: boolean }
const COLS: Col[] = [
  { id: 'title', label: tx('home.request_columns.title'), key: (s, r) => r.title.toLowerCase() },
  { id: 'type', label: tx('home.request_columns.type'), key: (s, r) => KINDS.indexOf(r.kind) },
  { id: 'repo', label: tx('home.request_columns.repository'), key: (s, r) => requestRepository(s, r) },
  { id: 'project', label: tx('home.request_columns.project'), key: (s, r) => projectOf(s, r.project)?.name ?? '' },
  { id: 'stage', label: tx('home.request_columns.stage'), key: (s, r) => STAGES.indexOf(stageOf(s, r)) },
  { id: 'agent', label: tx('home.request_columns.agent'), key: (s, r) => agentOf(s, r.agent)?.name ?? '' },
  { id: 'waiting', label: tx('home.request_columns.waiting'), key: (s, r) => -r.createdAt, num: true },
];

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

interface FilterItem { id: Id; label: string; n: number }
function FilterMenu({ label, value, items, onPick }: { label: string; value: Id | null; items: FilterItem[]; onPick: (id: Id | null) => void }) {
  const cur = items.find((x) => x.id === value);
  return <Menu class={cx('btn filter-btn', value && 'set')} label={label} width={240} trigger={<><span class="muted">{label}</span><b>{cur ? cur.label : tx('home.filter_menu.all')}</b><Icon name="chevron-down" size={12} /></>} items={[{ label: tx('home.filter_menu.all'), sub: String(items.reduce((n, x) => n + x.n, 0)), checked: !value, onSelect: () => onPick(null) },
      { sep: true }, ...items.map((x) => ({ label: x.label, sub: String(x.n), checked: value === x.id, onSelect: () => onPick(x.id) }))]} />;
}

function RequestRow({ s, r, now, ex, onToggle: toggle }: { s: State; r: Request; now: number; ex: boolean; onToggle: () => void }) {
  const a = agentOf(s, r.agent); const p = projectOf(s, r.project); const t = a?.team ? teamOf(s, a.team) : undefined;
  const isOpen = r.status === 'open'; const waited = now - r.createdAt;
  // A question or an approval has a page in the Questions view, so its row opens that page. Another request opens in place.
  if (inQuestionsView(r)) { const to = () => go(questionRoute(r)); toggle = to; ex = false; }
  return <>
    <tr class={cx('click rq', isOpen ? (r.kind === 'failed' ? 's-error' : 's-warn') : 'closed', ex && 'expanded')} aria-expanded={inQuestionsView(r) ? undefined : ex} onClick={toggle}>
      <td class="state-cell rq-title">
        <button type="button" class="rq-toggle" aria-expanded={inQuestionsView(r) ? undefined : ex} aria-label={tx('home.request_row.toggle_label', { action: inQuestionsView(r) ? tx('home.request_row.open') : ex ? tx('home.request_row.hide') : tx('home.request_row.show'), title: r.title })} onClick={(e) => { e.stopPropagation(); toggle(); }}>
          <Icon name="chevron-right" size={14} />
        </button>
        <span class="truncate">{r.title}</span>
      </td>
      <td><span class={cx('kind', isOpen ? r.kind : 'closed')}>{KIND_LABEL[r.kind]}</span></td>
      <td class="mono muted">{requestRepository(s, r)}</td>
      <td class="truncate rq-project">{p?.name ?? '—'}</td>
      <td class="muted">{stageWord(stageOf(s, r))}</td>
      <td>
        <span class="row" style="gap:6px">
          <Avatar agent={a} s={s} size="sm" status={false} />
          <span class="truncate">{a?.name}{t?.area ? <span class="faint"> · {t.area}</span> : ''}</span>
        </span>
      </td>
      <td class={cx('num rq-wait', isOpen && waited >= HOUR && 'long')}>
        {isOpen ? ago(r.createdAt, now) : <span class="muted">{r.answer} · {clock(r.answeredAt!)}</span>}
      </td>
    </tr>
    {ex && <tr class="rq-detail">
      <td colspan={COLS.length}>
        {isServerRequest(r)
          ? <ServerRequestCard s={s} r={r} who={false} openThread={threadRouteForRequest(s, r)} />
          : <RequestBlock s={s} request={r} variant="detail" primary={true} openThread={threadRouteForRequest(s, r)} />}
      </td>
    </tr>}
  </>;
}

function RepositoryFileRow({ file, ex, toggle }: { file: RepositoryFileBellEntry; ex: boolean; toggle: () => void }) {
  const now = useNow(30_000);
  return <>
    <tr class={cx('click rq s-warn', ex && 'expanded')} aria-expanded={ex} onClick={toggle}>
      <td class="state-cell rq-title">
        <button type="button" class="rq-toggle" aria-expanded={ex} aria-label={ex ? tx('home.repository_file_row.hide', { title: file.label }) : tx('home.repository_file_row.show', { title: file.label })} onClick={(e) => { e.stopPropagation(); toggle(); }}>
          <Icon name="chevron-right" size={14} />
        </button>
        <span class="truncate">{file.label}</span>
      </td>
      <td><span class="kind approval">{tx('agent_files.repository_file')}</span></td>
      <td class="mono muted">{file.repositoryName}</td>
      <td class="rq-project" />
      <td />
      <td />
      <td class="num rq-wait">{file.seenAt ? ago(file.seenAt, now) : ''}</td>
    </tr>
    {ex && <tr class="rq-detail"><td colspan={COLS.length}>
      <ul class="af-approvals">
        <RepositoryFileApprovalRow scope={server.captureSession()} repositoryId={file.repositoryId} row={file.row} rows={file.rows} />
      </ul>
    </td></tr>}
  </>;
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

export function Home({ s, route }: { s: State; route: Route }) {
  useEffect(watchHome, []);
  const showRecommendations = settingsOffered() && route.query.get('view') === 'recommendations';
  const { data: summary } = useRecommendations('', false, 0, !showRecommendations);
  const now = useNow();
  // Each request opens and closes on its own, by the owner's rule of 2026-11-20 for every collapsible thing (issue 1549).
  const [openIds, setOpenIds] = useState<ReadonlySet<Id>>(() => new Set());
  const toggle = (id: Id, readRequest = true) => { const next = new Set(openIds); if (next.has(id)) next.delete(id); else { next.add(id); if (readRequest) void loadRequest(id); } setOpenIds(next); };
  const [q, setQ] = useState('');
  const [sort, setSort] = useState({ col: 'waiting', dir: 'desc' });
  const [f, setF] = useState<{ repo: Id | null; project: Id | null }>({ repo: null, project: null });
  const [answered, setAnswered] = useState(false);
  const kind = KIND_FROM_ROUTE[route.parts[1]!] || route.query.get('type') || null;
  const setKind = (k: string | null) => go(k ? `/home?type=${k}` : '/home');

  const all = answerableRequests(s);
  const files = useRepositoryFileBellEntries(s);
  const fileKind = tx('agent_files.repository_file');
  const filesInScope = (skip?: string) => files.filter((file) => !f.project
    && (skip === 'kind' || !kind || kind === REPOSITORY_FILE)
    && (skip === 'repo' || !f.repo || file.repositoryId === f.repo)
    && (!q || `${file.label} ${file.row.name} ${file.repositoryName} ${fileKind}`.toLowerCase().includes(q.toLowerCase())));
  const inScope = (r: Request, skip?: string) => {
    const p = projectOf(s, r.project);
    if (skip !== 'kind' && kind && r.kind !== kind) return false;
    if (skip !== 'repo' && f.repo && p?.repo !== f.repo) return false;
    if (skip !== 'project' && f.project && r.project !== f.project) return false;
    if (q) { const a = agentOf(s, r.agent); if (!`${r.title} ${r.command || ''} ${p?.name ?? ''} ${a?.name ?? ''} ${KIND_LABEL[r.kind]}`.toLowerCase().includes(q.toLowerCase())) return false; }
    return true;
  };
  // Each filter counts what the other filters leave, so its numbers add up to the table.
  const kindItems = KINDS.map((k) => ({ id: k, label: KIND_LABEL[k], n: all.filter((r) => r.kind === k && inScope(r, 'kind')).length }));
  if (s.server.agentMode && agentFilesOffered()) kindItems.push({ id: REPOSITORY_FILE, label: fileKind, n: filesInScope('kind').length });
  const repoFiles = filesInScope('repo');
  const repoItems = s.repos.map((r) => ({ id: r.id, label: r.name, n: all.filter((x) => projectOf(s, x.project)?.repo === r.id && inScope(x, 'repo')).length
    + repoFiles.filter((file) => file.repositoryId === r.id).length }));
  const projItems = s.projects.filter((p) => !p.archived && (!f.repo || p.repo === f.repo)).map((p) => ({ id: p.id, label: p.name, n: all.filter((x) => x.project === p.id && inScope(x, 'project')).length }));

  const col = COLS.find((c) => c.id === sort.col)!;
  const rows = [
    ...all.filter((r) => inScope(r)).map((r) => ({ r, value: col.key(s, r) })),
    ...filesInScope().map((file) => {
      const values: Record<string, string | number> = { title: file.label.toLowerCase(), type: KINDS.length, repo: file.repositoryName, stage: -1, waiting: -file.seenAt };
      return { file, value: values[col.id] ?? '' };
    }),
  ].sort(({ value: x }, { value: y }) => (x < y ? -1 : x > y ? 1 : 0) * (sort.dir === 'asc' ? 1 : -1));
  const done = answered ? s.requests.filter((r) => (r.status === 'answered' || r.status === 'cancelled') && inScope(r)).sort((a, b) => b.answeredAt! - a.answeredAt!) : [];
  const anyFilter = kind || f.repo || f.project || q;
  const clickSort = (c: Col) => setSort(sort.col === c.id ? { col: c.id, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { col: c.id, dir: c.num ? 'desc' : 'asc' });

  return <div class="view home">
    {!live.on && (!s.server.repositoryMode || s.server.agentMode) && <RecentRepositories s={s} />}
    <div class="home-head rec-nav">
      {showRecommendations ? <a class="link" href={href('/home')}>{tx('home.home.needs_attention')}</a>
        : <h1>{tx('home.home.needs_attention')}</h1>}
      <span class={cx('count', (all.length || files.length) && 'warn')}>{all.length + files.length}</span>
      {settingsOffered() && (showRecommendations ? <h1>{tx('recommend.title')}</h1>
        : <a class="link" href={href('/home?view=recommendations')}>{tx('recommend.title')}
          {!!summary?.suggestionCount && <span class="count">{summary.suggestionCount}</span>}</a>)}
      <span class="grow" />
      <PhoneOffer s={s} />
    </div>
    {showRecommendations ? <div class="view-body rec-home"><Recommendations s={s} /></div> : <>
    <div class="toolbar home-filters">
      <div class="search">
        <Icon name="search" size={14} />
        <input class="input" placeholder={tx('home.home.search')} aria-label={tx('home.home.search_requests')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
      </div>
      <div class="seg" role="group" aria-label={tx('home.home.type')}>
        <button type="button" aria-pressed={!kind} onClick={() => setKind(null)}>
          {tx('home.home.all_n', { n: <span class="seg-n">{kindItems.reduce((n, x) => n + x.n, 0)}</span> })}
        </button>
        {kindItems.map((x) => <button type="button" key={x.id} aria-pressed={kind === x.id} onClick={() => setKind(kind === x.id ? null : x.id)}>
          {x.label}
          <span class="seg-n">{x.n}</span>
        </button>)}
      </div>
      <FilterMenu label={tx('home.home.repository')} value={f.repo} items={repoItems} onPick={(v) => setF({ repo: v, project: v && f.project && projectOf(s, f.project).repo !== v ? null : f.project })} />
      <FilterMenu label={tx('home.home.project')} value={f.project} items={projItems} onPick={(v) => setF({ ...f, project: v })} />
      <label class="check show-answered">
        <input type="checkbox" checked={answered} onChange={(e) => setAnswered(e.currentTarget.checked)} />
        {tx('home.home.show_answered')}
      </label>
      {anyFilter && <button type="button" class="btn ghost sm" onClick={() => { setF({ repo: null, project: null }); setQ(''); setKind(null); }}>
        {tx('home.home.clear')}
      </button>}
    </div>
    <div class="view-body">
      <table class="table rq-table" data-main>
        <colgroup>
          <col class="c-title" />
          <col class="c-type" />
          <col class="c-repo" />
          <col class="c-project" />
          <col class="c-stage" />
          <col class="c-agent" />
          <col class="c-wait" />
        </colgroup>
        <thead>
          <tr>
            {COLS.map((c) => <th key={c.id} class={cx(c.num && 'num', 'h-' + c.id)} aria-sort={sort.col === c.id ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
          <button type="button" class="th-sort" onClick={() => clickSort(c)}>
            {c.label}
            {sort.col === c.id && <Icon name={sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size={11} />}
          </button>
        </th>)}
          </tr>
        </thead>
        <tbody>
          {rows.map((entry) => 'file' in entry
            ? <RepositoryFileRow key={entry.file.id} file={entry.file} ex={openIds.has(entry.file.id)} toggle={() => toggle(entry.file.id, false)} />
            : <RequestRow key={entry.r.id} s={s} r={entry.r} now={now} ex={openIds.has(entry.r.id)} onToggle={() => toggle(entry.r.id)} />)}
          {rows.length === 0 && <tr class="rq-none">
            <td colspan={COLS.length} data-empty>
              {anyFilter ? <>
            {(tx('home.home.no_open_request_matches') + " ")}
            <button type="button" class="link" onClick={() => { setF({ repo: null, project: null }); setQ(''); setKind(null); }}>
              {tx('home.home.clear_the_filters')}
            </button>
          </> : tx('home.home.no_open_requests')}
            </td>
          </tr>}
          {done.length > 0 && <tr class="rq-group">
            <td colspan={COLS.length}>
              {done.some((r) => r.status === 'cancelled') ? tx('home.home.closed') : tx('home.home.answered')}
              <span class="count">{done.length}</span>
            </td>
          </tr>}
          {done.map((r) => <RequestRow key={r.id} s={s} r={r} now={now} ex={openIds.has(r.id)} onToggle={() => toggle(r.id)} />)}
        </tbody>
      </table>
    </div>
    </>}
  </div>;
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
