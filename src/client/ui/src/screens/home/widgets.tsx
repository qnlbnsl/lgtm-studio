// Sample widgets use the fixtures sent by the sample server. Live widgets use
// only the collection granted to their view, after applying the tab's scope.
import { useState } from 'preact/hooks';
import { ago, useNow, href } from '../../lib';
import type { State } from '../../types';
import { useRecommendations } from '../recommendations';
import { useCollection } from './collections';
import { field, matches, ordered, renderField, template, type Order, type Row } from './views';
import type { View, WidgetEntry } from '../../server/addons';
import { t as tx } from '../../texts';
import { countRows, type Size, type ScopeLike } from './layout';

/** What a widget needs from its registry record. */
export type Entry = Pick<WidgetEntry, 'key' | 'name' | 'sizes' | 'size' | 'available' | 'from' | 'addonId' | 'view' | 'sample'>;

type Drawing = NonNullable<NonNullable<WidgetEntry['view']>['small']>['drawing'];
type ListRow = { tone: string; text: string; end: string };

const TONE_WORD: Record<string, string> = {
  waiting: tx('home.centers.tone.waiting'), paused: tx('home.centers.tone.paused'),
  starting: tx('home.centers.tone.starting'), stopped: tx('home.centers.tone.stopped'),
  working: tx('home.centers.tone.working'), failed: tx('home.centers.tone.failed'), idle: tx('home.centers.tone.idle'),
};

function drawingFor(entry: Entry, size: Size): Drawing | undefined {
  const view = entry.view;
  if (!view) return undefined;
  const drawing = size === 'S' ? view.small : size === 'M' ? view.medium : view.large;
  return drawing?.drawing.case ? drawing.drawing : undefined;
}

/** A state dot sits beside a word a screen reader reads, and its tooltip names it. */
function Tone({ tone }: { tone: string }) {
  const word = TONE_WORD[tone];
  if (!Object.hasOwn(TONE_WORD, tone)) return null;
  return <span class={'hc-dot ' + tone} title={word}><span class="sr">{word}</span></span>;
}

function List({ rows }: { rows: readonly ListRow[] }) {
  return <ul class="hc-list">
    {rows.map((row, i) => <li key={i}>
      <Tone tone={row.tone} />
      <span class="hc-list-text" title={row.text}>{row.text}</span>
      {row.end && <span class="hc-list-end">{row.end}</span>}
    </li>)}
  </ul>;
}

function Figure({ value, line }: { value: number | string; line: string }) {
  return <div class="hc-figure"><b>{value}</b><span title={line}>{line}</span></div>;
}

function Bars({ bars }: { bars: { label: string; percent: number; value: string }[] }) {
  return <div class="hc-meters">
    {bars.map((bar, i) => <div key={i} class="hc-meter">
      <span class="hc-meter-label" title={bar.label}>{bar.label}</span>
      <span class="hc-meter-track" role="img" aria-label={`${bar.label} ${bar.value}`}><i style={{ width: `${Math.max(0, Math.min(100, bar.percent))}%` }} /></span>
      <span class="hc-meter-value">{bar.value}</span>
    </div>)}
  </div>;
}

export function WidgetBody({ s, entry, size, scope }: { s: State; entry: Entry; size: Size; scope: ScopeLike }) {
  if (entry.key === 'studio/recommendations') {
    const ids = scope.repositoryIds.length ? scope.repositoryIds : [''];
    return <>{ids.map(id => <SuggestionSummary key={id} id={id} size={size} name={s.repos.find(r => r.id === id)?.name ?? ''} />)}</>;
  }
  if (!entry.sample && entry.view) return <LiveWidget s={s} scope={scope} view={entry.view} drawing={drawingFor(entry, size)} />;

  const rows = entry.sample?.rows ?? [];
  const bars = entry.sample?.bars ?? [];
  const drawing = drawingFor(entry, size);
  if (drawing?.case === 'figure') {
    const aggregate = drawing.value.aggregate;
    const value = aggregate.case === 'count' ? countRows(rows, aggregate.value.where, entry.view?.tone) : rows.length;
    return <Figure value={value} line={drawing.value.line} />;
  }
  if (drawing?.case === 'list') {
    const limit = drawing.value.limit;
    return rows.length ? <List rows={limit ? rows.slice(0, limit) : rows} /> : <Nothing />;
  }
  if (drawing?.case === 'table') {
    const columns = drawing.value.columns;
    if (!rows.length) return <Nothing />;
    // Sample rows carry a text and an end, so the first column shows the text and the last shows the end.
    return <table class="table hc-table">
      <thead><tr>{columns.map((c, i) => <th key={i} class={c.align === 'end' ? 'num' : undefined}>{c.title}</th>)}</tr></thead>
      <tbody>{rows.map((row, i) => <tr key={i}>{columns.map((c, n) => <td key={n} class={c.align === 'end' ? 'num muted' : undefined}>
        {n === 0 ? <><Tone tone={row.tone} />{row.text}</> : n === columns.length - 1 ? row.end : ''}
      </td>)}</tr>)}</tbody>
    </table>;
  }
  // A Small widget has room for one figure and one line, so bars show their first value.
  if (drawing?.case === 'bars' || bars.length) {
    if (!bars.length) return <Nothing />;
    return size === 'S' ? <Figure value={bars[0]!.value} line={bars[0]!.label} /> : <Bars bars={bars} />;
  }
  if (!rows.length) return <Nothing />;
  return size === 'S' ? <Figure value={rows.length} line={rows[0]!.text} /> : <List rows={size === 'M' ? rows.slice(0, MEDIUM_ROWS) : rows} />;
}

