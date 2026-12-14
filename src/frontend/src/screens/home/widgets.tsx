// The body of a widget from the registry. An add-on's widget is drawn from its view description, read against the
// registry's sample data. A Studio widget without a view draws its sample rows: one figure and one line when Small,
// the list when Medium or Large, and bars when it has them.
import type { WidgetEntry } from '../../server/addons';
import { t as tx } from '../../texts';
import { countRows, type Size } from './layout';

/** What a widget needs from its registry record. */
export type Entry = Pick<WidgetEntry, 'key' | 'name' | 'sizes' | 'size' | 'available' | 'from' | 'addonId' | 'view' | 'sample'>;

type Drawing = NonNullable<NonNullable<WidgetEntry['view']>['small']>['drawing'];
type Row = NonNullable<WidgetEntry['sample']>['rows'][number];

const TONE_WORD: Record<string, string> = {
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
  if (!word) return null;
  return <span class={'hc-dot ' + tone} title={word}><span class="sr">{word}</span></span>;
}

function List({ rows }: { rows: readonly Row[] }) {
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

function Bars({ bars }: { bars: NonNullable<WidgetEntry['sample']>['bars'] }) {
  return <div class="hc-meters">
    {bars.map((bar) => <div key={bar.label} class="hc-meter">
      <span class="hc-meter-label" title={bar.label}>{bar.label}</span>
      <span class="hc-meter-track" role="img" aria-label={`${bar.label} ${bar.value}`}><i style={{ width: `${Math.max(0, Math.min(100, bar.percent))}%` }} /></span>
      <span class="hc-meter-value">{bar.value}</span>
    </div>)}
  </div>;
}

export function WidgetBody({ entry, size }: { entry: Entry; size: Size }) {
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
