// The lists of a graph, each as a panel beside the board.
//
// A list is closed until the person opens it, and a long list shows its first rows and a button for more.
// A row that names an item moves the board to that item. A row that names a source location opens the Files page.
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import {
  ArchitectureCorrectionKind,
  type ArchitectureCard, type ArchitectureCorrection, type ArchitectureFinding, type ArchitectureGraph, type ArchitectureGraphInfo, type ArchitectureHit,
} from '@lgtm/api/architecture';
import { ago, cx, Icon, useNow } from '../../lib';
import { t } from '../../texts';
import { EvidenceList } from './guide';
import { originWord, screenFlow, shortRevision, workGroups, type WorkGroup } from './logic';
import type { ListName } from './place';

/** The name of each list, as the menu and the head of its panel show it. */
export function listTitle(name: ListName): string {
  switch (name) {
    case 'flows': return t('architecture.lists.flows');
    case 'screens': return t('architecture.lists.screens');
    case 'entries': return t('architecture.lists.entries');
    case 'changes': return t('architecture.lists.changes');
    case 'findings': return t('architecture.lists.findings');
    case 'coverage': return t('architecture.lists.coverage');
    case 'history': return t('architecture.lists.history');
    case 'corrections': return t('architecture.lists.corrections');
  }
}

export const LIST_ICONS: Record<ListName, string> = {
  flows: 'route', screens: 'monitor', entries: 'log-in', changes: 'file-diff', findings: 'shield-alert', coverage: 'gauge', history: 'history', corrections: 'pencil',
};

/** How many rows a list of the graph holds, for the count beside its name. */
export function listCount(name: ListName, graph: ArchitectureGraph | undefined, history: readonly ArchitectureGraphInfo[]): number {
  if (name === 'history') return history.length;
  if (!graph) return 0;
  switch (name) {
    case 'flows': return graph.flows.length;
    case 'screens': return graph.screens.length;
    case 'entries': return graph.entryPoints.length;
    case 'changes': return graph.recentChanges.length;
    case 'findings': return graph.findings.filter((f) => !f.dismissed).length;
    case 'coverage': return graph.info?.coverage?.gaps.length ?? 0;
    case 'corrections': return graph.corrections.length;
  }
}

const PAGE = 30;

/** The first rows of a long list, and a button that shows thirty more. */
function Paged<T>({ rows, empty, children }: { rows: readonly T[]; empty: string; children: (row: T, index: number) => ComponentChildren }) {
  const [shown, setShown] = useState(PAGE);
  if (!rows.length) return <p class="arch-list-empty muted">{empty}</p>;
  return <>
    <ul class="arch-rows">{rows.slice(0, shown).map(children)}</ul>
    {rows.length > shown && <button type="button" class="btn sm arch-more" onClick={() => setShown(shown + PAGE)}>
      {t('architecture.lists.show_more', { count: Math.min(PAGE, rows.length - shown), left: rows.length - shown })}
    </button>}
  </>;
}

function Row({ onPick, title, sub, lead, children }: { onPick?: (() => void) | undefined; title: ComponentChildren; sub?: ComponentChildren; lead?: ComponentChildren; children?: ComponentChildren }) {
  const body = <>{lead}<span class="arch-row-text"><span class="arch-row-title">{title}</span>{sub && <span class="arch-row-sub muted">{sub}</span>}</span></>;
  return <li class="arch-row">
    {onPick ? <button type="button" class="arch-row-main" onClick={onPick}>{body}</button> : <div class="arch-row-main">{body}</div>}
    {children}
  </li>;
}

/** What a search of the graph answers. The page passes it, so that this file reads nothing itself. */
export type SearchItems = (query: string, signal: AbortSignal) => Promise<ArchitectureHit[]>;

