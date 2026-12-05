// The project board, sprint and task pages, the team page, and the repository page.
import { useState, useRef, useEffect } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { sampleTaskLabel } from '@lgtm/mock-server/identifiers';
import { Icon, cx, href, go, swap, useQuery, useMedia, ago, clock, dayLabel, useNow, update, uid, useKey, store, DAY, live } from '../lib';
import {
  STAGES, PHASES, COLUMNS, PRIORITIES, TASK_STATES, sprintsOf, epicsOf, tasksOfSprint, tasksOfTeam, teamOf, teamName, teamsOf, agentOf, agentsOfTeam, agentsOfProject,
  requestsOfSprint, requestsOfTask, openRequests, sprintProgress, agentStatus, agentWaitWord, byId, repoOf, machineOf, leadOf, routeForAgent, agentLabel, HARNESSES, subLabel,
  moveNeeds, nextLane, LANE_STAGE, laneWord, priorityWord, stageWord, CONTEXT_WARN_PERCENT, threadRouteForRequest,
} from '../data';
import * as act from '../actions';
import * as board from '../live/board';
import { Avatar, Back, RequestBlock, Empty, StateWord, AgentLine, Menu } from '../ui';
import { isServerRequest, ServerRequestCard } from '../thread';
import { ProjectTable } from './home';
import { AgentChanges } from './git';
import type { ComponentChildren, JSX, TargetedDragEvent, TargetedKeyboardEvent } from 'preact';
import type { LaneNeed } from '../data';
import { taskPath } from '../data';
import type { Agent, Id, Project, Repo, Route, Sprint, State, Task, TaskEvent, Team } from '../types';
import { t as tx } from '../texts';
import * as work from '../server/work-records';
import { TaskEventKind, TaskKind, TaskOutcome, WorkerComplexity, type WireTask, type WireTeam } from '../server/work-records';
import { AgentState } from '@lgtm/api/agents';
import { retainedAgent, workerStateWord } from '../server/agent-records';
import { captureSession } from '../server/sync';
import * as co from '../server/checkouts';

// ---- status line ----------------------------------------------------------------
// The project's stage and phase as one quiet line that links to Workflow.
export function StatusLine({ s, project }: { s: State; project: Project }) {
  if (live.on || s.server.agentMode) return <a class="status-link" href={href(`/p/${project.id}/status`)}>
    <span>{project.stage}</span>
    <Icon name="arrow-right" size={12} class="faint" />
  </a>;
  const phase = PHASES.find((p) => p.id === project.phase)!;
  return <a class="status-link" href={href(`/p/${project.id}/status`)} title={tx('project.status_line.open_workflow')}>
    <span>{phase.name}</span>
    <span class="muted">{tx('project.status_line.phase_n_of_8', { n: phase.n })}</span>
    <Icon name="arrow-right" size={12} class="faint" />
  </a>;
}

