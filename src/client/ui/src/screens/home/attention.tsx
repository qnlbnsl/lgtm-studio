import { HomeModelReview } from '../models/team-review';
// "Needs attention": the table of open requests that Home kept from its first version, as a widget of a command center.
// It keeps every column, the age rule, search, the type segments, the Repository and Project filters, "Show answered",
// rows that open in place and the phone layout. A command center's scope narrows it, and its size and the "Widgets"
// panel decide which columns it shows.
import { requestRepositoryId as repositoryOf } from './views';
import { useState } from 'preact/hooks';
import { Icon, cx, go, ago, clock, useNow, HOUR } from '../../lib';
import {
  ownerDecisions, routeForRequest, requestLabel, projectOf, repoOf, agentOf, teamOf, KIND_LABEL, byId, threadRouteForRequest,
  STAGES, stageWord,
} from '../../data';
import { Avatar, Menu } from '../../ui';
import { ServerRequestCard } from '../../thread';
import type { ServerRequest } from '../../server/requests';
import * as server from '../../server/sync';
import { agentFilesOffered, RepositoryFileApprovalRow, useRepositoryFileBellEntries, type RepositoryFileBellEntry } from '../../agent-files';
import { useRefusedSignIns, type RefusedSignIn } from '../../sign-in-notice';
import type { Id, Request, Route, State } from '../../types';
import { t as tx } from '../../texts';
import { compareBy, FIRST_SORT, inScope as scopeHolds, nextSort, shownColumns, type ColumnId, type ScopeLike, type Size, type Sort } from './layout';

const KINDS = ['question', 'approval', 'merge', 'failed'];
const REPOSITORY_FILE = 'repository-file';
const SIGN_IN = 'sign-in';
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
interface Col { id: ColumnId; label: string; key: (s: State, r: Request) => string | number; num?: boolean }
const COLS: Col[] = [
  { id: 'title', label: tx('home.request_columns.title'), key: (s, r) => r.title.toLowerCase() },
  { id: 'type', label: tx('home.request_columns.type'), key: (s, r) => KINDS.indexOf(r.kind) },
  { id: 'repo', label: tx('home.request_columns.repository'), key: (s, r) => requestRepository(s, r) },
  { id: 'project', label: tx('home.request_columns.project'), key: (s, r) => projectOf(s, r.project)?.name ?? '' },
  { id: 'stage', label: tx('home.request_columns.stage'), key: (s, r) => STAGES.indexOf(stageOf(s, r)) },
  { id: 'agent', label: tx('home.request_columns.agent'), key: (s, r) => agentOf(s, r.agent)?.name ?? '' },
  { id: 'waiting', label: tx('home.request_columns.waiting'), key: (s, r) => -r.createdAt, num: true },
];