/** One end of a path: a field that searches the graph, and the item that the person picked. */
function ItemPicker({ label, value, search, onPick }: { label: string; value: ArchitectureCard | null; search: SearchItems; onPick: (card: ArchitectureCard | null) => void }) {
  const [text, setText] = useState('');
  const [hits, setHits] = useState<ArchitectureHit[]>([]);
  const [busy, setBusy] = useState(false);
  const call = useRef<AbortController | undefined>(undefined);
  useEffect(() => {
    call.current?.abort();
    const query = text.trim();
    if (!query) { setHits([]); setBusy(false); return undefined; }
    const stop = call.current = new AbortController();
    setBusy(true);
    const timer = setTimeout(() => {
      search(query, stop.signal).then(
        (found) => { if (!stop.signal.aborted) { setHits(found.slice(0, 8)); setBusy(false); } },
        () => { if (!stop.signal.aborted) { setHits([]); setBusy(false); } },
      );
    }, 200);
    return () => { clearTimeout(timer); stop.abort(); };
  }, [text]);
  if (value) {
    return <div class="field">
      <span class="label">{label}</span>
      <span class="chip">{value.label || value.id}<button type="button" aria-label={t('architecture.trace.clear', { name: value.label || value.id })} onClick={() => onPick(null)}><Icon name="x" size={11} /></button></span>
    </div>;
  }
  return <label class="field">
    <span class="label">{label}</span>
    <input class="input" type="search" value={text} placeholder={t('architecture.trace.find_item')} aria-busy={busy} onInput={(e) => setText(e.currentTarget.value)} />
    {hits.length > 0 && <ul class="arch-rows arch-hits">
      {hits.map((hit) => hit.card && <Row key={hit.card.id} title={hit.card.label || hit.card.id} sub={hit.card.path || hit.breadcrumbs.map((c) => c.label).join(' / ')}
        onPick={() => { onPick(hit.card!); setText(''); }} />)}
    </ul>}
    {!busy && !!text.trim() && !hits.length && <span class="hint">{t('architecture.trace.no_item')}</span>}
  </label>;
}

/** Trace a path between two chosen items. */
function TraceForm({ search, onTrace }: { search: SearchItems; onTrace: (from: string, to: string) => void }) {
  const [from, setFrom] = useState<ArchitectureCard | null>(null);
  const [to, setTo] = useState<ArchitectureCard | null>(null);
  return <form class="arch-trace" aria-label={t('architecture.trace.title')} onSubmit={(e) => { e.preventDefault(); if (from && to) onTrace(from.id, to.id); }}>
    <h4>{t('architecture.trace.title')}</h4>
    <p class="muted">{t('architecture.trace.hint')}</p>
    <ItemPicker label={t('architecture.trace.from')} value={from} search={search} onPick={setFrom} />
    <ItemPicker label={t('architecture.trace.to')} value={to} search={search} onPick={setTo} />
    <button type="submit" class="btn" disabled={!from || !to || from.id === to.id}><Icon name="route" size={13} />{t('architecture.trace.start')}</button>
  </form>;
}

const SEVERITY: Record<number, { tone: string; word: () => string }> = {
  1: { tone: 'info', word: () => t('architecture.findings.note') },
  2: { tone: 'warn', word: () => t('architecture.findings.warning') },
  3: { tone: 'error', word: () => t('architecture.findings.problem') },
};

/** An identifier without the letter of its kind. What stays is the path or the name, which a person can read. */
const pathOf = (id: string) => id.replace(/^[a-z]{1,3}:/, '') || id;

interface FindingProps {
  finding: ArchitectureFinding;
  nameOf: (id: string) => string;
  saving: boolean;
  onPick: (id: string) => void;
  onOpenSource: (path: string, line: number) => void;
  /** Marks the finding as not a problem, or brings a dismissed finding back. */
  onDismiss: (finding: ArchitectureFinding) => void;
  onRestore: (correctionId: string) => void;
  /** Marks every item of the finding on the board. */
  onShow: ((finding: ArchitectureFinding) => void) | undefined;
}