/** The rows a Medium widget lists when its view sets no limit. */
const MEDIUM_ROWS = 5;

function Nothing() {
  return <p class="hc-nothing">{tx('home.centers.nothing')}</p>;
}

function SuggestionSummary({ id, name, size }: { id: string; name: string; size: Size }) {
  const { data, error } = useRecommendations(id);
  if (error) return <p role="alert">{error}</p>;
  const link = href(id ? '/r/' + encodeURIComponent(id) + '/center' : '/home?view=recommendations');
  return <>
    <a class="link" href={link}>{name || tx('recommend.title')} {data && <span class="count">{data.suggestionCount}</span>}</a>
    {data && size !== 'S' && (data.suggestions.length
      ? <List rows={data.suggestions.slice(0, size === 'L' ? 8 : 3).map(item => ({ text: item.suggestion, end: '', tone: '' }))} />
      : <p class="hc-nothing">{tx(data.enabled ? 'recommend.empty' : 'recommend.off')}</p>)}
  </>;
}

function LiveWidget({ s, view, drawing, scope }: { s: State; view: View; drawing: Drawing | undefined; scope: ScopeLike }) {
  const { rows, loading, error, unscoped } = useCollection(s, view, scope);
  const now = useNow();
  if (loading) return <p role="status">{tx('home.centers.loading')}</p>;
  if (error || !drawing) return <p role="alert">{tx('home.centers.widget_error')}</p>;
  const filtered = rows.filter(row => matches(row, view.where, now));
  return <>
    {unscoped && <p class="muted">{tx('home.centers.all_repositories')}</p>}
    <Draw view={view} drawing={drawing} rows={filtered} now={now} />
  </>;
}

function Draw({ view, drawing, rows, now }: { view: View; drawing: Drawing; rows: Row[]; now: number }) {
  const [sort, setSort] = useState<Order>();
  const tone = (row: Row) => view.tone?.map[String(field(row, view.tone.field))] ?? '';
  const age = (at: number) => ago(at, now);
  if (drawing.case === 'figure') {
    const agg = drawing.value.aggregate;
    const value = agg.case === 'count' ? rows.filter(row => matches(row, agg.value.where, now)).length
      : agg.case === 'sum' ? renderField({ [agg.value]: rows.reduce((sum, row) => {
        const n = field(row, agg.value);
        return typeof n === 'number' ? sum + n : sum;
      }, 0) }, agg.value, age) : 0;
    return <Figure value={value} line={drawing.value.line} />;
  }
  if (!rows.length) return <Nothing />;
  ordered(rows, drawing.case === 'table' && sort ? [sort] : view.sort);
  if (drawing.case === 'list') {
    const { text, end, limit } = drawing.value;
    return <List rows={rows.slice(0, limit ?? MEDIUM_ROWS).map(row => ({
      text: template(row, text, age), end: template(row, end, age), tone: tone(row),
    }))} />;
  }
  if (drawing.case === 'table') {
    const columns = drawing.value.columns;
    return <table class="table hc-table">
      <thead><tr>{columns.map((column, i) => {
        const key = /\{([a-z_]+)\}/.exec(column.value)?.[1];
        const direction = key && key === sort?.field ? sort.direction : undefined;
        return <th key={i} class={column.align === 'end' ? 'num' : undefined}
          aria-sort={direction === 'asc' ? 'ascending' : direction === 'desc' ? 'descending' : undefined}>
          {key ? <button type="button" onClick={() => setSort({ field: key, direction: direction === 'asc' ? 'desc' : 'asc' })}>
            {column.title}{direction && (direction === 'asc' ? ' ↑' : ' ↓')}
          </button> : column.title}
        </th>;
      })}</tr></thead>
      <tbody>{rows.map((row, i) => <tr key={i}>{columns.map((column, n) => {
        const value = template(row, column.value, age);
        return <td key={n} class={column.align === 'end' ? 'num muted' : undefined} title={value}>
          {!n && <Tone tone={tone(row)} />}{value}
        </td>;
      })}</tr>)}</tbody>
    </table>;
  }
  if (drawing.case === 'bars') {
    const { label, value, limit } = drawing.value;
    const bars = rows.slice(0, limit).map(row => ({
      label: renderField(row, label, age), amount: Number(field(row, value)) || 0, value: renderField(row, value, age),
    }));
    const max = Math.max(0, ...bars.map(bar => bar.amount));
    return <Bars bars={bars.map(bar => ({ ...bar, percent: max ? 100 * bar.amount / max : 0 }))} />;
  }
  return <Nothing />;
}