/** The open requests, repository files and refused sign-ins inside a command center's scope. The widget's count reads it. */
export function useAttention(s: State, scope: ScopeLike | undefined) {
  const all = ownerDecisions(s).filter((r) => scopeHolds(scope, repositoryOf(s, r), r.kind));
  const files = useRepositoryFileBellEntries(s).filter((file) => !scope?.kinds.length && scopeHolds(scope, file.repositoryId, REPOSITORY_FILE));
  // A sign-in belongs to every repository, so a center that is narrowed to repositories or types leaves it out.
  const signIns = useRefusedSignIns(s).filter(() => !scope?.kinds.length && !scope?.repositoryIds.length);
  return { all, files, signIns };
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
  // A proposal and an import retry have a page of their own. Another request opens in place.
  const linked = r.proposalNumber !== undefined || !!r.importRetry;
  if (linked) { const to = () => go(routeForRequest(s, r)); toggle = to; ex = false; }
  return <>
    <tr class={cx('click rq', isOpen ? (r.kind === 'failed' ? 's-error' : 's-warn') : 'closed', ex && 'expanded')} aria-expanded={linked ? undefined : ex} onClick={toggle}>
      <td class="state-cell rq-title">
        <button type="button" class="rq-toggle" aria-expanded={linked ? undefined : ex} aria-label={tx('home.request_row.toggle_label', { action: linked ? tx('home.request_row.open') : ex ? tx('home.request_row.hide') : tx('home.request_row.show'), title: requestLabel(r) })} onClick={(e) => { e.stopPropagation(); toggle(); }}>
          <Icon name="chevron-right" size={14} />
        </button>
        <span class="truncate">{requestLabel(r)}</span>
      </td>
      <td data-col="type"><span class={cx('kind', isOpen ? r.kind : 'closed')}>{KIND_LABEL[r.kind]}</span></td>
      <td data-col="repo" class="mono muted">{requestRepository(s, r)}</td>
      <td data-col="project" class="truncate rq-project">{p?.name ?? '—'}</td>
      <td data-col="stage" class="muted">{stageWord(stageOf(s, r))}</td>
      <td data-col="agent">
        <span class="row" style="gap:6px">
          <Avatar agent={a} s={s} size="sm" status={false} />
          <span class="truncate">{a?.name}{t?.area ? <span class="faint"> · {t.area}</span> : ''}</span>
        </span>
      </td>
      <td data-col="waiting" class={cx('num rq-wait', isOpen && r.proposalNumber === undefined && !r.importRetry && waited >= HOUR && 'long')}>
        {(r.proposalNumber !== undefined || r.importRetry) ? tx('chats.waiting') : isOpen ? ago(r.createdAt, now) : <span class="muted">{r.answer} · {clock(r.answeredAt!)}</span>}
      </td>
    </tr>
    {ex && <tr class="rq-detail">
      <td colspan={COLS.length}>
        <ServerRequestCard s={s} r={r as ServerRequest} who={false} openThread={threadRouteForRequest(s, r)} />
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
      <td data-col="type"><span class="kind approval">{tx('agent_files.repository_file')}</span></td>
      <td data-col="repo" class="mono muted">{file.repositoryName}</td>
      <td data-col="project" class="rq-project" />
      <td data-col="stage" />
      <td data-col="agent" />
      <td data-col="waiting" class="num rq-wait">{file.seenAt ? ago(file.seenAt, now) : ''}</td>
    </tr>
    {ex && <tr class="rq-detail"><td colspan={COLS.length}>
      <ul class="af-approvals">
        <RepositoryFileApprovalRow scope={server.captureSession()} repositoryId={file.repositoryId} row={file.row} rows={file.rows} />
      </ul>
    </td></tr>}
  </>;
}

function SignInRow({ entry }: { entry: RefusedSignIn }) {
  const now = useNow(30_000);
  return <tr class="click rq s-error" onClick={entry.onSelect}>
    <td class="state-cell rq-title">
      <button type="button" class="rq-toggle" aria-label={tx('home.request_row.toggle_label', { action: tx('home.request_row.open'), title: entry.label })} onClick={(e) => { e.stopPropagation(); entry.onSelect(); }}>
        <Icon name="chevron-right" size={14} />
      </button>
      <span class="truncate" title={entry.label + '. ' + entry.hint}>{entry.label}</span>
    </td>
    <td data-col="type"><span class="kind failed">{tx('home.sign_in_row.kind')}</span></td>
    <td data-col="repo" />
    <td data-col="project" class="rq-project" />
    <td data-col="stage" />
    <td data-col="agent" class="truncate">{entry.harnessName}<span class="faint"> · {entry.account}</span></td>
    <td data-col="waiting" class="num rq-wait">{entry.at ? ago(entry.at, now) : ''}</td>
  </tr>;
}

/** The address of Home with a command center and a type filter. Default and no filter is plain `/home`. */
export function homePath(center: string, type: string | null): string {
  const query = new URLSearchParams();
  if (center !== 'default') query.set('center', center);
  if (type) query.set('type', type);
  const text = query.toString();
  return text ? '/home?' + text : '/home';
}

export interface NeedsAttentionProps {
  s: State; route: Route; center: string; scope: ScopeLike | undefined; size: Size; panelOpen: boolean;
  /** What `useAttention` found for this scope; the command center computes it once for the count and the table. */
  attention: ReturnType<typeof useAttention>;
}
export function NeedsAttention({ s, route, center, scope, size, panelOpen, attention }: NeedsAttentionProps) {
  const now = useNow();
  // Each request opens and closes on its own, by the owner's rule of 2026-11-20 for every collapsible thing (issue 1549).
  const [openIds, setOpenIds] = useState<ReadonlySet<Id>>(() => new Set());
  const toggle = (id: Id) => { const next = new Set(openIds); if (next.has(id)) next.delete(id); else next.add(id); setOpenIds(next); };
  const [q, setQ] = useState('');
  const [sort, setSort] = useState<Sort>(FIRST_SORT);
  const [f, setF] = useState<{ repo: Id | null; project: Id | null }>({ repo: null, project: null });
  const [answered, setAnswered] = useState(false);
  const kind = KIND_FROM_ROUTE[route.parts[1]!] || route.query.get('type') || null;
  const setKind = (k: string | null) => go(homePath(center, k));

  const { all, files, signIns } = attention;
  const fileKind = tx('agent_files.repository_file');
  const filesInScope = (skip?: string) => files.filter((file) => !f.project
    && (skip === 'kind' || !kind || kind === REPOSITORY_FILE)
    && (skip === 'repo' || !f.repo || file.repositoryId === f.repo)
    && (!q || `${file.label} ${file.row.name} ${file.repositoryName} ${fileKind}`.toLowerCase().includes(q.toLowerCase())));
  const signInKind = tx('home.sign_in_row.kind');
  const signInsInScope = (skip?: string) => signIns.filter((entry) => !f.project && !f.repo && (skip === 'kind' || !kind || kind === SIGN_IN)
    && (!q || `${entry.label} ${entry.hint} ${signInKind}`.toLowerCase().includes(q.toLowerCase())));
  const inFilters = (r: Request, skip?: string) => {
    const p = projectOf(s, r.project);
    if (!scopeHolds(scope, p?.repo, r.kind)) return false;
    if (skip !== 'kind' && kind && r.kind !== kind) return false;
    if (skip !== 'repo' && f.repo && p?.repo !== f.repo) return false;
    if (skip !== 'project' && f.project && r.project !== f.project) return false;
    if (q) { const a = agentOf(s, r.agent); if (!`${r.title} ${r.command || ''} ${p?.name ?? ''} ${a?.name ?? ''} ${KIND_LABEL[r.kind]}`.toLowerCase().includes(q.toLowerCase())) return false; }
    return true;
  };
  // Each filter counts what the other filters leave, so its numbers add up to the table.
  const kindItems = KINDS.filter((k) => !scope?.kinds.length || scope.kinds.includes(k))
    .map((k) => ({ id: k, label: KIND_LABEL[k]!, n: all.filter((r) => r.kind === k && inFilters(r, 'kind')).length }));
  if (agentFilesOffered() && !scope?.kinds.length) kindItems.push({ id: REPOSITORY_FILE, label: fileKind, n: filesInScope('kind').length });
  if (signIns.length || kind === SIGN_IN) kindItems.push({ id: SIGN_IN, label: signInKind, n: signInsInScope('kind').length });
  const repoFiles = filesInScope('repo');
  const repoItems = s.repos.filter((r) => !scope?.repositoryIds.length || scope.repositoryIds.includes(r.id))
    .map((r) => ({ id: r.id, label: r.name, n: all.filter((x) => projectOf(s, x.project)?.repo === r.id && inFilters(x, 'repo')).length
      + repoFiles.filter((file) => file.repositoryId === r.id).length }));
  const projItems = s.projects.filter((p) => !p.archived && (!f.repo || p.repo === f.repo) && (!scope?.repositoryIds.length || scope.repositoryIds.includes(p.repo)))
    .map((p) => ({ id: p.id, label: p.name, n: all.filter((x) => x.project === p.id && inFilters(x, 'project')).length }));

  const columns = shownColumns(size, panelOpen);
  const hidden = COLS.filter((c) => !columns.includes(c.id)).map((c) => c.id);
  const col = COLS.find((c) => c.id === sort.col) ?? COLS[COLS.length - 1]!;
  // Answered requests join the same table under the same order, with no group row of their own.
  const done = answered ? s.requests.filter((r) => (r.status === 'answered' || r.status === 'cancelled') && inFilters(r)) : [];
  const rows = [
    ...[...all.filter((r) => inFilters(r)), ...done].map((r) => ({ r, value: col.key(s, r) })),
    ...filesInScope().map((file) => {
      const values: Record<string, string | number> = { title: file.label.toLowerCase(), type: KINDS.length, repo: file.repositoryName, stage: -1, waiting: -file.seenAt };
      return { file, value: values[col.id] ?? '' };
    }),
    ...signInsInScope().map((signIn) => {
      const values: Record<string, string | number> = { title: signIn.label.toLowerCase(), type: KINDS.length + 1, agent: signIn.harnessName, stage: -1, waiting: -signIn.at };
      return { signIn, value: values[col.id] ?? '' };
    }),
  ].sort(({ value: x }, { value: y }) => compareBy(sort.dir)(x, y));
  const anyFilter = kind || f.repo || f.project || q;
  const clear = () => { setF({ repo: null, project: null }); setQ(''); setKind(null); };

  return <div class="hc-attention">
    {!scope?.repositoryIds.length && <HomeModelReview s={s} />}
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
      {anyFilter && <button type="button" class="btn ghost sm" onClick={clear}>{tx('home.home.clear')}</button>}
      {/* The phone layout hides the column titles, so a menu offers the same orders there. */}
      <Menu class="btn filter-btn hc-sort" label={tx('home.centers.sort_by', { column: col.label, direction: tx(sort.dir === 'asc' ? 'home.centers.ascending' : 'home.centers.descending').toLowerCase() })} width={240}
        trigger={<><span class="muted">{tx('home.centers.sort')}</span><b>{col.label}</b><Icon name={sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size={12} /></>}
        items={[
          ...COLS.map((c) => ({ label: c.label, checked: sort.col === c.id, onSelect: () => setSort(sort.col === c.id ? sort : nextSort(sort, c.id, !!c.num)) })),
          { sep: true },
          { label: tx('home.centers.ascending'), checked: sort.dir === 'asc', onSelect: () => setSort({ ...sort, dir: 'asc' }) },
          { label: tx('home.centers.descending'), checked: sort.dir === 'desc', onSelect: () => setSort({ ...sort, dir: 'desc' }) },
        ]} />
    </div>
    <table class="table rq-table" data-hide={hidden.join(' ') || undefined}>
      <colgroup>
        {COLS.filter((c) => columns.includes(c.id)).map((c) => <col key={c.id} class={'c-' + (c.id === 'waiting' ? 'wait' : c.id)} />)}
      </colgroup>
      <thead>
        <tr>
          {COLS.map((c) => <th key={c.id} data-col={c.id} class={cx(c.num && 'num', 'h-' + c.id)} aria-sort={sort.col === c.id ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
            <button type="button" class="th-sort" onClick={() => setSort(nextSort(sort, c.id, !!c.num))}>
              {c.label}
              {sort.col === c.id && <Icon name={sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size={11} />}
            </button>
          </th>)}
        </tr>
      </thead>
      <tbody>
        {rows.map((entry) => 'signIn' in entry ? <SignInRow key={entry.signIn.id} entry={entry.signIn} />
          : 'file' in entry
          ? <RepositoryFileRow key={entry.file.id} file={entry.file} ex={openIds.has(entry.file.id)} toggle={() => toggle(entry.file.id)} />
          : <RequestRow key={entry.r.id} s={s} r={entry.r} now={now} ex={openIds.has(entry.r.id)} onToggle={() => toggle(entry.r.id)} />)}
        {rows.length === 0 && <tr class="rq-none">
          <td colspan={COLS.length} data-empty>
            {anyFilter ? <>
              {(tx('home.home.no_open_request_matches') + ' ')}
              <button type="button" class="link" onClick={clear}>{tx('home.home.clear_the_filters')}</button>
            </> : tx('home.home.no_open_requests')}
          </td>
        </tr>}
      </tbody>
    </table>
  </div>;
}