function Finding({ finding, nameOf, saving, onPick, onOpenSource, onDismiss, onRestore, onShow }: FindingProps) {
  const severity = SEVERITY[finding.severity] ?? SEVERITY[1]!;
  const first = finding.itemIds[0];
  return <li class={cx('arch-row arch-finding', finding.dismissed && 'dismissed')}>
    <button type="button" class="arch-row-main" disabled={!first} onClick={() => first && (onShow ? onShow(finding) : onPick(first))}>
      <span class={cx('badge', severity.tone)}>{severity.word()}</span>
      <span class="arch-row-text"><span class="arch-row-title">{finding.title}</span><span class="arch-row-sub">{finding.detail}</span></span>
    </button>
    {finding.itemIds.length > 1 && <div class="arch-row-items">
      {finding.itemIds.map((id) => <button key={id} type="button" class="tag" title={id} onClick={() => onPick(id)}>{nameOf(id)}</button>)}
    </div>}
    <EvidenceList evidence={finding.evidence} onOpenSource={onOpenSource} />
    {finding.dismissed
      ? <button type="button" class="btn sm" disabled={saving || !finding.dismissalId} onClick={() => onRestore(finding.dismissalId)}>
        <Icon name="rotate-ccw" size={12} />{t('architecture.findings.restore')}</button>
      : first && <button type="button" class="btn sm" disabled={saving} onClick={() => onDismiss(finding)}>
        <Icon name="check" size={12} />{t('architecture.findings.dismiss')}</button>}
  </li>;
}

function correctionText(c: ArchitectureCorrection, nameOf: (id: string) => string, flowTitle: (id: string) => string): string {
  const values = { item: nameOf(c.itemId), to: nameOf(c.toItemId), text: c.text };
  switch (c.kind) {
    case ArchitectureCorrectionKind.EDIT_FLOW_STEP: return t(c.text ? 'architecture.corrections.edit_flow_step_note' : 'architecture.corrections.edit_flow_step',
      { ...values, step: c.step + 1, flow: flowTitle(c.flowId) });
    case ArchitectureCorrectionKind.EDIT_TOUR_STOP: return t('architecture.corrections.edit_tour_stop', { step: c.step + 1, title: c.title });
    // The item carries its new name already, so the sentence names it by its path.
    case ArchitectureCorrectionKind.RENAME: return t('architecture.corrections.rename', { ...values, item: pathOf(c.itemId) });
    case ArchitectureCorrectionKind.DESCRIBE: return t('architecture.corrections.describe', values);
    case ArchitectureCorrectionKind.MOVE: return t('architecture.corrections.move', values);
    case ArchitectureCorrectionKind.STATUS: return t('architecture.corrections.status', values);
    case ArchitectureCorrectionKind.ADD_LINK: return t('architecture.corrections.add_link', values);
    case ArchitectureCorrectionKind.HIDE_LINK: return t('architecture.corrections.hide_link', values);
    case ArchitectureCorrectionKind.NOTE: return t('architecture.corrections.note', values);
    case ArchitectureCorrectionKind.DISMISS: return t('architecture.corrections.dismiss', values);
    case ArchitectureCorrectionKind.SAVE_FLOW: return t('architecture.corrections.save_flow', values);
    default: return t('architecture.corrections.other', values);
  }
}

/** The unassigned share of the product code, with one decimal, as the server's rule counts it. */
export function unassignedPercent(unassigned: number, total: number): string {
  return total ? String(Math.round((unassigned * 1000) / total) / 10) : '0';
}

const CHECKS = ['cycle', 'legacy_import', 'test_imported_by_product', 'unresolved_import', 'unanswered_call', 'uncalled_endpoint', 'large_file', 'unused_file', 'private_file', 'unmapped_share'];
const UNITS = ['files', 'imports', 'calls', 'endpoints', 'connections'];
/** The name of a health check. A check that this website does not know keeps the name the server gave it. */
const checkName = (kind: string) => CHECKS.includes(kind) ? t(('architecture.checks.kind.' + kind) as 'architecture.checks.kind.cycle') : kind;
const checkRead = (count: number, unit: string) => UNITS.includes(unit)
  ? t(('architecture.checks.unit.' + unit) as 'architecture.checks.unit.files', { count, n: count.toLocaleString('en-US') })
  : count.toLocaleString('en-US') + ' ' + unit;