// ---- board ----------------------------------------------------------------------
// One project, three views of the same items, after GitHub Projects: Board groups by
// status, Table sorts and filters, Roadmap lays epics and sprints along a time line.
const PRIO_ICON: Record<string, string> = { Urgent: 'zap', High: 'arrow-up', Medium: 'minus', Low: 'arrow-down' };
// The server's priorities are high, normal and low. Normal is drawn as the sample's Medium.
const serverPriority = (p: string) => ({ High: tx('board.priority.high'), Medium: tx('board.priority.normal'), Low: tx('board.priority.low') } as Record<string, string>)[p] || p;
function Priority({ p, label = false }: { p: string; label?: boolean }) {
  if (live.on) return null;
  const word = store.state.server.agentMode ? serverPriority(p) : priorityWord(p);
  return <span class={cx('prio', 'p-' + p.toLowerCase())} title={tx('project.priority.priority_p', { p: word })}>
    <Icon name={PRIO_ICON[p]!} size={12} />
    {label && <span>{word}</span>}
  </span>;
}
interface CardTip { show: (sp: Sprint, el: HTMLElement, now?: boolean) => void; hide: () => void; el: JSX.Element | null }
interface CardDrag { can: boolean; cls: string; start: (e: DragEvent) => void; end: () => void }
function SprintCard({ s, sp, hover, dnd, inRepo }: { s: State; sp: Sprint; hover: CardTip | null; dnd: CardDrag | false; inRepo?: boolean }) {
  const pr = sprintProgress(s, sp); const reqs = requestsOfSprint(s, sp.id);
  const t = sp.team ? teamOf(s, sp.team) : undefined; const ep = sp.epic ? byId(s.epics, sp.epic) : undefined;
  const failed = reqs.some((r) => r.kind === 'failed');
  return <a class={cx('sprint-card', reqs.length && (failed ? 'error' : 'warn'), sp.column === 'Done' && 'done', dnd && dnd.cls)} href={href(`/p/${sp.project}/sprint/${sp.id}`)} data-card={sp.id} draggable={(dnd && dnd.can ? 'true' : 'false') as unknown as boolean} onDragStart={dnd && dnd.can ? dnd.start : undefined} onDragEnd={dnd && dnd.can ? dnd.end : undefined} onMouseEnter={hover ? ((e) => hover.show(sp, e.currentTarget)) : undefined} onMouseLeave={hover ? hover.hide : undefined} onFocus={hover ? ((e) => hover.show(sp, e.currentTarget, true)) : undefined} onBlur={hover ? hover.hide : undefined}>
    <div class="card-top">
      <span class="tag">{sp.label}</span>
      {inRepo ? <span class="epic-chip truncate">{byId(s.projects, sp.project)?.name}</span> : s.server.agentMode ? sp.epic && <span class="epic-chip truncate">{sp.epic}</span> : ep && <span class="epic-chip truncate">{ep.name}</span>}
      <span class="grow" />
      <Priority p={sp.priority || 'Medium'} />
    </div>
    <h3>{sp.name}</h3>
    {reqs.length > 0 && <div class={cx('need', failed && 'error')}>
      <Icon name={failed ? 'circle-alert' : 'bell'} size={13} />
      {reqs.length === 1 ? ({ question: tx('project.sprint_card.question'), approval: tx('project.sprint_card.approval'), merge: tx('project.sprint_card.merge'), failed: tx('project.sprint_card.failed') } as Record<string, string>)[reqs[0]!.kind] : tx('project.sprint_card.reqs_open_requests', { reqs: reqs.length })}
    </div>}
    {s.server.agentMode ? <ServerCardFoot sp={sp} team={t} /> : <div class="card-foot">
      <span class="stage-word">{sp.phase}</span>
      {t ? <span class="muted truncate">{t.area || teamName(t)}</span> : <span class="faint">{tx('project.sprint_card.no_team')}</span>}
      <span class="grow" />
      {pr.total > 0 && <span class="faint num">{pr.done}/{pr.total}</span>}
    </div>}
  </a>;
}
// A card of the server's Board names its phase and its team, and counts its tasks and points.
function ServerCardFoot({ sp, team }: { sp: Sprint; team: Team | undefined }) {
  const c = work.sprintCounts(sp.id);
  return <div class="card-foot">
    <span class="stage-word">{sp.phase}</span>
    {team && <span class="muted truncate">{teamName(team)}</span>}
    <span class="grow" />
    {c && c.total > 0 && <span class="faint num" title={tx('board.card.tasks_done', { done: c.done, total: c.total })}>{c.done}/{c.total}</span>}
    {c && c.pointsTotal > 0 && <span class="faint num">{tx('board.card.points', { done: c.pointsDone, total: c.pointsTotal })}</span>}
  </div>;
}
function useBoardFilter(s: State, project: Project) {
  // The search and the epic are in the address, so Back from a sprint returns to them.
  const [qv, setQ] = useQuery('q'); const [epic, setEpic] = useQuery('epic'); const q = qv || '';
  const all = sprintsOf(s, project.id);
  const items = all.filter((x) => (!epic || x.epic === epic) && (!q || `${x.label} ${x.name} ${x.goal}`.toLowerCase().includes(q.toLowerCase())));
  return { q, setQ, epic, setEpic, items, all };
}
// Hovering a card shows the sprint's TL;DR under it. The note is fixed to the window, so the
// scrolling lanes do not clip it, and it goes away when the lanes scroll.
const canHover = typeof matchMedia === 'function' && matchMedia('(hover: hover)').matches;
interface TipState { sp: Sprint; left: number; width: number; top?: number; bottom?: number }
function useCardTip(): CardTip {
  const [tip, setTip] = useState<TipState | null>(null); const timer = useRef<ReturnType<typeof setTimeout> | number>(0);
  const hide = () => { clearTimeout(timer.current); setTip(null); };
  const show = (sp: Sprint, el: HTMLElement, now?: boolean) => { if (!canHover || !sp.goal) return; clearTimeout(timer.current);
    timer.current = setTimeout(() => { const r = el.getBoundingClientRect(); const below = r.bottom + 140 < innerHeight;
      const box = (el.closest('.board-lanes') || document.body).getBoundingClientRect();
      const left = Math.max(r.left, box.left + 8), right = Math.min(r.right, box.right - 8); if (right - left < 120) return;
      setTip({ sp, left, width: right - left, ...(below ? { top: r.bottom + 6 } : { bottom: innerHeight - r.top + 6 }) }); }, now ? 0 : 350); };
  const el = tip ? <div class="card-tldr" role="tooltip" style={{ left: tip.left + 'px', width: tip.width + 'px', top: tip.top != null ? tip.top + 'px' : 'auto', bottom: tip.bottom != null ? tip.bottom + 'px' : 'auto' }}>
    {<>{tx('project.use_card_tip.tl_dr', { b: (children) => <b>{children}</b> })}{" "}</>}
    {tip.sp.goal}
  </div> : null;
  return { show, hide, el };
}
// A card drags to any lane. A lane whose needs the card has not met takes no card and says what
// it still needs. A forced move is made from the sprint's own page.
function BoardView({ s, items, inRepo }: { s: State; items: Sprint[]; inRepo?: boolean }) {
  // The server's Board has four lanes, and a card moves by a move of its workflow.
  const real = !!s.server.agentMode; const columns: readonly string[] = real ? work.SERVER_LANES : COLUMNS;
  const [col, setCol] = useState(tx('project.board_view.in_progress')); const tip = useCardTip();
  const lanes = useRef<HTMLDivElement>(null); const [edge, setEdge] = useState({ l: false, r: false });
  const [drag, setDrag] = useState<Id | null>(null); const [over, setOver] = useState<{ c: string; before: Id | null } | null>(null);
  // The edges fade where lanes are cut off by the scroll.
  const readEdge = () => { const el = lanes.current; if (!el) return; const l = el.scrollLeft > 2, r = el.scrollLeft + el.clientWidth < el.scrollWidth - 2; setEdge((e) => (e.l === l && e.r === r ? e : { l, r })); };
  useEffect(() => { readEdge(); const el = lanes.current; if (!el || typeof ResizeObserver === 'undefined') return undefined; const ro = new ResizeObserver(readEdge); ro.observe(el); return () => ro.disconnect(); }, []);
  const sorted = (c: string) => items.filter((x) => x.column === c).sort(real
    ? (a, b) => (a.rank ?? 1e9) - (b.rank ?? 1e9) || a.label.localeCompare(b.label, undefined, { numeric: true })
    : (a, b) => (a.rank ?? 1e9) - (b.rank ?? 1e9) || PRIORITIES.indexOf(a.priority) - PRIORITIES.indexOf(b.priority) || requestsOfSprint(s, b.id).length - requestsOfSprint(s, a.id).length);
  const canDrag = !live.on; const dragged = drag && byId(s.sprints, drag);
  const moveInto = (sp: Sprint, c: string) => work.laneMove(sp, c);
  const lacks = (c: string): LaneNeed[] => (real || !dragged || dragged.column === c ? [] : moveNeeds(s, dragged, c).filter((n) => !n.met));
  // What keeps the dragged card out of a lane, as one short line. Nothing keeps it out of its own lane.
  const why = (c: string): string | null => {
    if (!dragged || dragged.column === c) return null;
    if (real) { const move = moveInto(dragged, c); return !move ? tx('board.board_view.no_move_leads_here') : move.met ? null : move.sentence || tx('board.status.gate_not_met'); }
    const need = lacks(c);
    return need.length ? tx('project.board_view.needs_join', { join: need.map((n) => n.short).join(', ') }) : null;
  };
  const onOver = (c: string) => (e: TargetedDragEvent<HTMLElement>) => {
    if (!drag) return;
    if (why(c)) { setOver(null); return; }
    e.preventDefault(); e.dataTransfer!.dropEffect = 'move';
    const cards = [...e.currentTarget.querySelectorAll<HTMLElement>('[data-card]')].filter((x) => x.dataset.card !== drag);
    const before = cards.find((x) => { const r = x.getBoundingClientRect(); return e.clientY < r.top + r.height / 2; })?.dataset.card || null;
    setOver((o) => (o && o.c === c && o.before === before ? o : { c, before }));
  };
  const onDrop = (c: string) => (e: TargetedDragEvent<HTMLElement>) => {
    if (!drag || why(c)) return;
    e.preventDefault(); const id = drag; const before = over?.c === c ? over.before : null;
    if (real && dragged) {
      // Within its lane a card takes its new place. Into another lane it makes the workflow's move, and the server places it.
      const move = moveInto(dragged, c);
      if (dragged.column === c) void work.rankSprint(id, before);
      else if (move) void work.moveSprint(id, move.to);
      setDrag(null); setOver(null);
      return;
    }
    const order = sorted(c).map((x) => x.id).filter((x) => x !== id); order.splice(before ? order.indexOf(before) : order.length, 0, id);
    update((st) => { for (const sp of st.sprints) { const n = order.indexOf(sp.id); if (n >= 0) sp.rank = n; } });
    act.moveSprint(id, c);
    setDrag(null); setOver(null);
  };
  const dndOf = (sp: Sprint): CardDrag | false => canDrag && ({ can: !real || !work.workBusy('sprint:' + sp.id), cls: cx(drag === sp.id && 'dragging', over?.before === sp.id && 'drop-before'),
    start: (e: DragEvent) => { e.dataTransfer!.setData('text/plain', sp.label); e.dataTransfer!.effectAllowed = 'move'; tip.hide(); setDrag(sp.id); }, end: () => { setDrag(null); setOver(null); } });
  return <>
    <div class="col-jump only-phone-flex" role="tablist" aria-label={tx('project.board_view.board_lanes')}>
      {columns.map((c) => <button type="button" key={c} class="tab" aria-selected={col === c} onClick={() => { setCol(c); document.getElementById('lane-' + c.replace(' ', '-'))?.scrollIntoView({ behavior: 'smooth', inline: 'start', block: 'nearest' }); }}>
      {laneWord(c)}
      <span class="count">{items.filter((x) => x.column === c).length}</span>
    </button>)}
    </div>
    <div class={cx('board-scroll', edge.l && 'more-left', edge.r && 'more-right')}>
      <div ref={lanes} class={cx('board-lanes', drag && 'dragging')} data-main onScroll={readEdge} onScrollCapture={tip.hide}>
        {columns.map((c) => { const list = sorted(c); const need = why(c);
        return <section class={cx('board-lane', need && 'locked', over?.c === c && !over.before && 'drop-end')} key={c} id={'lane-' + c.replace(' ', '-')} aria-label={laneWord(c)} onDragOver={onOver(c)} onDrop={onDrop(c)}>
          <header><h2>{laneWord(c)}</h2><span class="count">{list.length}</span></header>
          {need && <p class="lane-why"><Icon name="lock" size={12} /><span>{need}</span></p>}
          <div class="cards">{list.map((sp) => <SprintCard key={sp.id} s={s} sp={sp} hover={drag ? null : tip} dnd={dndOf(sp)} inRepo={inRepo} />)}</div>
        </section>; })}
      </div>
    </div>
    {tip.el}
  </>;
}
interface TCol { id: string; label: string; key: (s: State, x: Sprint) => string | number; num?: boolean }
const TCOLS: TCol[] = [
  { id: 'title', label: tx('project.table_columns.title'), key: (s, x) => x.label },
  { id: 'epic', label: tx('project.table_columns.epic'), key: (s, x) => byId(s.epics, x.epic)?.name || '' },
  { id: 'priority', label: tx('project.table_columns.priority'), key: (s, x) => PRIORITIES.indexOf(x.priority) },
  { id: 'team', label: tx('project.table_columns.team'), key: (s, x) => (x.team ? teamName(teamOf(s, x.team)) : '~') },
  { id: 'stage', label: tx('project.table_columns.stage'), key: (s, x) => STAGES.indexOf(x.phase) },
  { id: 'status', label: tx('project.table_columns.status'), key: (s, x) => COLUMNS.indexOf(x.column) },
  { id: 'progress', label: tx('project.table_columns.tasks'), key: (s, x) => sprintProgress(s, x).done, num: true },
];
const PCOL: TCol = { id: 'epic', label: tx('project.table_columns.project'), key: (s, x) => byId(s.projects, x.project)?.name || '' };
// The server's sprints count their points.
const RCOLS: TCol[] = [
  TCOLS[0]!,
  { id: 'epic', label: tx('project.table_columns.epic'), key: (s, x) => x.epic || '' },
  TCOLS[2]!,
  TCOLS[3]!,
  { id: 'stage', label: tx('board.table.phase'), key: (s, x) => x.phase },
  { id: 'status', label: tx('project.table_columns.status'), key: (s, x) => work.SERVER_LANES.indexOf(x.column as typeof work.SERVER_LANES[number]) },
  { id: 'progress', label: tx('project.table_columns.tasks'), key: (s, x) => work.sprintCounts(x.id)?.done ?? 0, num: true },
  { id: 'points', label: tx('board.table.points'), key: (s, x) => work.sprintCounts(x.id)?.pointsDone ?? 0, num: true },
];
function TableView({ s, items, inRepo }: { s: State; items: Sprint[]; inRepo?: boolean }) {
  const [sort, setSort] = useState({ col: 'status', dir: 'asc' });
  const real = !!s.server.agentMode;
  // A repository's board names the project of each sprint where a project's board names its epic.
  const cols = (real ? RCOLS : TCOLS).map((x) => (inRepo && x.id === 'epic' ? PCOL : x));
  const c = cols.find((x) => x.id === sort.col)!;
  const rows = [...items].sort((a, b) => { const x = c.key(s, a), y = c.key(s, b); return (x < y ? -1 : x > y ? 1 : 0) * (sort.dir === 'asc' ? 1 : -1); });
  return <div class="view-scroll" data-main>
    <table class="table board-table">
      <thead>
        <tr>
          {cols.map((col) => <th key={col.id} class={col.num ? 'num' : undefined} aria-sort={sort.col === col.id ? (sort.dir === 'asc' ? 'ascending' : 'descending') : undefined}>
      <button type="button" class="th-sort" onClick={() => setSort(sort.col === col.id ? { col: col.id, dir: sort.dir === 'asc' ? 'desc' : 'asc' } : { col: col.id, dir: 'asc' })}>
        {col.label}
        {sort.col === col.id && <Icon name={sort.dir === 'asc' ? 'arrow-up' : 'arrow-down'} size={11} />}
      </button>
    </th>)}
        </tr>
      </thead>
      <tbody>
        {rows.map((x) => { const reqs = requestsOfSprint(s, x.id); const pr = sprintProgress(s, x); const t = x.team ? teamOf(s, x.team) : undefined;
      return <tr key={x.id} class={cx('click', reqs.length && (reqs.some((r) => r.kind === 'failed') ? 's-error' : 's-warn'))} onClick={() => go(`/p/${x.project}/sprint/${x.id}`)}>
        <td class="state-cell">
          <span class="tag">{x.label}</span>
          {' '}
          <a href={href(`/p/${x.project}/sprint/${x.id}`)} onClick={(e) => e.stopPropagation()} style="font-weight:var(--weight-medium)">
            {x.name}
          </a>
          {reqs.length > 0 && <> <Icon name="bell" size={12} class="warn-text" /></>}
        </td>
        <td class="muted">{inRepo ? <a href={href(`/p/${x.project}`)} onClick={(e) => e.stopPropagation()}>{byId(s.projects, x.project)?.name}</a> : (real ? x.epic : byId(s.epics, x.epic)?.name) || '—'}</td>
        <td><Priority p={x.priority || 'Medium'} label={true} /></td>
        <td class="muted">{t ? teamName(t) : '—'}</td>
        <td>{x.phase}</td>
        <td><span class={cx('status-word', 'st-' + x.column.replace(' ', '-').toLowerCase())}>{laneWord(x.column)}</span></td>
        {real ? <ServerCounts id={x.id} /> : <td class="num muted">{pr.total ? tx('project.table_view.done_of_total', { done: pr.done, total: pr.total }) : '—'}</td>}
      </tr>; })}
        {rows.length === 0 && <tr><td colspan={cols.length} class="muted" data-empty>{tx('project.table_view.no_sprints')}</td></tr>}
      </tbody>
    </table>
  </div>;
}
function ServerCounts({ id }: { id: Id }) {
  const c = work.sprintCounts(id);
  return <>
    <td class="num muted">{c?.total ? tx('project.table_view.done_of_total', { done: c.done, total: c.total }) : '—'}</td>
    <td class="num muted">{c?.pointsTotal ? tx('project.table_view.done_of_total', { done: c.pointsDone, total: c.pointsTotal }) : '—'}</td>
  </>;
}
// The roadmap: one row for each epic, with its sprints under it, along a time line in days.
// A repository's roadmap has one row for each of its projects where a project's has one for each epic.
interface RoadmapGroup { id: Id; name: string; to?: string }
interface RoadmapRow { k: 'goal' | 'epic' | 'sprint'; id?: Id; e?: RoadmapGroup | null; n?: number; st?: number | null; en?: number | null; sp?: Sprint }
function RoadmapView({ s, project, items, repo }: { s: State; project?: Project; items: Sprint[]; repo?: Repo }) {
  const DAYPX = 96; const now = Date.now();
  // A server's sprint names its epic, so each name is a group.
  const epics: RoadmapGroup[] = repo ? projectsOfRepo(s, repo.id).map((p) => ({ id: p.id, name: p.name, to: `/p/${p.id}` }))
    : s.server.agentMode ? [...new Set(items.map((sp) => sp.epic).filter(Boolean))].map((name) => ({ id: name, name })) : epicsOf(s, project!.id);
  const keyOf = (sp: Sprint) => (repo ? sp.project : sp.epic);
  const span = items.length ? [Math.min(-1, ...items.map((x) => x.start ?? 0)) - 1, Math.max(7, ...items.map((x) => x.end ?? 1)) + 1] : [-2, 8];
  const from = Math.floor(span[0]), to = Math.ceil(span[1]); const days = Array.from({ length: to - from }, (_, i) => from + i);
  const x = (d: number) => (d - from) * DAYPX;
  const day0 = new Date(now); day0.setHours(0, 0, 0, 0);
  const label = (d: number) => { const t = new Date(day0.getTime() + d * DAY); return d === 0 ? tx('project.roadmap_view.today') : t.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric' }); };
  const groups: { e: RoadmapGroup | null; list: Sprint[] }[] = [...epics.map((e) => ({ e, list: items.filter((sp) => keyOf(sp) === e.id) })), { e: null, list: items.filter((sp) => !keyOf(sp)) }].filter((g) => g.e || g.list.length);
  const todayX = x((now - day0.getTime()) / DAY);
  // Two dedicated columns: the names stay put on the left, and only the time line scrolls sideways under its own header.
  const rows: RoadmapRow[] = repo ? [] : [{ k: 'goal' }];
  for (const { e, list } of groups) {
    const st = list.length ? Math.min(...list.map((sp) => sp.start ?? 0)) : null; const en = list.length ? Math.max(...list.map((sp) => sp.end ?? 1)) : null;
    rows.push({ k: 'epic', id: e ? e.id : 'none', e, n: list.length, st, en });
    for (const sp of [...list].sort((a, b) => (a.start ?? 0) - (b.start ?? 0))) rows.push({ k: 'sprint', id: sp.id, sp });
  }
  const sprintHref = (sp: Sprint) => href(`/p/${sp.project}/sprint/${sp.id}`);
  const name = (r: RoadmapRow) => r.k === 'goal' ? <div class="rm-cell rm-goal" key="goal"><Icon name="target" size={13} class="faint" /><span class="truncate">{project?.goal}</span></div>
    : r.k === 'epic' ? <div class="rm-cell epic" key={r.id}>
      <Icon name="layers" size={13} class="faint" />
      {r.e?.to ? <a class="truncate" href={href(r.e.to)}><b>{r.e.name}</b></a> : <b class="truncate">{r.e ? r.e.name : tx('project.roadmap_view.no_epic')}</b>}
      <span class="count">{r.n}</span>
    </div>
    : <div class="rm-cell" key={r.id}><span class="tag">{r.sp!.label}</span><a class="truncate" href={sprintHref(r.sp!)}>{r.sp!.name}</a></div>;
  const track = (r: RoadmapRow) => <div class={cx('rm-cell rm-track', r.k === 'epic' && 'epic')} key={r.k + (r.id || '')}>
    {r.k === 'epic' && !live.on && r.st != null && <span class="rm-bar epic" style={{ left: x(r.st) + 'px', width: (r.en! - r.st) * DAYPX + 'px' }} />}
    {r.k === 'sprint' && (!live.on || (r.sp!.start != null && r.sp!.end != null)) && <a class={cx('rm-bar', 'st-' + r.sp!.column.replace(' ', '-').toLowerCase())} href={sprintHref(r.sp!)} style={{ left: x(r.sp!.start ?? 0) + 'px', width: Math.max(0.3, (r.sp!.end ?? 1) - (r.sp!.start ?? 0)) * DAYPX + 'px' }} title={`${r.sp!.label} ${r.sp!.name} · ${laneWord(r.sp!.column)}`}>
      <span class="truncate">{r.sp!.name}</span>
    </a>}
  </div>;
  return <div class="roadmap" data-main>
    <div class="rm-grid" style={{ '--rm-w': (to - from) * DAYPX + 'px', '--day': DAYPX + 'px' }}>
      <div class="rm-names">
        <div class="rm-cell rm-head">{repo ? tx('project.roadmap_view.project_and_sprint') : tx('project.roadmap_view.epic_and_sprint')}</div>
        {rows.map(name)}
        {groups.length === 0 && <div class="rm-cell muted" data-empty>{repo ? tx('project.roadmap_view.no_projects') : tx('project.roadmap_view.no_epics')}</div>}
      </div>
      <div class="rm-time">
        <div class="rm-cell rm-head rm-axis">
          {days.map((d) => <span key={d} class={cx(d === 0 && 'today')} style={{ left: x(d) + 'px' }}>{label(d)}</span>)}
        </div>
        {rows.map(track)}
        {groups.length === 0 && <div class="rm-cell rm-track" />}
        <i class="rm-now" style={{ left: todayX + 'px' }} />
      </div>
    </div>
  </div>;
}
const projectsOfRepo = (s: State, rid: Id): Project[] => s.projects.filter((p) => p.repo === rid && !p.archived);
// The board of a repository: the sprints of all its projects on one board. A card names its
// project where a project's card names its epic, and the filter is by project.
export function RepoBoard({ s, repo, route }: { s: State; repo: Repo; route: Route }) {
  const view = ['table', 'roadmap'].includes(route.parts[3]!) ? route.parts[3] : 'board';
  const [qv, setQ] = useQuery('q'); const [pid, setPid] = useQuery('project'); const q = qv || ''; const focus = !!s.ui.focus;
  work.useBoard(s, s.server.agentMode ? { repositoryId: repo.id } : null);
  const ps = projectsOfRepo(s, repo.id); const all = s.sprints.filter((x) => ps.some((p) => p.id === x.project));
  const only = ps.find((p) => p.id === pid);
  const items = all.filter((x) => (!only || x.project === only.id) && (!q || `${x.label} ${x.name} ${x.goal}`.toLowerCase().includes(q.toLowerCase())));
  useKey((e) => { if (e.key === 'Escape' && store.state.ui.focus && !store.state.dialog) update((st) => { st.ui.focus = false; }); }, []);
  const views = [['board', tx('project.view_tabs.board'), 'kanban'], ['table', tx('project.view_tabs.table'), 'table-2'], ['roadmap', tx('project.view_tabs.roadmap'), 'calendar']];
  return <div class="board-page">
    <div class="board-bar">
      <nav class="view-tabs" aria-label={tx('project.repo_board.board_views')}>
        {views.map(([id, label, icon]) => <a key={id} class="view-tab" aria-current={view === id ? 'page' : undefined} href={href(`/r/${repo.id}/board${id === 'board' ? '' : '/' + id}`)}>
        <Icon name={icon!} size={14} />
        {label}
      </a>)}
      </nav>
      <div class="search">
        <Icon name="search" size={14} />
        <input class="input" placeholder={tx('project.repo_board.filter')} aria-label={tx('project.repo_board.filter_sprints')} value={q} onInput={(e) => setQ(e.currentTarget.value)} />
      </div>
      <Menu class={cx('btn filter-btn', only && 'set')} label={tx('project.repo_board.project')} width={240} trigger={<><span class="muted">{tx('project.repo_board.project')}</span><b>{only ? only.name : tx('project.repo_board.all')}</b><Icon name="chevron-down" size={12} /></>} items={[{ label: tx('project.repo_board.all'), sub: String(all.length), checked: !only, onSelect: () => setPid(null) }, { sep: true }, ...ps.map((p) => ({ label: p.name, sub: String(all.filter((x) => x.project === p.id).length), checked: only?.id === p.id, onSelect: () => setPid(p.id) }))]} />
      <span class="grow" />
      <button type="button" class="btn icon" aria-pressed={focus} aria-label={focus ? tx('project.repo_board.leave_focus') : tx('project.repo_board.focus_on_the_board')} data-tip={focus ? tx('project.repo_board.leave_focus_esc') : tx('project.repo_board.focus')} data-tip-side="left" onClick={() => update((st) => { st.ui.focus = !st.ui.focus; })}>
        <Icon name={focus ? 'minimize-2' : 'maximize-2'} size={14} />
      </button>
    </div>
    {view === 'board' && <BoardView s={s} items={items} inRepo />}
    {view === 'table' && <TableView s={s} items={items} inRepo />}
    {view === 'roadmap' && <RoadmapView s={s} repo={repo} items={items} />}
  </div>;
}
export function Board({ s, project, route }: { s: State; project: Project; route: Route }) {
  const view = ['table', 'roadmap'].includes(route.parts[3]!) ? route.parts[3] : 'board';
  const f = useBoardFilter(s, project); const focus = !!s.ui.focus; const real = !!s.server.agentMode;
  work.useBoard(s, real ? { projectId: project.id } : null);
  // A server's sprint names its epic, so the filter lists the names.
  const epics = real ? [...new Set(f.all.map((x) => x.epic).filter(Boolean))].map((name) => ({ id: name, name })) : epicsOf(s, project.id);
  useKey((e) => { if (e.key === 'Escape' && store.state.ui.focus && !store.state.dialog) update((st) => { st.ui.focus = false; }); }, []);
  // A server has no restore of an archived project, so only the sample offers it.
  if (project.archived) return <div class="page">
    <Empty title={tx('project.board.this_project_is_archived')} icon="archive">
      {!real && <button type="button" class="btn sm" disabled={live.on && board.busy('project:' + project.id)} aria-busy={live.on && board.busy('project:' + project.id)} onClick={() => act.archiveProject(project.id, false)}>
        {tx('project.board.restore')}
      </button>}
    </Empty>
  </div>;
  const views = [['board', tx('project.view_tabs.board'), 'kanban'], ['table', tx('project.view_tabs.table'), 'table-2'], ['roadmap', tx('project.view_tabs.roadmap'), 'calendar']];
  return <div class="board-page">
    <div class="board-bar">
      <nav class="view-tabs" aria-label={tx('project.board.board_views')}>
        {views.map(([id, label, icon]) => <a key={id} class="view-tab" aria-current={view === id ? 'page' : undefined} href={href(`/p/${project.id}/board${id === 'board' ? '' : '/' + id}`)}>
        <Icon name={icon!} size={14} />
        {label}
      </a>)}
      </nav>
      <div class="search">
        <Icon name="search" size={14} />
        <input class="input" placeholder={tx('project.board.filter')} aria-label={tx('project.board.filter_sprints')} value={f.q} onInput={(e) => f.setQ(e.currentTarget.value)} />
      </div>
      <Menu class={cx('btn filter-btn', f.epic && 'set')} label={tx('project.board.epic')} width={240} trigger={<><span class="muted">{tx('project.board.epic')}</span><b>{f.epic ? epics.find((e) => e.id === f.epic)?.name ?? f.epic : tx('project.board.all')}</b><Icon name="chevron-down" size={12} /></>} items={[{ label: tx('project.board.all'), sub: String(f.all.length), checked: !f.epic, onSelect: () => f.setEpic(null) }, { sep: true }, ...epics.map((e) => ({ label: e.name, sub: String(f.all.filter((x) => x.epic === e.id).length), checked: f.epic === e.id, onSelect: () => f.setEpic(e.id) }))]} />
      <span class="grow" />
      <StatusLine s={s} project={project} />
      <button type="button" class="btn icon" aria-pressed={focus} aria-label={focus ? tx('project.board.leave_focus') : tx('project.board.focus_on_the_board')} data-tip={focus ? tx('project.board.leave_focus_esc') : tx('project.board.focus')} data-tip-side="left" onClick={() => update((st) => { st.ui.focus = !st.ui.focus; })}>
        <Icon name={focus ? 'minimize-2' : 'maximize-2'} size={14} />
      </button>
    </div>
    {view === 'board' && <BoardView s={s} items={f.items} />}
    {view === 'table' && <TableView s={s} items={f.items} />}
    {view === 'roadmap' && <RoadmapView s={s} project={project} items={f.items} />}
  </div>;
}

// ---- tables ---------------------------------------------------------------------
const BLOCKED_BY: Record<string, string> = { approval: tx('project.blocked_by.approval'), question: tx('project.blocked_by.question'), failed: tx('project.blocked_by.failed') };
function TaskState({ t }: { t: Task }) {
  const tone = ({ done: 'success', blocked: 'warn', active: 'info', review: 'info', queue: '' } as Record<string, string>)[t.state];
  const word = t.state === 'blocked' ? BLOCKED_BY[t.blockedBy!] || tx('project.task_state.blocked') : TASK_STATES[t.state];
  return <span class={cx('badge', tone)}>{word}</span>;
}
export function TaskTable({ s, tasks, showSprint = false, wrap = false }: { s: State; tasks: Task[]; showSprint?: boolean; wrap?: boolean }) {
  if (!tasks.length) return <Empty title={tx('project.task_table.no_tasks')} />;
  return <table class="table">
    <thead>
      <tr><th>{tx('project.task_table.task')}</th><th>{tx('project.task_table.title')}</th><th>{tx('project.task_table.state')}</th><th>{tx('project.task_table.owner')}</th>{showSprint && <th>{tx('project.task_table.sprint')}</th>}<th class="num">{tx('project.task_table.points')}</th></tr>
    </thead>
    <tbody>
      {tasks.map((t) => { const o = t.owner ? agentOf(s, t.owner) : undefined; const sp = byId(s.sprints, t.sprint);
      return <tr key={t.id} class={cx('click', t.state === 'blocked' && 's-warn')} onClick={() => go(taskPath(t))}>
        <td class="state-cell">
          <a class="mono" href={href(taskPath(t))} onClick={(e) => e.stopPropagation()}>{t.label}</a>
        </td>
        <td class={wrap ? "wrap" : "truncate"} style={wrap ? { overflowWrap: "anywhere" } : { maxWidth: "420px" }}>{t.title}</td>
        <td><TaskState t={t} /></td>
        <td class={wrap ? "wrap" : undefined}>
          {o ? <span class="row" style="gap:6px"><Avatar agent={o} s={s} size="sm" /><span style={wrap ? { minWidth: 0, overflowWrap: "anywhere" } : undefined}>{o.name}</span></span> : <span class="faint">{tx('project.task_table.unassigned')}</span>}
        </td>
        {showSprint && <td class="muted">{sp?.label}</td>}
        <td class="num muted">{t.points}</td>
      </tr>; })}
    </tbody>
  </table>;
}

// ---- sprint page ----------------------------------------------------------------
// A sprint page has two parts. The middle holds the title and one tab at a time: Requests,
// Tasks or Plan. The rail on the right holds everything about the sprint: the next lane with
// what it needs and the button that moves the sprint, the goal, the facts and the evidence.
// The plan is an HTML page, drawn in a frame. A narrow page has no room for a rail, so the
// rail's parts sit under the title there.
function TaskWord({ t }: { t: Task }) {
  const word = t.state === 'blocked' ? BLOCKED_BY[t.blockedBy!] || tx('project.task_word.blocked') : TASK_STATES[t.state];
  return <span class={cx('tk-state', t.state === 'blocked' && 'warn-text', t.state === 'done' && 'muted')}>
    {t.state === 'done' && <Icon name="check" size={12} />}
    {word}
  </span>;
}
// ---- the plan of a server's sprint ------------------------------------------------
// The server sends the plan as text. Its Markdown headings cut it into parts, and a task's section of the
// plan opens the part whose heading names it. A plan without headings is one part with no anchor.
interface PlanPart { heading: string; body: string }
function planParts(text: string): PlanPart[] {
  const parts: PlanPart[] = [{ heading: '', body: '' }];
  const lines: string[][] = [[]];
  for (const line of text.split('\n')) {
    const heading = /^#{1,6}\s+(.*?)\s*#*\s*$/.exec(line);
    if (heading) { parts.push({ heading: heading[1]!, body: '' }); lines.push([]); } else lines.at(-1)!.push(line);
  }
  // The lines between two headings, without the empty lines at either end. A plan without headings keeps its text as it came.
  parts.forEach((part, i) => { part.body = parts.length === 1 ? text : lines[i]!.join('\n').replace(/^\s*\n|\n\s*$/g, '').replace(/^\s+$/, ''); });
  return parts.filter((part, i) => i > 0 || part.body);
}
const planPartId = (sprintId: Id, n: number) => `plan-${sprintId}-${n}`;
// A heading names a section when the words agree, also without a number in front such as "2." or "Task 3:".
const sectionWords = (x: string) => x.toLowerCase().replace(/[`*_]/g, '').replace(/\s+/g, ' ').trim();
const withoutNumber = (x: string) => x.replace(/^(task\s+)?[\d.]+[\s:.)-]*/, '').trim();
function planAnchor(parts: PlanPart[], sprintId: Id, section: string | undefined): string | undefined {
  if (!section) return undefined;
  const want = sectionWords(section);
  let n = parts.findIndex((p) => p.heading && sectionWords(p.heading) === want);
  if (n < 0) n = parts.findIndex((p) => p.heading && withoutNumber(sectionWords(p.heading)) === withoutNumber(want) && withoutNumber(want) !== '');
  return n < 0 ? undefined : planPartId(sprintId, n);
}
function flashPlanPart(id: string): void {
  const h = document.getElementById(id);
  if (!h) return;
  h.scrollIntoView({ behavior: 'smooth', block: 'start' });
  h.classList.remove('mc-flash'); void h.offsetWidth; h.classList.add('mc-flash');
}
const STATEMENT_WORD: Record<string, string> = { holds: tx('project.statement_word.holds'), building: tx('project.statement_word.building'), review: tx('project.statement_word.review'), stuck: tx('project.statement_word.stuck'), open: tx('project.statement_word.open') };
export function SprintPage({ s, project, sprintId, tab, task }: { s: State; project: Project; sprintId: Id; tab?: string; task?: string }) {
  const sp = byId(s.sprints, sprintId); const [adding, setAdding] = useState(false); const [title, setTitle] = useState('');
  const real = !!s.server.agentMode;
  work.useBoard(s, real ? { projectId: project.id } : null);
  // The open tab is in the address, so a link can open the plan. A switch replaces the entry, so Back returns to the board.
  const setTab = (id: string) => swap(`/p/${project.id}/sprint/${sprintId}/${id}`);
  const frame = useRef<HTMLIFrameElement>(null); const pending = useRef<string | null>(null);
  // On a server the plan is on the page, so a task's part of the plan is marked once the Plan tab shows.
  useEffect(() => {
    if (!real || tab !== 'plan' || !pending.current) return;
    const id = pending.current; pending.current = null; flashPlanPart(id);
  }, [real, tab]);
  // The server's sprints arrive after the page opens. Until then the page waits quietly.
  if (!sp && real && !work.boardLoaded({ projectId: project.id })) return <div class="page" aria-busy="true" />;
  if (!sp) return <div class="page">
    <Empty title={tx('project.sprint_page.this_sprint_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/board`)}>{tx('project.sprint_page.back_to_the_board')}</a>
    </Empty>
  </div>;
  const tasks = tasksOfSprint(s, sp.id); const reqs = requestsOfSprint(s, sp.id); const t = sp.team ? teamOf(s, sp.team) : undefined; const pr = sprintProgress(s, sp);
  const done = sp.column === 'Done'; const epic = real ? (sp.epic ? { id: sp.epic, name: sp.epic } : undefined) : epicsOf(s, project.id).find((e) => e.id === sp.epic);
  const adds = live.on && board.busy('task:' + sp.id);
  const wire = real ? work.wireSprint(sp.id) : undefined;
  const add = async (e: Event) => { e.preventDefault(); if (!title.trim()) return;
    if (live.on) { const reply = await board.addTask(project, sp, title); if (reply) { setTitle(''); setAdding(false); } return; }
    update((st) => {
      const labels = [...st.sprints, ...st.tasks].filter((work) => work.project === project.id).map((work) => work.label);
      const label = sampleTaskLabel(repoOf(st, project).prefix, project.prefix, labels);
      st.tasks.push({ id: uid('t'), project: project.id, label, title: title.trim(), sprint: sp.id, team: sp.team, owner: null, state: 'queue', points: 2, files: [], history: [{ ts: Date.now(), who: 'owner', text: 'You added this task. The project lead was told.' }] }); });
    act.toast(tx('project.sprint_page.task_added_the_project_lead_was')); setTitle(''); setAdding(false); };
  // The tabs. Requests is there only while a request waits, and it opens first. Otherwise Tasks opens, or Plan when there is a plan and no task.
  const tabs = ([reqs.length > 0 && ['requests', tx('project.sprint_tabs.requests'), reqs.length], ['tasks', tx('project.sprint_tabs.tasks'), null], ['plan', tx('project.sprint_tabs.plan'), null]] as (false | [string, string, number | null])[]).filter((x): x is [string, string, number | null] => !!x);
  const hasPlan = real ? !!(wire?.plan || wire?.planPath) : !!sp.plan;
  const first = reqs.length ? 'requests' : tasks.length || !hasPlan ? 'tasks' : 'plan';
  const cur = tabs.some(([id]) => id === tab) ? tab : first;
  // An address with a tab the sprint does not have moves to the tab that opens.
  if (tab && tab !== cur) queueMicrotask(() => swap(`/p/${project.id}/sprint/${sprintId}/${cur}`));
  // The open task. It takes the pane of the Tasks tab, and the rail lists the sprint's tasks.
  const open = cur === 'tasks' && task ? tasks.find((k) => k.id === task) : undefined;
  const tabKey = (e: TargetedKeyboardEvent<HTMLElement>) => { const step = ({ ArrowRight: 1, ArrowLeft: -1 } as Record<string, number>)[e.key]; if (!step) return; e.preventDefault();
    const i = (tabs.findIndex(([id]) => id === cur) + step + tabs.length) % tabs.length; setTab(tabs[i]![0]); (e.currentTarget.children[i] as HTMLElement | undefined)?.focus(); };
  // The plan's frame takes the page's theme and left edge, and drops the heading that repeats the sprint's name.
  const jump = (id: string) => { const h = frame.current?.contentDocument?.getElementById(id); if (!h) return;
    h.scrollIntoView({ behavior: 'smooth', block: 'start' }); h.classList.remove('hit'); void h.offsetWidth; h.classList.add('hit'); };
  const onPlan = () => { const d = frame.current?.contentDocument; if (!d) return;
    d.documentElement.setAttribute('data-theme', document.documentElement.getAttribute('data-theme') || 'light');
    const h1 = d.querySelector('h1'); if (h1 && h1.textContent!.includes(sp.label)) h1.hidden = true;
    const art = d.querySelector<HTMLElement>('.plan'); if (art) { art.style.margin = '0'; art.style.padding = '4px 20px 48px'; }
    if (pending.current) { const id = pending.current; pending.current = null; setTimeout(() => jump(id), 60); } };
  // On a server the plan is text. Its Markdown headings are the anchors that a task's section of the plan names.
  const parts = real && wire?.plan ? planParts(wire.plan) : [];
  const anchorOf = (k: Task): string | undefined => (real ? planAnchor(parts, sp.id, k.sectionName) : k.section);
  // A task's plan link opens the plan at that part and marks it for a moment.
  const toSection = (task: Task) => { const id = anchorOf(task)!; if (cur === 'plan') (real ? flashPlanPart(id) : jump(id)); else { pending.current = id; setTab('plan'); } };
  const deps = sp.dependsOn.map((id) => byId(s.sprints, id)).filter((d): d is Sprint => !!d);
  // A move whose needs are met happens at once. Any other move asks first, and names what it skips.
  const lacks = (lane: string) => moveNeeds(s, sp, lane).filter((n) => !n.met);
  // A move into another stage stops the team that works on the sprint. The owner then says how it stops.
  const stops = (lane: string) => (t && t.stage !== LANE_STAGE[lane] && agentsOfTeam(s, t.id).some((a) => a.state === 'working') ? t : null);
  const moveTo = (lane: string) => { const miss = lacks(lane); const team = stops(lane); const go = () => act.moveSprint(sp.id, lane, { forced: true });
    if (!miss.length && !team) { act.moveSprint(sp.id, lane); return; }
    if (team) act.confirm({ title: tx('project.sprint_page.move_label_to_lane', { label: sp.label, lane }), body: tx('project.sprint_page.phase_is_in_progress_team_name', { phase: sp.phase, team_name: teamName(team) }), lost: miss.map((n) => n.miss), action: tx('project.sprint_page.safe_shutdown'), danger: false, onConfirm: go, second: { action: tx('project.sprint_actions.terminate'), onConfirm: go } });
    else act.confirm({ title: tx('project.sprint_page.move_label_to_lane', { label: sp.label, lane }), lost: miss.map((n) => n.miss), action: tx('project.sprint_page.move_anyway'), onConfirm: go }); };
  const next = !live.on && !real && nextLane(sp); const needs = next ? moveNeeds(s, sp, next) : []; const ready = needs.every((n) => n.met);
  // One place moves a sprint: the button at the top of the rail. It names the lane the sprint is in, and its menu
  // lists every lane. A lane with unmet needs lists them, and choosing it asks first. The agents move a sprint
  // as the workflow says, so a move by hand is the exception and no button leads to it.
  const laneItems = () => COLUMNS.map((c) => { const miss = c === sp.column ? [] : lacks(c);
    return miss.length ? { label: laneWord(c), why: tx('project.sprint_page.needs_join', { join: miss.map((n) => n.short).join(', ') }), onSelect: () => moveTo(c) } : { label: laneWord(c), checked: c === sp.column, onSelect: () => moveTo(c) }; });
  const teamLink = () => (t ? <a class="link" href={href(`/p/${project.id}/team/${t.id}`)}>{teamName(t)}</a> : null);
  const depLinks = () => deps.map((d, n) => <>{n > 0 && ', '}<a class="link" href={href(`/p/${project.id}/sprint/${d.id}`)}>{d.label}</a></>);
  const none = <span class="muted">{tx('project.sprint_page.none')}</span>;
  const counts = real ? work.sprintCounts(sp.id) : undefined;
  const facts: [string, ComponentChildren][] = real ? [
    [tx('project.sprint_actions.status'), laneWord(sp.column)], [tx('project.sprint_actions.phase'), stageWord(sp.phase)], [tx('project.sprint_actions.priority'), serverPriority(sp.priority)], [tx('project.sprint_actions.epic'), epic ? epic.name : none],
    [tx('board.team.team'), teamLink() || none], [tx('project.sprint_page.depends_on'), deps.length ? depLinks() : none],
    [tx('board.sprint.points'), counts?.pointsTotal ? tx('project.table_view.done_of_total', { done: counts.pointsDone, total: counts.pointsTotal }) : none],
  ] : [...(live.on ? [[tx('project.sprint_actions.status'), laneWord(sp.column)] as [string, ComponentChildren]] : []), [tx('project.sprint_actions.phase'), stageWord(sp.phase)], [tx('project.sprint_actions.priority'), sp.priority ? priorityWord(sp.priority) : none], [tx('project.sprint_actions.epic'), epic ? epic.name : none], [tx('project.sprint_actions.team'), teamLink() || none], [tx('project.sprint_page.depends_on'), deps.length ? depLinks() : none]];
  const nextFor = () => <span class="tk-gate-for">
    <span class="muted">{tx('project.sprint_page.before_next', { next: next && laneWord(next) })}</span>
    <span class="muted num">{tx('project.sprint_page.met_of_needs', { met: needs.filter((n) => n.met).length, needs: needs.length })}</span>
  </span>;
  const needList = () => needs.length > 0 && <ul class="tk-needs" aria-label={tx('project.sprint_page.requirements_for_next', { next: String(next) })}>
    {needs.map((n, i) => <li key={i} class={cx(n.met && 'met')}>
    <Icon name={n.met ? 'circle-check' : 'clock'} size={14} title={n.met ? tx('project.sprint_page.met') : tx('project.sprint_page.not_met')} />
    <span title={n.sprint ? tx('project.sprint_page.name_now_in_column', { name: n.sprint.name, column: n.sprint.column }) : ''}>
      {n.sprint && <><span class="mono">{n.sprint.label}</span> </>}
      {n.met ? n.text : n.lack}
    </span>
  </li>)}
  </ul>;
  // The owner makes any move of the sprint's workflow from its present phase. The menu names each phase it can enter.
  // A move past an unmet gate asks first, names the gate, and then overrides it, as on Status → Overview.
  const serverMove = (m: work.SprintMove) => {
    if (m.met) { void work.moveSprint(sp.id, m.to); return; }
    act.confirm({ title: tx('board.status.move_sprint_to', { label: sp.label, phase: m.name }), lost: [m.sentence || tx('board.status.gate_not_met')],
      action: tx('board.status.move_past_the_gate'), danger: false, onConfirm: () => { void work.moveSprint(sp.id, m.to, true); } });
  };
  const moveItems = () => work.movesOf(sp).map((m) => ({ label: m.name, sub: m.column, ...(!m.met && { hint: tx('board.status.gate_not_met') }), onSelect: () => serverMove(m) }));
  // The gates of the sprint's next moves: met, or the server's sentence of what the move still needs.
  const gates = real ? work.movesOf(sp) : [];
  const gateList = () => gates.length > 0 && <ul class="tk-needs" aria-label={tx('board.status.next_moves')}>
    {gates.map((m) => <li key={m.to} class={cx(m.met && 'met')}>
      <Icon name={m.met ? 'circle-check' : 'clock'} size={14} title={m.met ? tx('project.sprint_page.met') : tx('project.sprint_page.not_met')} />
      <span><b>{m.name}</b> {m.met ? tx('board.status.gate_met') : m.sentence || tx('board.status.gate_not_met')}</span>
    </li>)}
  </ul>;
  const moving = real && work.workBusy('sprint:' + sp.id);
  const statusButton = () => real
    ? <Menu class="btn tk-status" width={260} label={tx('board.sprint.move_from_phase', { phase: sp.phase })} disabled={moving || !work.movesOf(sp).length}
      trigger={<><span>{sp.phase}</span><Icon name="chevron-down" size={14} /></>} items={moveItems} />
    : <Menu class="btn tk-status" width={260} label={tx('project.sprint_page.status_column_move_to_another_lane', { column: laneWord(sp.column) })} trigger={<><span>{laneWord(sp.column)}</span><Icon name="chevron-down" size={14} /></>} items={laneItems} />;
  // The statements of the end result that this sprint delivers, by their numbers.
  const result = s.workflow?.[project.id]?.result.statements || [];
  const delivers = (sp.statements || []).map((n) => ({ n, text: result[n - 1]?.text || '', state: result[n - 1]?.state || 'open' })).filter((x) => x.text);
  return <div class="tk">
    <div class="tk-main">
      <header class="tk-head">
        <div class="tk-titlerow">
          {/* Back returns to the view the owner came from. With none, the arrow opens the board. */}
          <Back path={`/p/${project.id}/sprint`} or={<a class="icon-btn" href={href(`/p/${project.id}/board`)} aria-label={tx('project.sprint_page.back_to_the_board')} data-tip={tx('project.sprint_page.board')}>
            <Icon name="arrow-left" size={16} />
          </a>} />
          <span class="tag">{sp.label}</span>
          <h1 class="tk-name">{sp.name}</h1>
          {sp.fix && <span class="badge info">{tx('project.sprint_page.fix_sprint')}</span>}
        </div>
        <div class="tk-narrow tk-statusline">
          {(live.on || real) && <span class="tk-now">{laneWord(sp.column)}</span>}
          <span>{sp.phase}</span>
          {sp.priority && <span>{tx('project.sprint_page.priority', { priority: priorityWord(sp.priority) })}</span>}
          {epic && <span>{epic.name}</span>}
          {teamLink()}
          {deps.length > 0 && <span>{tx('project.sprint_page.after_dep_links', { dep_links: depLinks() })}</span>}
        </div>
        <p class="tk-narrow tk-goal">{sp.goal}</p>
        {!live.on && <div class="tk-narrow tk-gate">{statusButton()}{needs.length > 0 && <div class="tk-gate-what">{nextFor()}{needList()}</div>}{gates.length > 0 && <div class="tk-gate-what">{gateList()}</div>}</div>}
        {real && sp.fix && wire?.fixReason && <p class="tk-narrow muted">{wire.fixReason}</p>}
      </header>
      <div class="tabrow tk-tabrow">
        <div class="tk-tabs" role="tablist" aria-label={tx('project.sprint_page.parts_of_the_sprint')} onKeyDown={tabKey}>
          {tabs.map(([id, label, n]) => <button key={id} type="button" role="tab" class="tab" aria-selected={cur === id} tabindex={cur === id ? 0 : -1} onClick={() => setTab(id)}>
          {label}
          {n != null && <span class={cx('count', id === 'requests' && 'warn')}>{n}</span>}
        </button>)}
        </div>
        <span class="grow" />
        {cur === 'tasks' && pr.total > 0 && <span class="muted num tk-tabmeta">{tx('project.sprint_page.done_of_total_done', { done: pr.done, total: pr.total })}</span>}
        {cur === 'tasks' && !open && !done && <button type="button" class="btn" aria-expanded={adding} onClick={() => setAdding(!adding)}>
          <Icon name="plus" size={13} />
          {tx('project.sprint_page.add_task')}
        </button>}
        {cur === 'plan' && real && wire?.planPath && <span class="mono muted truncate tk-tabmeta">{wire.planPath}</span>}
        {cur === 'plan' && !real && sp.plan && <>
          <span class="mono muted truncate tk-tabmeta">{sp.plan.file}</span>
          <span class="badge" title={tx('project.sprint_page.written_by', { by: sp.plan.by })}>{sp.plan.state}</span>
        </>}
      </div>
      <div class={cx('tk-pane', cur === 'plan' && !real && sp.plan && 'framed')} data-space-waive="empty-pane" role="tabpanel" aria-label={tabs.find(([id]) => id === cur)![1]}>
        {cur === 'requests' && <div class="tk-pad">
          <div class="stack tk-reqs">
            {reqs.map((r) => isServerRequest(r)
              ? <ServerRequestCard key={r.id} s={s} r={r} openThread={threadRouteForRequest(s, r)} />
              : <RequestBlock key={r.id} s={s} request={r} openThread={() => act.openSidePanel(r.agent, r.id)} />)}
          </div>
        </div>}
        {open && <div class="tk-pad">{real ? <ServerTaskDoc s={s} project={project} t={open} onClose={() => setTab('tasks')} /> : <TaskDoc s={s} project={project} t={open} onClose={() => setTab('tasks')} />}</div>}
        {cur === 'tasks' && !open && <div class="tk-pad tasks">
          {adding && real && <AddTaskForm sprintId={sp.id} onDone={() => setAdding(false)} />}
          {adding && !real && <form class="row tk-add" onSubmit={add}>
            <input class="input" autofocus placeholder={tx('project.sprint_page.what_should_be_done')} value={title} onInput={(e) => setTitle(e.currentTarget.value)} aria-label={tx('project.sprint_page.task_title')} />
            <button type="submit" class="btn" disabled={!title.trim() || adds} aria-busy={adds}>{adds ? tx('project.sprint_page.adding') : tx('project.sprint_page.add')}</button>
            <button type="button" class="btn ghost" onClick={() => setAdding(false)}>{tx('project.sprint_page.cancel')}</button>
          </form>}
          <div class="tk-tablewrap" data-main>
            <table class="table tk-tasks">
              <thead>
                <tr>
                  <th class="tk-c-label">{tx('project.sprint_page.task')}</th>
                  <th>{tx('project.sprint_page.title')}</th>
                  <th class="tk-c-status">{tx('project.sprint_page.status')}</th>
                  <th class="tk-c-owner">{tx('project.sprint_page.owner')}</th>
                  <th class="num tk-wide tk-c-points">{tx('project.sprint_page.points')}</th>
                  <th class="tk-c-sec" aria-label={tx('project.sprint_page.part_of_the_plan')} />
                </tr>
              </thead>
              <tbody>
                {tasks.length === 0 && <tr class="tk-empty"><td colspan={6} class="muted" data-empty>{tx('project.sprint_page.no_tasks')}</td></tr>}
                {tasks.map((k) => { const o = k.owner ? agentOf(s, k.owner) : undefined; return <tr key={k.id} class="click" onClick={() => go(taskPath(k))}>
              <td class="mono tk-t-label">
                <a class="link" href={href(taskPath(k))} onClick={(e) => e.stopPropagation()}>{k.label}</a>
              </td>
              <td class="tk-t-title" title={k.title}>{k.title}</td>
              <td class="tk-t-status">{real ? <ServerTaskWord t={k} /> : <TaskWord t={k} />}</td>
              <td class="tk-t-owner">
                {o ? <span class="row tk-owner" title={o.name}>
                <Avatar agent={o} s={s} size="sm" />
                <span class="tk-wide tk-oname">{o.name}</span>
                {real && work.wireTask(k.id)?.holderEnded && <small class="muted">{tx('board.task.holder_ended')}</small>}
              </span> : <span class="faint">
                <span class="tk-wide tk-oname">{tx('project.sprint_page.unassigned')}</span>
                <span class="tk-tight" aria-label={tx('project.sprint_page.unassigned')}>–</span>
              </span>}
              </td>
              <td class="num muted tk-wide">{k.points}</td>
              <td class="tk-t-sec">
                {anchorOf(k) && <button type="button" class="icon-btn" aria-label={tx('project.sprint_page.show_label_in_the_plan_section', { label: k.label, section_name: String(k.sectionName) })} title={tx('project.sprint_page.in_the_plan_section_name', { section_name: String(k.sectionName) })} onClick={(e) => { e.stopPropagation(); toSection(k); }}>
                <Icon name="file-text" size={14} />
              </button>}
              </td>
            </tr>; })}
              </tbody>
            </table>
          </div>
        </div>}
        {cur === 'plan' && real && (wire?.plan ? <div class="tk-pad">{parts.map((part, i) => <div key={i}>
          {part.heading && <h3 id={planPartId(sp.id, i)} tabindex={-1}>{part.heading}</h3>}
          {part.body && <pre class="tk-plan-text" style="white-space:pre-wrap;font-family:inherit">{part.body}</pre>}
        </div>)}</div>
          : <div class="tk-pad"><p class="tk-none muted" data-empty>{wire?.planPath ? tx('board.sprint.plan_in_file', { path: wire.planPath }) : tx('project.sprint_page.no_plan')}</p></div>)}
        {cur === 'plan' && !real && (sp.plan ? <iframe ref={frame} class="tk-frame" src={sp.plan.src} title={tx('project.sprint_page.plan_for_label', { label: sp.label })} onLoad={onPlan} /> : <div class="tk-pad"><p class="tk-none muted" data-empty>{tx('project.sprint_page.no_plan')}</p></div>)}
      </div>
    </div>
    {open ? <nav class="tk-side tk-list" aria-label={tx('project.sprint_page.tasks_of_this_sprint')}>
      <ul>
        {tasks.map((k) => <li key={k.id}>
          <a class="qv-row" aria-current={k.id === open.id ? 'page' : undefined} href={href(taskPath(k))}>
            <span class="qv-t">{k.title}</span>
            <span class="qv-m"><span class="mono">{k.label}</span><span class={cx('truncate', k.state === 'blocked' && 'warn-text')}>{real ? serverTaskWord(k.state) : k.state === 'blocked' ? BLOCKED_BY[k.blockedBy!] || tx('project.sprint_page.blocked') : TASK_STATES[k.state]}</span></span>
          </a>
        </li>)}
      </ul>
    </nav> : <aside class="tk-side" data-space-waive="empty-pane" aria-label={tx('project.sprint_page.about_this_sprint')}>
      {!live.on && <div class="tk-next">{statusButton()}{needs.length > 0 && nextFor()}{needList()}{gateList()}</div>}
      <div class="tk-about"><span class="muted">{tx('project.sprint_page.goal')}</span><p>{sp.goal}</p></div>
      {delivers.length > 0 && <div class="tk-about">
        <span class="muted">{tx('project.sprint_page.statements')}</span>
        <ul class="tk-states" aria-label={tx('project.sprint_page.statements_of_the_end_result_that')}>
          {delivers.map((x) => <li key={x.n}>
            <a href={href(`/p/${project.id}/end-result`)}>
              <span class="num faint">{x.n}</span>
              <span>{x.text} <small class={x.state === 'holds' ? 'success-text' : x.state === 'review' ? 'info' : 'muted'}>{STATEMENT_WORD[x.state] || tx('project.sprint_page.not_started')}</small></span>
            </a>
          </li>)}
        </ul>
      </div>}
      <dl class="tk-facts">{facts.map(([k, v]) => <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}</dl>
      {real && !!wire?.outputs.length && <div class="tk-about">
        <span class="muted">{tx('board.sprint.outputs')}</span>
        <ul class="tk-proof" aria-label={tx('board.sprint.outputs')}>
          {wire.outputs.map((o, i) => <li key={i}>
            <span><b>{work.phaseName(sp.project, o.phaseId)}</b> {o.text}{o.url && <> <a class="link" href={o.url} target="_blank" rel="noreferrer">{o.url}</a></>}</span>
          </li>)}
        </ul>
      </div>}
      {sp.evidence && <div class="tk-about">
        <span class="muted">{tx('project.sprint_page.evidence')}</span>
        <ul class="tk-proof" aria-label={tx('project.sprint_page.evidence')}>
          {Object.values(sp.evidence).map((e) => <li><Icon name="circle-check" size={14} class="success-text" /><span>{e}</span></li>)}
        </ul>
      </div>}
    </aside>}
  </div>;
}

// ---- task page ------------------------------------------------------------------
/** One task in full. It is shown inside the Tasks tab of its sprint. */
function TaskDoc({ s, project, t, onClose }: { s: State; project: Project; t: Task; onClose: () => void }) {
  const now = useNow(); const taskId = t.id;
  useEffect(() => { if (live.on && t.worktreeId) void board.loadTask(project, t); }, [taskId, t.worktreeId, s.boardRevision]);
  const detail = live.on ? s.taskDetails?.[taskId] : t;
  const files: string[] = detail?.files || [], history: TaskEvent[] = detail?.history || [];
  const o = t.owner ? agentOf(s, t.owner) : undefined; const team = t.team ? teamOf(s, t.team) : undefined; const reqs = requestsOfTask(s, t.id);
  return <article class="tkd" aria-labelledby={'tkd-' + t.id}>
    <header class="tkd-head">
      <span class="tag">{t.label}</span>
      <h2 class="tkd-title" id={'tkd-' + t.id}>{t.title}</h2>
      {o && <a class="btn" href={href(routeForAgent(s, o))}>
        <Icon name="message-square" size={14} />
        {tx('project.task_doc.message_name', { name: o.name })}
      </a>}
      <button type="button" class="icon-btn" aria-label={tx('project.task_doc.close_the_task')} data-tip={tx('project.task_doc.all_tasks')} onClick={onClose}><Icon name="x" size={15} /></button>
    </header>
    <p class="status-line">
      <TaskState t={t} />
      <span>{t.points == null ? '' : tx('project.task_doc.points', { points: t.points })}</span>
    </p>
    {reqs.length > 0 && <div class="stack">
      {reqs.map((r) => <RequestBlock key={r.id} s={s} request={r} openThread={() => act.openSidePanel(r.agent, r.id)} />)}
    </div>}
    <dl class="dl facts">
      <dt>{tx('project.task_doc.owner')}</dt>
      <dd>{o ? <AgentLine s={s} agent={o} /> : <span class="muted">{tx('project.task_doc.unassigned')}</span>}</dd>
      <dt>{tx('project.task_doc.team')}</dt>
      <dd>
        {team ? <a class="link" href={href(`/p/${project.id}/team/${team.id}`)}>{teamName(team)}</a> : <span class="muted">{tx('project.task_doc.none')}</span>}
      </dd>
      <dt>{tx('project.task_doc.worktree')}</dt>
      <dd class="mono truncate-start" title={live.on ? detail?.branch || '' : team ? team.branch : project.branch}>
        {live.on ? detail?.branch || '' : team ? team.branch : project.branch}
      </dd>
      {o && o.activity && <><dt>{tx('project.task_doc.doing_now')}</dt><dd>{o.activity}</dd></>}
    </dl>
    {live.on && detail?.folder && <p class="mono muted">{detail.folder}</p>}
    {live.on && board.busy('read-task:' + taskId) && <p class="muted" role="status">{tx('project.task_doc.loading_task_details')}</p>}
    <div class="section-head" style="margin-top:var(--gap-group)">
      <h2>{tx('project.task_doc.changed_files')}</h2>
      <span class="grow" />
      {files.length > 0 && <a class="link" href={href(`/p/${project.id}/git`)}>{tx('project.task_doc.open_in_git')}</a>}
    </div>
    {files.length ? <ul class="file-list">
      {files.map((f) => <li key={f}><Icon name="file-code" size={14} class="faint" /><span class="mono truncate-start">{f}</span></li>)}
    </ul> : <p class="muted">{tx('project.task_doc.no_changed_files')}</p>}
    <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('project.task_doc.work_and_handoff')}</h2></div>
    {history.length ? <ol class="timeline">
      {history.map((h, i) => { const w = h.who === 'owner' ? null : agentOf(s, h.who);
      return <li key={i}>
        <time>{dayLabel(h.ts, now) === 'Today' ? clock(h.ts) : dayLabel(h.ts, now) + ' ' + clock(h.ts)}</time>
        <span><b>{w ? w.name : live.on ? '' : tx('project.task_doc.you')}</b> {h.text}</span>
      </li>; })}
    </ol>
      : <p class="muted">{tx('project.task_doc.no_activity')}</p>}
  </article>;
}
// ---- the server's tasks ------------------------------------------------------------
// The server's task states are queued, claimed, review, blocked, done and dropped.
const SERVER_TASK_WORD: Record<string, string> = {
  queue: tx('board.task_state.queued'), active: tx('board.task_state.claimed'), review: tx('board.task_state.review'),
  blocked: tx('board.task_state.blocked'), done: tx('board.task_state.done'), dropped: tx('board.task_state.dropped'),
};
const serverTaskWord = (state: string): string => SERVER_TASK_WORD[state] || state;
function ServerTaskWord({ t }: { t: Task }) {
  return <span class={cx('tk-state', t.state === 'blocked' && 'warn-text', (t.state === 'done' || t.state === 'dropped') && 'muted')}>
    {t.state === 'done' && <Icon name="check" size={12} />}
    {serverTaskWord(t.state)}
  </span>;
}
const KIND_WORD: Record<number, string> = {
  [TaskKind.BUILD]: tx('board.kind.build'), [TaskKind.TESTS]: tx('board.kind.tests'), [TaskKind.REVIEW]: tx('board.kind.review'), [TaskKind.OTHER]: tx('board.kind.other'),
};
const COMPLEXITY_WORD: Record<number, string> = {
  [WorkerComplexity.LOW]: tx('board.complexity.low'), [WorkerComplexity.MEDIUM]: tx('board.complexity.medium'), [WorkerComplexity.HIGH]: tx('board.complexity.high'),
};
const OUTCOME_WORD: Record<number, string> = {
  [TaskOutcome.COMPLETE]: tx('board.outcome.complete'), [TaskOutcome.BLOCKED]: tx('board.outcome.blocked'), [TaskOutcome.HANDOFF]: tx('board.outcome.handoff'),
};
const EVENT_WORD: Record<number, string> = {
  [TaskEventKind.ADDED]: tx('board.event.added'), [TaskEventKind.EDITED]: tx('board.event.edited'), [TaskEventKind.CLAIMED]: tx('board.event.claimed'),
  [TaskEventKind.ASSIGNED]: tx('board.event.assigned'), [TaskEventKind.HOLDER_ENDED]: tx('board.event.holder_ended'),
  [TaskEventKind.DROPPED]: tx('board.event.dropped'), [TaskEventKind.REVIEWED]: tx('board.event.reviewed'),
};
/** One line of a task's history: who, what, on which harness, model and effort, and the note. */
function TaskEventLine({ s, e, commitLink }: { s: State; e: WireTask['history'][number]; commitLink?: string }) {
  const agent = e.agentId ? agentOf(s, e.agentId) : undefined;
  const who = e.byOwner ? tx('project.task_doc.you') : e.agentId ? agent?.name || tx('board.event.an_agent') : tx('board.event.lgtm_studio');
  const what = e.kind === TaskEventKind.FINISHED ? tx('board.event.finished', { outcome: e.outcome ? OUTCOME_WORD[e.outcome] || '' : '' }) : EVENT_WORD[e.kind] || '';
  const runs = [e.harness && (HARNESSES[e.harness]?.name || e.harness), e.modelId, e.effortId].filter(Boolean).join(' · ');
  return <span>
    <b>{who}</b> {what}
    {runs && <> {tx('board.event.on_runs', { runs })}</>}
    {e.commit && <> {commitLink ? <a class="link mono" href={commitLink} title={e.commit}>{e.commit.slice(0, 12)}</a>
      : <span class="mono">{e.commit.slice(0, 12)}</span>}</>}
    {e.note && <span class="muted"> {e.note}</span>}
  </span>;
}
/** One task of the server in full: its brief, its checks, its holder, its outcome and its history. */
function ServerTaskDoc({ s, project, t, onClose }: { s: State; project: Project; t: Task; onClose: () => void }) {
  const now = useNow(); const w = work.wireTask(t.id);
  if (!w) return null;
  const o = t.owner ? agentOf(s, t.owner) : undefined;
  const files = co.filesOffered(); const git = co.gitOffered();
  const checkouts = (files || git) && (w.filesChanged.length || w.commit || w.history.some((e) => e.commit))
    ? co.ordered(co.placeView({ projectId: project.id }).checkouts) : [];
  const base = `/p/${project.id}`;
  const checkout = (agentId: string | undefined) => {
    const team = agentOf(s, agentId)?.team;
    return co.refKey((checkouts.find((c) => !!agentId && c.agentId === agentId)
      ?? checkouts.find((c) => !!team && c.kind === co.CheckoutKind.TEAM && agentOf(s, c.agentId)?.team === team)
      ?? checkouts.find((c) => c.kind === co.CheckoutKind.PROJECT)
      ?? checkouts.find((c) => c.kind === co.CheckoutKind.MAIN))?.ref);
  };
  // The holder may have handed back the task or changed after the last finish.
  const finish = w.history.findLast((e) => e.kind === TaskEventKind.FINISHED);
  const changedKey = checkout(finish?.agentId ?? w.holderAgentId);
  const commitLink = (hash: string | undefined, key: string) => git && key && hash ? href(co.commitPath(base, key, hash)) : '';
  const none = <span class="muted">{tx('board.task.none')}</span>;
  const deps = w.dependsOnTaskIds.map((id) => byId(s.tasks, id) || { id, label: id, title: '' });
  const when = (ms: number) => (dayLabel(ms, now) === 'Today' ? clock(ms) : tx('project.time.day_and_clock', { day: dayLabel(ms, now), time: clock(ms) }));
  const list = (paths: string[], key = '') => paths.length ? <ul class="file-list">
    {paths.map((f) => <li key={f}><Icon name="file-code" size={14} class="faint" />
      {files && key ? <a class="link mono truncate-start" href={href(co.filePath(base, key, f))}>{f}</a>
        : <span class="mono truncate-start">{f}</span>}
    </li>)}
  </ul> : none;
  const latestCommit = commitLink(w.commit, changedKey);
  return <article class="tkd" aria-labelledby={'tkd-' + t.id}>
    <header class="tkd-head">
      <span class="tag">{t.label}</span>
      <h2 class="tkd-title" id={'tkd-' + t.id}>{t.title}</h2>
      {o && <a class="btn" href={href(routeForAgent(s, o))}>
        <Icon name="message-square" size={14} />
        {tx('project.task_doc.message_name', { name: o.name })}
      </a>}
      <button type="button" class="icon-btn" aria-label={tx('project.task_doc.close_the_task')} data-tip={tx('project.task_doc.all_tasks')} onClick={onClose}><Icon name="x" size={15} /></button>
    </header>
    <p class="status-line">
      <ServerTaskWord t={t} />
      <span>{KIND_WORD[w.kind] || ''}</span>
      <span>{tx('project.task_doc.points', { points: w.points })}</span>
      {COMPLEXITY_WORD[w.complexity] && <span>{tx('board.task.complexity', { complexity: COMPLEXITY_WORD[w.complexity] })}</span>}
    </p>
    <p style="white-space:pre-wrap">{w.brief}</p>
    <dl class="dl facts">
      <dt>{tx('board.task.holder')}</dt>
      <dd>{o ? <><AgentLine s={s} agent={o} />{w.holderEnded && <small class="muted"> {tx('board.task.holder_ended')}</small>}</> : w.holderAgentId || none}</dd>
      <dt>{tx('board.task.depends_on')}</dt>
      <dd>{deps.length ? deps.map((d, i) => <>{i > 0 && ', '}{'sprint' in d ? <a class="link mono" href={href(taskPath(d))}>{d.label}</a> : <span class="mono">{d.label}</span>}</>) : none}</dd>
      <dt>{tx('board.task.done_when')}</dt>
      <dd style="white-space:pre-wrap">{w.doneWhen || none}</dd>
      {w.planSection && <><dt>{tx('board.task.plan_section')}</dt><dd>{w.planSection}</dd></>}
    </dl>
    <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('board.task.files')}</h2></div>
    {list(w.files)}
    {w.outcome != null && w.outcome !== TaskOutcome.UNSPECIFIED && <>
      <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('board.task.outcome', { outcome: OUTCOME_WORD[w.outcome] || '' })}</h2></div>
      {w.summary && <p style="white-space:pre-wrap">{w.summary}</p>}
      <dl class="dl facts">
        <dt>{tx('board.task.commit')}</dt>
        <dd class="mono">{latestCommit ? <a class="link" href={latestCommit}>{w.commit}</a> : w.commit || none}</dd>
        <dt>{tx('board.task.files_changed')}</dt>
        <dd>{list(w.filesChanged, changedKey)}</dd>
      </dl>
    </>}
    {w.handoffNote && <>
      <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('board.task.handoff_note')}</h2></div>
      <p style="white-space:pre-wrap">{w.handoffNote}</p>
    </>}
    <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('board.task.history')}</h2></div>
    {w.history.length ? <ol class="timeline" aria-label={tx('board.task.history')}>
      {w.history.map((e, i) => <li key={i}>
        <time>{e.at ? when(timestampMs(e.at)) : ''}</time>
        <TaskEventLine s={s} e={e} commitLink={commitLink(e.commit, checkout(e.agentId))} />
      </li>)}
    </ol> : <p class="muted">{tx('project.task_doc.no_activity')}</p>}
  </article>;
}
/** The owner adds a task to a sprint. The server tells the lead. */
function AddTaskForm({ sprintId, onDone }: { sprintId: Id; onDone: () => void }) {
  const [title, setTitle] = useState(''); const [brief, setBrief] = useState(''); const [doneWhen, setDoneWhen] = useState('');
  const [kind, setKind] = useState<TaskKind>(TaskKind.BUILD); const [complexity, setComplexity] = useState<WorkerComplexity>(WorkerComplexity.MEDIUM);
  const [points, setPoints] = useState('1');
  const busy = work.workBusy('add:' + sprintId); const n = Number(points);
  const ok = !!title.trim() && !!brief.trim() && points.trim() !== '' && Number.isInteger(n) && n >= 0 && n <= 100;
  const submit = async (e: Event) => {
    e.preventDefault();
    if (!ok || busy) return;
    const label = await work.addTask(sprintId, { title: title.trim(), brief: brief.trim(), doneWhen: doneWhen.trim(), kind, complexity, points: n });
    if (!label) return;
    act.toast(tx('project.sprint_page.task_added_the_project_lead_was'));
    onDone();
  };
  return <form class="stack tk-add" onSubmit={submit} aria-label={tx('board.add_task.new_task')}>
    <input class="input" autofocus placeholder={tx('project.sprint_page.what_should_be_done')} value={title} onInput={(e) => setTitle(e.currentTarget.value)} aria-label={tx('project.sprint_page.task_title')} />
    <textarea class="input" rows={4} value={brief} onInput={(e) => setBrief(e.currentTarget.value)} aria-label={tx('board.add_task.brief')} placeholder={tx('board.add_task.brief')} />
    <textarea class="input" rows={2} value={doneWhen} onInput={(e) => setDoneWhen(e.currentTarget.value)} aria-label={tx('board.add_task.done_when')} placeholder={tx('board.add_task.done_when')} />
    <div class="row" style="gap:8px;flex-wrap:wrap">
      <label class="row" style="gap:6px"><span class="muted">{tx('board.add_task.kind')}</span>
        <select class="input" value={kind} onChange={(e) => setKind(Number(e.currentTarget.value) as TaskKind)}>
          {Object.entries(KIND_WORD).map(([k, word]) => <option key={k} value={k}>{word}</option>)}
        </select>
      </label>
      <label class="row" style="gap:6px"><span class="muted">{tx('board.add_task.complexity')}</span>
        <select class="input" value={complexity} onChange={(e) => setComplexity(Number(e.currentTarget.value) as WorkerComplexity)}>
          {Object.entries(COMPLEXITY_WORD).map(([k, word]) => <option key={k} value={k}>{word}</option>)}
        </select>
      </label>
      <label class="row" style="gap:6px"><span class="muted">{tx('board.add_task.points')}</span>
        <input class="input num" type="number" min={0} max={100} step={1} style="width:5.5em" value={points} onInput={(e) => setPoints(e.currentTarget.value)} />
      </label>
      <span class="grow" />
      <button type="submit" class="btn" disabled={!ok || busy} aria-busy={busy}>{busy ? tx('project.sprint_page.adding') : tx('project.sprint_page.add')}</button>
      <button type="button" class="btn ghost" onClick={onDone}>{tx('project.sprint_page.cancel')}</button>
    </div>
  </form>;
}
/** The old address of a task. A task that exists moves to its sprint, so only a missing task is shown here. */
export function TaskPage({ project }: { s: State; project: Project; taskId: Id }) {
  return <div class="page">
    <Empty title={tx('project.task_page.this_task_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/board`)}>{tx('project.task_page.back_to_the_board')}</a>
    </Empty>
  </div>;
}

// ---- team page ------------------------------------------------------------------
// What one agent is doing, beside its conversation: what it works on, what it changed, and its tasks.
// A team lead shows its team in place of the changes.
export function AgentPage({ s, project, agent: a }: { s: State; project: Project; agent: Agent }) {
  const server = s.server.agentMode && work.workOffered();
  work.useBoard(s, server ? { projectId: project.id } : null);
  work.useTeams(s, server ? project.id : null);
  const team = a.team ? teamOf(s, a.team) as ReturnType<typeof teamOf> | undefined : undefined; const lead = a.role === 'team-lead';
  const task = s.server.agentMode
    ? s.tasks.find((x) => x.owner === a.id && x.project === a.project && x.state === 'active')
    : a.task ? s.tasks.find((x) => x.label === a.task && x.project === a.project) : undefined;
  const sprint = task && byId(s.sprints, task.sprint);
  const teamSprints = server && lead && team ? new Set(work.sprintsOfProject(project.id).filter((sp) => sp.teamId === team.id).map((sp) => sp.id)) : null;
  const tasks = teamSprints ? s.tasks.filter((t) => teamSprints.has(t.sprint)) : lead && team ? tasksOfTeam(s, team.id) : s.tasks.filter((t) => t.owner === a.id);
  const members = lead && team ? agentsOfTeam(s, team.id).filter((x) => x.id !== a.id) : [];
  const ch = lead && team ? s.channels.find((c) => c.team === team.id) : undefined;
  // The conversation beside this page names the agent, its team and its state, and it holds the agent's
  // open request. The page does not say them again. A narrow window shows one of the two, so there the page names the agent.
  const alone = useMedia('(max-width: 1100px)');
  return <div class="page agp" data-main>
    {alone && <h2 class="agp-who"><Avatar agent={a} s={s} size="sm" /><span>{a.name}</span>{team && !s.server.agentMode && <span class="muted">{teamName(team)}</span>}</h2>}
    <p class="agp-facts muted">
      {team && s.server.agentMode && <a class="link" href={href(`/p/${project.id}/team/${team.id}`)}>{teamName(team)}</a>}
      <span>{HARNESSES[a.harness]?.name || a.harness} · {a.model}{a.effort ? ' · ' + a.effort : ''}</span>
      <span class={cx('num', a.context >= CONTEXT_WARN_PERCENT && 'warn-text')}>{tx('project.agent_page.context', { context: a.context })}</span>
      <span class="num">{tx('project.agent_page.count_turns', { count: a.turns })}</span>
      {team && <span class="mono">{team.branch}</span>}
    </p>
    <div class="section-head"><h2>{tx('project.agent_page.working_on')}</h2></div>
    {task ? <a class="agp-now" href={href(taskPath(task))}>
      <span class="tag">{task.label}</span>
      <span class="what">
        <b>{task.title}</b>
        <small class="muted">{a.activity}</small>
      </span>
      {sprint && <span class="muted where">{sprint.label} {sprint.name}</span>}
      <Icon name="chevron-right" size={14} />
    </a> : <p class="muted agp-none" data-empty>{a.activity || (s.server.agentMode && a.task) || tx('project.agent_page.no_task')}</p>}
    {(!lead || s.server.agentMode) && <AgentChanges s={s} agent={a} taskFiles={task ? task.files : []} project={project} />}
    {members.length > 0 && <>
      <div class="section-head">
        <h2>{tx('project.agent_page.team')}</h2>
        <span class="count">{members.length}</span>
        <span class="grow" />
        {ch && <a class="btn sm" href={href(`/p/${project.id}/message-board/${ch.id}`)}><Icon name="hash" size={14} />{tx('project.agent_page.team_channel')}</a>}
      </div>
      <ul class="agp-team">
        {members.map((m) => { const ms = agentStatus(s, m); return <li key={m.id}>
          <a href={href(routeForAgent(s, m))}>
            <Avatar agent={m} s={s} size="sm" />
            <b>{m.name}</b>
            <span class={cx('truncate', ms.tone === 'warn' ? 'warn-text' : 'muted')}>{m.activity || ms.word}</span>
            <Icon name="chevron-right" size={14} />
          </a>
        </li>; })}
      </ul>
    </>}
    <div class="section-head"><h2>{lead ? tx('project.agent_page.tasks_of_the_team') : tx('project.agent_page.tasks')}</h2><span class="count">{tasks.length}</span></div>
    <div class="table-wrap">
      {tasks.length ? <TaskTable s={s} tasks={tasks} wrap /> : <p class="muted agp-none" data-empty>{tx('project.agent_page.no_tasks')}</p>}
    </div>
  </div>;
}

export function TeamPage({ s, project, teamId }: { s: State; project: Project; teamId: Id }) {
  const t = teamOf(s, teamId) as ReturnType<typeof teamOf> | undefined;
  const memberIds = agentsOfTeam(s, teamId).map((a) => a.id).join(',');
  useEffect(() => { if (live.on && memberIds) void board.loadAgents(memberIds.split(',')); }, [teamId, memberIds, s.boardRevision]);
  if (!t) return <div class="page">
    <Empty title={tx('project.team_page.this_team_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/board`)}>{tx('project.team_page.back_to_the_board')}</a>
    </Empty>
  </div>;
  const ags = agentsOfTeam(s, t.id); const tasks = tasksOfTeam(s, t.id); const ch = s.channels.find((c) => c.team === t.id);
  return <div class="page">
    <Back path={`/p/${project.id}/team`} class="page-back" />
    <div class="page-head">
      <h1 class="page-title">{teamName(t)}</h1>
      <span class="sub mono">{t.branch}</span>
      <span class="grow" />
      {ch && <a class="btn" href={href(`/p/${project.id}/message-board/${ch.id}`)}><Icon name="hash" size={14} />{tx('project.team_page.team_channel')}</a>}
      <a class="btn" href={href(`/p/${project.id}/git`)}><Icon name="git-branch" size={14} />{tx('project.team_page.git')}</a>
    </div>
    <div class="section-head"><h2>{tx('project.team_page.agents')}</h2><span class="count">{ags.length}</span></div>
    <div class="table-wrap">
      <table class="table">
        <thead>
          <tr><th>{tx('project.team_page.role')}</th><th>{tx('project.team_page.status')}</th><th>{tx('project.team_page.doing_now')}</th><th>{tx('project.team_page.task')}</th><th>{tx('project.team_page.harness_and_model')}</th><th class="num">{tx('project.team_page.context')}</th></tr>
        </thead>
        <tbody>
          {ags.map((a) => { const st = agentStatus(s, a); const task = a.task ? s.tasks.find((x) => x.label === a.task && x.project === a.project) : undefined;
        return <tr key={a.id} class={cx('click', st.tone === 'warn' && 's-warn', st.tone === 'error' && 's-error')} onClick={() => go(routeForAgent(s, a))}>
          <td class="state-cell">
            <span class="row" style="gap:8px">
              <Avatar agent={a} s={s} size="sm" />
              <a href={href(routeForAgent(s, a))} style="font-weight:var(--weight-medium)" onClick={(e) => e.stopPropagation()}>{a.name}</a>
            </span>
          </td>
          <td><StateWord status={st} /></td>
          <td class="muted truncate" style="max-width:340px">{a.activity || '—'}</td>
          <td>
            {task ? <a class="mono" href={href(taskPath(task))} onClick={(e) => e.stopPropagation()}>{task.label}</a> : <span class="faint">—</span>}
          </td>
          <td class="muted">
            {HARNESSES[a.harness]?.name || a.harness}
            {' · '}
            {live.on ? s.boardAgents?.[a.id]?.models.find((m: { id: string; label?: string }) => m.id === a.model)?.label || a.model : a.model}
            {' · '}
            {live.on ? s.boardAgents?.[a.id]?.efforts.find((e: { id: string; label?: string }) => e.id === a.effort)?.label || a.effort : a.effort}
          </td>
          <td class={cx('num', a.context >= CONTEXT_WARN_PERCENT ? 'warn-text' : 'muted')}>
            {live.on ? (s.boardAgents?.[a.id]?.context == null ? '' : s.boardAgents[a.id].context + '%') : a.context + '%'}
          </td>
        </tr>; })}
        </tbody>
      </table>
    </div>
    <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('project.team_page.tasks')}</h2><span class="count">{tasks.length}</span></div>
    <div class="table-wrap" data-main><TaskTable s={s} tasks={tasks} showSprint={true} /></div>
  </div>;
}

// ---- the teams of a project on a server ---------------------------------------------
// The server sends each team with its lead, its branch and its sprints. The agents of a team are its
// lead and the workers that the lead started. A team lead that the website does not list yet is
// named from the agents watch.
const AGENT_STATE_WORD: Partial<Record<AgentState, string>> = {
  [AgentState.STARTING]: 'starting', [AgentState.WORKING]: 'working', [AgentState.IDLE]: 'idle', [AgentState.STOPPED]: 'stopped', [AgentState.FAILED]: 'failed',
};
const ENDED = new Set(['stopped', 'failed']);
interface TeamLead { name: string; state: string; agent: Agent | undefined }
function teamLeadOf(s: State, team: WireTeam): TeamLead {
  const known = s.agents.find((a) => a.id === team.leadAgentId);
  if (known) return { name: known.name, state: known.state, agent: known };
  const scope = captureSession();
  const raw = scope ? retainedAgent(scope, team.leadAgentId)?.agent : undefined;
  return { name: raw?.name ?? tx('board.team.agent_gone'), state: raw ? AGENT_STATE_WORD[raw.state] ?? '' : 'stopped', agent: undefined };
}
const startedBy = (a: Agent): string | undefined => (a as Agent & { startedByAgentId?: string }).startedByAgentId;
/** The agents of a team that the website lists: its lead and the workers that the lead started, or that name the team. */
const membersOf = (s: State, team: WireTeam): Agent[] =>
  s.agents.filter((a) => a.project === team.projectId && (a.id === team.leadAgentId || startedBy(a) === team.leadAgentId || a.team === team.id));
const tasksOfWireTeam = (team: WireTeam): WireTask[] =>
  work.tasksOfProject(team.projectId).filter((t) => team.sprintIds.includes(t.sprintId)).sort((a, b) => a.label.localeCompare(b.label, 'en', { numeric: true }));

/** Whether the owner may delete a team: not the project lead's own team, every agent ended, and no task queued or claimed. */
function deletable(s: State, project: Project, team: WireTeam): boolean {
  if (team.deleted || team.leadAgentId === project.lead) return false;
  if (!ENDED.has(teamLeadOf(s, team).state) || membersOf(s, team).some((a) => !ENDED.has(a.state))) return false;
  return !tasksOfWireTeam(team).some((t) => t.state === work.TaskState.QUEUED || t.state === work.TaskState.CLAIMED);
}

/** The teams of a project on a server: each with its lead, branch, sprints and agents. */
export function ServerTeams({ s, project }: { s: State; project: Project }) {
  const offered = work.workOffered();
  work.useTeams(s, project.id);
  work.useBoard(s, offered ? { projectId: project.id } : null);
  if (offered && !work.teamsLoaded(project.id)) return <div class="page" aria-busy="true" />;
  const teams = work.teamsOfProject(project.id);
  return <div class="page" data-main>
    <div class="page-head"><h1 class="page-title">{tx('board.team.teams')}</h1><span class="count">{teams.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.team.teams')}>
        <thead><tr>
          <th>{tx('board.team.team')}</th><th>{tx('board.team.lead')}</th><th>{tx('board.team.branch')}</th>
          <th class="num">{tx('board.team.sprints')}</th><th class="num">{tx('board.team.agents')}</th>
        </tr></thead>
        <tbody>
          {teams.length === 0 ? <tr><td colspan={5} class="muted" data-empty>{tx('board.team.no_teams')}</td></tr>
          : teams.map((team) => { const lead = teamLeadOf(s, team);
            return <tr key={team.id} class={cx(team.deleted && 'muted')}>
              <td class="wrap">
                <a class="wf-strong" href={href(`/p/${project.id}/team/${team.id}`)}>{team.name}</a>
                {team.deleted && <span class="badge" style="margin-left:6px">{tx('board.team.deleted')}</span>}
              </td>
              <td class="wrap">{lead.name}</td>
              <td class="wrap mono">{team.branch ?? project.branch}</td>
              <td class="num">{team.sprintIds.length}</td>
              <td class="num">{Math.max(membersOf(s, team).length, 1)}</td>
            </tr>; })}
        </tbody>
      </table>
    </div>
  </div>;
}

/** One team of a project on a server: its lead, its branch, its sprints, its agents and its tasks. */
export function ServerTeamPage({ s, project, teamId }: { s: State; project: Project; teamId: Id }) {
  const offered = work.workOffered();
  work.useTeams(s, project.id);
  work.useBoard(s, offered ? { projectId: project.id } : null);
  if (offered && !work.teamsLoaded(project.id)) return <div class="page" aria-busy="true" />;
  const team = work.wireTeam(project.id, teamId);
  if (!team) return <div class="page">
    <Empty title={tx('project.team_page.this_team_does_not_exist')}>
      <a class="link" href={href(`/p/${project.id}/team`)}>{tx('board.team.all_teams')}</a>
    </Empty>
  </div>;
  const lead = teamLeadOf(s, team);
  const members = membersOf(s, team);
  const sprints = work.sprintsOfProject(project.id).filter((sp) => team.sprintIds.includes(sp.id));
  const tasks = tasksOfWireTeam(team);
  const own = team.leadAgentId === project.lead;
  const holder = (id: string | undefined) => (id && s.agents.find((a) => a.id === id)?.name) || '';
  return <div class="page" data-main>
    <Back path={`/p/${project.id}/team`} class="page-back" />
    <div class="page-head">
      <h1 class="page-title">{team.name}</h1>
      <span class="sub mono">{team.branch ?? project.branch}</span>
      {team.deleted && <span class="badge">{tx('board.team.deleted')}</span>}
      <span class="grow" />
      {lead.agent && <a class="btn" href={href(routeForAgent(s, lead.agent))}><Icon name="message-square" size={14} />{tx('board.team.open_the_lead')}</a>}
      {!own && !team.deleted && <button type="button" class="btn danger" disabled={!deletable(s, project, team) || work.workBusy('team:' + team.id)} onClick={() => void work.deleteTeam(team.id)}>
        <Icon name="trash-2" size={14} />{tx('board.team.delete_team')}
      </button>}
    </div>
    <p class="muted">{tx('board.team.led_by', { b: (children) => <b>{children}</b>, name: lead.name, state: lead.state ? workerStateWord({ state: lead.state }) : '' })}</p>
    <div class="section-head"><h2>{tx('board.team.sprints')}</h2><span class="count">{sprints.length}</span></div>
    {sprints.length === 0 ? <p class="muted" data-empty>{tx('board.team.no_sprints')}</p> : <ul class="wf-made">
      {sprints.map((sp) => <li key={sp.id}>
        <a class="wf-item" href={href(`/p/${project.id}/sprint/${sp.id}`)}>
          <Icon name="kanban" size={15} />
          <span class="lbl">{tx('board.team.sprint_line', { label: sp.label, name: sp.name })}</span>
          <span class="sub truncate">{work.phaseName(project.id, sp.phaseId)}</span>
        </a>
      </li>)}
    </ul>}
    <div class="section-head"><h2>{tx('board.team.agents')}</h2><span class="count">{members.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.team.agents_of_the_team')}>
        <thead><tr><th>{tx('board.team.agent')}</th><th>{tx('project.team_page.status')}</th><th>{tx('project.team_page.task')}</th><th>{tx('project.team_page.harness_and_model')}</th></tr></thead>
        <tbody>
          {members.length === 0 ? <tr><td colspan={4} class="muted" data-empty>{tx('board.team.no_agents')}</td></tr>
          : members.map((a) => <tr key={a.id}>
            <td class="wrap"><a href={href(routeForAgent(s, a))} style="font-weight:var(--weight-medium)">{a.name}</a></td>
            {/* An open request, or else a dialog of the program in the terminal, shows as the roster shows it (issue 1931). */}
            {(() => { const wait = agentWaitWord(s, a); return <td class={wait ? 'warn-text' : a.state === 'failed' ? 'error-text' : 'muted'}>{wait ?? workerStateWord(a)}</td>; })()}
            <td class="wrap muted">{a.task || '—'}</td>
            <td class="muted">{HARNESSES[a.harness]?.name || a.harness}{a.model ? ' · ' + a.model : ''}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
    <div class="section-head" style="margin-top:var(--gap-group)"><h2>{tx('board.team.tasks')}</h2><span class="count">{tasks.length}</span></div>
    <div class="table-wrap">
      <table class="table" aria-label={tx('board.team.tasks_of_the_team')}>
        <thead><tr><th>{tx('project.task_table.task')}</th><th>{tx('project.task_table.title')}</th><th>{tx('project.task_table.state')}</th><th>{tx('project.task_table.owner')}</th><th class="num">{tx('project.task_table.points')}</th></tr></thead>
        <tbody>
          {tasks.length === 0 ? <tr><td colspan={5} class="muted" data-empty>{tx('project.task_table.no_tasks')}</td></tr>
          : tasks.map((t) => <tr key={t.id}>
            <td><a class="mono" href={href(`/p/${project.id}/sprint/${t.sprintId}/tasks/${t.id}`)}>{t.label}</a></td>
            <td class="wrap">{t.title}</td>
            <td class="muted">{serverTaskWord(TASK_STATE_WORD_OF[t.state] ?? '')}</td>
            <td class="muted">{holder(t.holderAgentId) || (t.holderAgentId ? tx('board.team.agent_gone') : '—')}</td>
            <td class="num muted">{t.points}</td>
          </tr>)}
        </tbody>
      </table>
    </div>
  </div>;
}
const TASK_STATE_WORD_OF: Record<number, string> = {
  [work.TaskState.QUEUED]: 'queue', [work.TaskState.CLAIMED]: 'active', [work.TaskState.REVIEW]: 'review',
  [work.TaskState.BLOCKED]: 'blocked', [work.TaskState.DONE]: 'done', [work.TaskState.DROPPED]: 'dropped',
};

// ---- repository page ------------------------------------------------------------
export function RepoPage({ s, repoId }: { s: State; repoId: Id }) {
  const r = byId(s.repos, repoId);
  if (!r) return <div class="view-body">
    <div class="page"><Empty title={tx('project.repo_page.this_repository_is_not_known')}><a class="link" href={href('/machines')}>{tx('project.repo_page.machines')}</a></Empty></div>
  </div>;
  const ps = s.projects.filter((p) => p.repo === r.id).sort((a, b) => (a.archived ? 1 : 0) - (b.archived ? 1 : 0));
  return <div class="view">
    <div class="tabrow" role="tablist">
      <a class="tab" role="tab" aria-selected="true" href={href('/r/' + r.id)}>
        {tx('project.repo_page.projects_archived', { archived: <span class="count">{ps.filter((p) => !p.archived).length}</span> })}
      </a>
      <a class="tab" role="tab" aria-selected="false" href={href(`/r/${r.id}/design`)}>{tx('project.repo_page.design')}</a>
      <div class="tab-end">
        <button type="button" class="btn sm primary" onClick={() => act.openDialog({ type: 'new-project', repo: r.id })}>
          <Icon name="plus" size={14} />
          {tx('project.repo_page.new_project')}
        </button>
      </div>
    </div>
    <div class="view-body">
      <div class="repo-facts">
        <dl class="dl">
          <dt>{tx('project.repo_page.remote')}</dt>
          <dd class="mono">{live.on ? r.remote : r.remote || <span class="muted" style="font-family:var(--font-body)">{tx('project.repo_page.none')}</span>}</dd>
          <dt>{tx('project.repo_page.base_branch')}</dt>
          <dd class="mono">{r.main}</dd>
          <dt>{tx('project.repo_page.folders')}</dt>
          <dd class="row" style="flex-wrap:wrap;gap:4px 14px">
            {Object.entries(r.folders).map(([m, f]) => <span key={m}>{machineOf(s, m).name} <span class="mono muted">{f}</span></span>)}
          </dd>
        </dl>
        <section class="repo-desc" aria-label={tx('project.repo_page.product_description')}>
          <h2>{tx('project.repo_page.product')}</h2>
          {r.description ? <>
            <p>{r.description}</p>
            {r.describedAt && <small class="faint">
            {tx('project.repo_page.updated_ago_by_the_project_lead', { ago: ago(r.describedAt), name: (s.projects.find((p) => p.lead === r.describedBy) || { name: undefined }).name })}
          </small>}
          </>
            : live.on ? null : <p class="muted">{tx('project.repo_page.not_written')}</p>}
        </section>
      </div>
      <div data-main><ProjectTable s={s} projects={ps} showRepo={false} /></div>
    </div>
  </div>;
}