function Coverage({ graph }: { graph: ArchitectureGraph }) {
  const coverage = graph.info?.coverage;
  const counts = graph.info?.counts;
  if (!coverage) return <p class="arch-list-empty muted">{t('architecture.coverage.none')}</p>;
  return <div class="arch-coverage">
    <p>{t('architecture.coverage.summary', { mapped: coverage.filesMapped, tracked: coverage.filesTracked })}
      {coverage.filesUnassigned > 0 && ' ' + t('architecture.coverage.unassigned', { count: coverage.filesUnassigned })}</p>
    {coverage.codeFiles > 0 && <p class={cx('arch-note', coverage.codeUnassigned * 100 >= 10 * coverage.codeFiles ? 'warn' : '')} data-coverage="code">
      {t('architecture.coverage.code', { mapped: coverage.codeMapped, total: coverage.codeFiles, percent: unassignedPercent(coverage.codeUnassigned, coverage.codeFiles) })}
      {coverage.codeExcluded > 0 && ' ' + t('architecture.coverage.excluded', { count: coverage.codeExcluded })}</p>}
    {coverage.unassignedFolders.length > 0 && <>
      <h4>{t('architecture.coverage.folders')}</h4>
      <ul class="arch-coverage-folders">{coverage.unassignedFolders.map((f) => <li key={f.folder}><span class="mono">{f.folder}/</span> <span class="muted">{t('architecture.coverage.folder_files', { count: f.files })}</span></li>)}</ul>
    </>}
    {coverage.partial && <p class="arch-note warn">{t('architecture.coverage.partial')}</p>}
    {counts && <p class="muted">{t('architecture.coverage.connections', { observed: counts.observedConnections, inferred: counts.inferredConnections, process: counts.processConnections })}</p>}
    {coverage.categories.length > 0 && <table class="arch-table">
      <thead><tr><th>{t('architecture.coverage.category')}</th><th class="num">{t('architecture.coverage.files')}</th><th class="num">{t('architecture.coverage.lines')}</th><th>{t('architecture.coverage.drawn')}</th></tr></thead>
      <tbody>{coverage.categories.map((c, i) => <tr key={c.category + i}>
        <td>{c.category}</td><td class="num">{c.files.toLocaleString('en-US')}</td><td class="num">{c.lines.toLocaleString('en-US')}</td>
        <td>{c.mapped ? t('architecture.coverage.drawn_yes') : t('architecture.coverage.drawn_no')}</td>
      </tr>)}</tbody>
    </table>}
    <h4>{t('architecture.coverage.gaps')}</h4>
    <Paged rows={coverage.gaps} empty={t('architecture.coverage.no_gaps')}>{(gap, i) => <li key={gap.kind + i} class="arch-row">
      <details class="arch-gap">
        <summary><span class="arch-row-title">{gap.sentence}</span>{gap.count > 0 && <span class="count">{gap.count}</span>}</summary>
        {gap.paths.length > 0
          ? <ul class="arch-paths">{gap.paths.map((path) => <li key={path} class="mono">{path}</li>)}
            {gap.count > gap.paths.length && <li class="muted">{t('architecture.fresh.and_more', { count: gap.count - gap.paths.length })}</li>}</ul>
          : <p class="muted">{t('architecture.coverage.no_paths')}</p>}
      </details>
    </li>}</Paged>
  </div>;
}

export interface ListPanelProps {
  name: ListName;
  graph: ArchitectureGraph | undefined;
  /** Why the lists of the graph could not be read. */
  error: string;
  /** The graph that the board shows, and the saved graphs of the repository, newest first. */
  graphId: string;
  history: readonly ArchitectureGraphInfo[];
  playing: string;
  search: SearchItems;
  /** True while a correction is removed. */
  saving: boolean;
  /** The names of the items that the page has seen. An item without a name shows its path. */
  names?: ReadonlyMap<string, string> | undefined;
  onPick: (itemId: string) => void;
  /** Plays a flow. `one` opens it on one focused board of its steps. */
  onFlow: (flowId: string, one?: boolean) => void;
  onTrace: (from: string, to: string) => void;
  onGraph: (graphId: string) => void;
  onOpenSource: (path: string, line: number) => void;
  onRemoveCorrection: (id: string) => void;
  /** Marks a finding as not a problem. */
  onDismiss: (finding: ArchitectureFinding) => void;
  /** Marks every item of a finding on the board. */
  onShowFinding?: (finding: ArchitectureFinding) => void;
  /** Whether the board marks recent changes, and the switch that turns the marks on and off. */
  highlights?: boolean;
  onHighlights?: (on: boolean) => void;
  /** Opens the Recent work board. */
  onRecentBoard?: () => void;
  onRetry: () => void;
  onClose: () => void;
}

/** The server lists at most this many items behind a screen. */
const SCREEN_BEHIND = 40;

/** The recent changes, grouped under the task that explains them, with the switch of the highlights and the Recent work board. */
function RecentWork({ groups, highlights, onPick, onHighlights, onBoard }: {
  groups: WorkGroup[]; highlights: boolean; onPick: (id: string) => void;
  onHighlights?: ((on: boolean) => void) | undefined; onBoard?: (() => void) | undefined;
}) {
  const row = (change: WorkGroup['changes'][number], i: number) => <Row key={change.path + change.route + i}
    onPick={change.itemId || change.areaId ? () => onPick(change.itemId || change.areaId) : undefined}
    lead={<span class={cx('tag', 'arch-change', change.change)}>{change.change}</span>}
    title={<span class="mono" data-route={change.route || undefined}>{change.route || change.path}</span>}
    sub={highlights && change.note ? <span data-change-note="">{change.note}</span> : undefined} />;
  const onBoardable = groups.some((group) => group.changes.some((change) => change.itemId));
  return <>
    {(onBoard || onHighlights) && groups.length > 0 && <div class="arch-recent-tools">
      {onBoard && <button type="button" class="btn sm" disabled={!onBoardable} onClick={onBoard}><Icon name="layout-grid" size={12} />{t('architecture.changes.board')}</button>}
      {onHighlights && <span class="arch-recent-switch">
        <button type="button" class="switch" role="switch" aria-checked={highlights} aria-labelledby="arch-recent-highlight" onClick={() => onHighlights(!highlights)} />
        <span id="arch-recent-highlight">{t('architecture.changes.highlight')}</span>
      </span>}
    </div>}
    {groups.length === 0 && <p class="arch-list-empty muted">{t('architecture.changes.none')}</p>}
    {groups.map((group) => {
      const title = group.work ? t('architecture.changes.task', { label: group.work.label, title: group.work.title }) : t('architecture.changes.other');
      return <section key={group.work?.taskId ?? 'other'} class="arch-work" aria-label={title} data-task={group.work?.taskId ?? ''}>
        <h4 class="arch-work-title">{title}<span class="faint"> · {t('architecture.changes.files', { count: group.changes.filter((change) => !change.route).length })}</span></h4>
        {group.work?.asked && <p class="arch-work-line"><span class="arch-work-key">{t('architecture.changes.asked')}</span> {group.work.asked}</p>}
        {group.work?.done && <p class="arch-work-line"><span class="arch-work-key">{t('architecture.changes.done')}</span> {group.work.done}</p>}
        <Paged rows={group.changes} empty={t('architecture.changes.none')}>{row}</Paged>
      </section>;
    })}
  </>;
}

export function ListPanel(props: ListPanelProps) {
  const { name, graph, error, onPick, onClose } = props;
  const nameOf = (id: string) => props.names?.get(id) ?? pathOf(id);
  const now = useNow();
  let body: ComponentChildren;
  if (name === 'history') {
    body = <Paged rows={props.history} empty={t('architecture.history.none')}>{(info, i) => <Row key={info.id}
      onPick={() => props.onGraph(i === 0 ? '' : info.id)}
      lead={<Icon name={info.id === props.graphId ? 'circle-dot' : 'circle'} size={12} class="faint" />}
      title={<>{shortRevision(info.revision) || t('architecture.fresh.no_revision')}{info.branch && ' · ' + info.branch}{i === 0 && <span class="badge outline">{t('architecture.history.newest')}</span>}</>}
      sub={<>{info.createdAt && t('architecture.history.saved_ago', { ago: ago(timestampMs(info.createdAt), now) })}
        {' · '}{info.agentReviewed ? t('architecture.history.agent') : t('architecture.history.scan')}
        {info.counts && ' · ' + t('architecture.history.sizes', { areas: info.counts.areas, files: info.counts.files })}</>} />}</Paged>;
  } else if (!graph) {
    body = error
      ? <p class="arch-note error" role="alert">{error} <button type="button" class="link" onClick={props.onRetry}>{t('action_runs.retry')}</button></p>
      : <p class="arch-list-empty muted" role="status">{t('app.app.loading')}</p>;
  } else if (name === 'flows') {
    body = <>
      <Paged rows={graph.flows} empty={t('architecture.flow.none')}>{(flow) => <Row key={flow.id} onPick={() => props.onFlow(flow.id)}
        lead={<Icon name={props.playing === flow.id ? 'play' : 'route'} size={13} class="faint" />} title={flow.title}
        sub={<>{flow.description}{flow.description && ' '}{t('architecture.flow.steps_count', { count: flow.steps.length })}{originWord(flow.origin) && ' · ' + originWord(flow.origin)}
          {flow.steps.some((s) => s.crossesProcess) && ' · ' + t('architecture.flow.crosses_short')}</>} />}</Paged>
      <TraceForm search={props.search} onTrace={props.onTrace} />
    </>;
  } else if (name === 'screens') {
    // Every screen opens the board of what lies behind it, also a static one without a walkthrough. Its file has its own button.
    body = <Paged rows={graph.screens} empty={t('architecture.screens.none')}>{(screen, i) => <Row key={screen.itemId + i}
      onPick={() => props.onFlow(screenFlow(screen).id, true)}
      lead={<Icon name={props.playing === screenFlow(screen).id ? 'play' : 'monitor'} size={13} class="faint" />}
      title={screen.label || screen.route || screen.path}
      sub={<>{screen.route && <span class="mono">{screen.route}</span>}{screen.route && screen.path && ' · '}<span class="mono">{screen.path}</span>
        {screen.walkthrough ? ' · ' + t('architecture.screens.steps', { count: screen.walkthrough.steps.length }) : ' · ' + t('architecture.screens.no_walk')}
        {screen.behind.length > 0 && <> · {screen.behind.length >= SCREEN_BEHIND
          ? t('architecture.screens.behind_many', { count: SCREEN_BEHIND }) : t('architecture.screens.behind', { count: screen.behind.length })}</>}</>}>
      {screen.path && <button type="button" class="btn sm ghost icon" aria-label={t('architecture.lists.open_file', { path: screen.path })} onClick={() => props.onOpenSource(screen.path, 0)}><Icon name="file-code" size={13} /></button>}
    </Row>}</Paged>;
  } else if (name === 'entries') {
    body = <Paged rows={graph.entryPoints} empty={t('architecture.entries.none')}>{(entry, i) => <Row key={entry.itemId + i} onPick={() => onPick(entry.itemId)}
      lead={entry.kind && <span class="tag">{entry.kind}</span>} title={entry.label || entry.path}
      sub={<span class="mono">{entry.path}{entry.line > 0 && ':' + entry.line}</span>}>
      {entry.path && <button type="button" class="btn sm ghost icon" aria-label={t('architecture.lists.open_file', { path: entry.path })} onClick={() => props.onOpenSource(entry.path, entry.line)}><Icon name="file-code" size={13} /></button>}
    </Row>}</Paged>;
  } else if (name === 'changes') {
    body = <RecentWork groups={workGroups(graph)} highlights={props.highlights ?? true} onPick={onPick}
      onHighlights={props.onHighlights} onBoard={props.onRecentBoard} />;
  } else if (name === 'findings') {
    const rows = graph.findings.filter((f) => !f.dismissed).sort((a, b) => b.severity - a.severity);
    const dismissed = graph.findings.filter((f) => f.dismissed);
    const row = (finding: ArchitectureFinding) => <Finding key={finding.id} finding={finding} nameOf={nameOf} saving={props.saving} onPick={onPick}
      onOpenSource={props.onOpenSource} onDismiss={props.onDismiss} onRestore={props.onRemoveCorrection} onShow={finding.dismissed ? undefined : props.onShowFinding} />;
    body = <>
      <Paged rows={rows} empty={t('architecture.findings.none')}>{row}</Paged>
      {dismissed.length > 0 && <details class="arch-dismissed">
        <summary>{t('architecture.findings.dismissed', { count: dismissed.length })}</summary>
        <ul class="arch-rows">{dismissed.map(row)}</ul>
      </details>}
      {graph.checks.length > 0 && <details class="arch-checks">
        <summary>{t('architecture.checks.title')}</summary>
        <table class="arch-table">
          <thead><tr><th>{t('architecture.checks.check')}</th><th class="num">{t('architecture.checks.read')}</th><th class="num">{t('architecture.checks.found')}</th></tr></thead>
          <tbody>{graph.checks.map((c) => <tr key={c.kind}>
            <td>{checkName(c.kind)}</td><td class="num">{checkRead(c.checked, c.unit)}</td><td class="num">{c.found.toLocaleString('en-US')}</td>
          </tr>)}</tbody>
        </table>
      </details>}
    </>;
  } else if (name === 'coverage') {
    body = <Coverage graph={graph} />;
  } else {
    const flows = [...graph.flows, ...graph.screens.flatMap((screen) => (screen.walkthrough ? [screen.walkthrough] : []))];
    const flowTitle = (id: string) => flows.find((f) => f.id === id)?.title ?? id;
    const edit = (c: ArchitectureCorrection) => c.kind === ArchitectureCorrectionKind.EDIT_FLOW_STEP || c.kind === ArchitectureCorrectionKind.EDIT_TOUR_STOP;
    body = <>
      <p class="muted">{t('architecture.corrections.hint')}</p>
      <Paged rows={graph.corrections} empty={t('architecture.corrections.none')}>{(c) => <Row key={c.id}
        onPick={c.applied ? () => onPick(c.kind === ArchitectureCorrectionKind.EDIT_FLOW_STEP ? c.toItemId : c.itemId) : undefined}
        title={correctionText(c, nameOf, flowTitle)}
        sub={!c.applied ? t(edit(c) ? 'architecture.corrections.not_applied_step' : 'architecture.corrections.not_applied') : c.needsReview ? t('architecture.corrections.review') : undefined}>
        <button type="button" class="btn sm" disabled={props.saving} onClick={() => props.onRemoveCorrection(c.id)}>{t('architecture.corrections.remove')}</button>
      </Row>}</Paged>
    </>;
  }
  return <aside class="arch-list" aria-label={listTitle(name)}>
    <header class="arch-list-head">
      <Icon name={LIST_ICONS[name]} size={14} class="faint" />
      <h3>{listTitle(name)}</h3>
      <button type="button" class="btn sm ghost icon" aria-label={t('architecture.lists.close', { name: listTitle(name) })} onClick={onClose}><Icon name="x" size={14} /></button>
    </header>
    <div class="arch-list-body">{body}</div>
  </aside>;
}
