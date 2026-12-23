import type { JSX } from 'preact';
import { ModelComplexity as C, ModelDefaultGroup as G, ModelGuideStatus, type ModelDefaultsEdit, type ModelDefaultsScope, type ResolvedModelDefaults } from '@lgtm/api/model_defaults';
import { complexities, keyId, modelName } from '../../model-policy';
import { HarnessTag } from './model-menu';
import { awaitsAssignment, changedCell, dirtyCell, effortName, fallingBack, localCell, orderOf, previewFor, selectionId,
  type Cell, type MatrixGroup } from './projection';

function familyName(name: string) { return name.replace(/^GPT[- ]?[\d.]+\s+/i, '').replace(/\s+[\d.]+$/, ''); }
function shortName(harness: string, modelId: string, spanning = false) {
  const name = modelName(harness, modelId);
  if (spanning) return <span class="model-short-name" title={name}>{name}</span>;
  return <span class="model-short-name" title={name}><span class="model-full-name">{name}</span><span class="model-family-name">{familyName(name)}</span></span>;
}

// The matrix has one text density, set from the width of its scroller.
// A size container around a table whose cells change made the browser drop the table's box (issue 2228),
// so the width is observed here and written as data-density, which the stylesheet reads.
let densityObserver: ResizeObserver | undefined;
function watchDensity(table: HTMLTableElement | null) {
  densityObserver?.disconnect(); densityObserver = undefined;
  const scroller = table?.parentElement;
  if (!table || !scroller) return;
  const set = () => {
    const width = scroller.clientWidth; const one = table.classList.contains('model-one-complexity');
    const density = width <= (one ? 319 : 0) ? 'guide-family' : width <= (one ? 359 : 677) ? 'family' : width <= (one ? 389 : 767) ? 'short' : 'full';
    if (table.dataset.density !== density) table.dataset.density = density;
  };
  set();
  densityObserver = new ResizeObserver(set); densityObserver.observe(scroller);
}

export function ModelsMatrix({ view, live, edits, matrix, filter, scoped, scopeKind, selection, guide, harness, complexity,
  sourceName, onCell, onSelect }: { view: ResolvedModelDefaults; live: ResolvedModelDefaults; edits: ModelDefaultsEdit[];
  matrix: MatrixGroup[]; filter: string; scoped: boolean; scopeKind: string; selection: string[]; guide: boolean; harness: string;
  complexity: number; sourceName: (scope?: ModelDefaultsScope) => string;
  onCell: (cell: Cell, additive: boolean) => void; onSelect: (cells: Cell[], group?: G) => void;
}) {
  const matches = (cell: Cell) => guide || filter === 'all' || (filter === 'changed' ? changedCell(view, cell, scoped) : fallingBack(live, cell));
  const visibleComplexity = (cell: Cell) => !complexity || cell.key.complexity === C.NONE || cell.key.complexity === complexity;
  const focus = (event: KeyboardEvent & { currentTarget: HTMLTableElement }) => {
    if (guide || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)) return;
    const current = (event.target as HTMLElement).closest<HTMLElement>('[data-model-cell]');
    if (!current) return;
    event.preventDefault();
    const row = current.closest('tr')!;
    const rowCells = [...row.querySelectorAll<HTMLElement>('[data-model-cell]')];
    if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
      const i = rowCells.indexOf(current) + (event.key === 'ArrowRight' ? 1 : -1);
      rowCells[Math.max(0, Math.min(rowCells.length - 1, i))]?.focus();
    } else {
      const rows = [...event.currentTarget.querySelectorAll('tbody tr')].filter((r) => r.querySelector('[data-model-cell]'));
      const i = rows.indexOf(row) + (event.key === 'ArrowDown' ? 1 : -1);
      const next = rows[i];
      (next?.querySelector<HTMLElement>(`[data-complexity="${current.dataset.complexity}"]`) ?? next?.querySelector<HTMLElement>('[data-model-cell]'))?.focus();
    }
  };
  const evidenceFor = (cell: Cell) => {
    const evaluation = live.guide.find((g) => keyId(g.key) === keyId(cell.key) && g.harness === harness);
    return [evaluation?.limitation, evaluation?.evidenceIds.length ? `Evidence: ${evaluation.evidenceIds.join(', ')}.` : 'No evaluation evidence recorded for this work.'].filter(Boolean).join(' ');
  };
  const cellContent = (cell: Cell) => {
    const spanning = !!cell.slot || cell.key.complexity === C.NONE;
    if (guide) {
      const evaluation = live.guide.find((g) => keyId(g.key) === keyId(cell.key) && g.harness === harness);
      const best = evaluation?.best?.selection;
      const offered = previewFor(live, cell)?.editorChoices;
      const availability = offered?.find((c) => selectionId(c.selection) === selectionId(best));
      return <div class="model-guide-cell">
        {best ? <>{shortName(best.harness, best.modelId, spanning)}<span class="model-cell-effort">{effortName(best) === 'Medium' ? 'Med' : effortName(best)}</span>
        {!!offered?.length && !availability?.allowed && <span class="model-skip-detail" title={availability?.unavailableReason}>Unavailable now</span>}
        {evaluation?.status === ModelGuideStatus.EVALUATED_PROVISIONAL && <span class="model-provisional" title="Provisional">Provisional</span>}
      </> : <span>Not evaluated</span>}
      </div>;
    }
    const configured = orderOf(view, cell);
    const order = configured.ladder?.rungs ?? [];
    const first = order[0]?.selection;
    const next = order[1]?.selection;
    const dirty = dirtyCell(view, cell, edits);
    const changed = changedCell(view, cell, scoped);
    const fromLeads = !cell.slot && groupOfLead(cell) && !('work' in configured && configured.work);
    const inherited = !localCell(view, cell) || fromLeads;
    const resolution = previewFor(live, cell)?.resolution;
    const fallback = !dirty && fallingBack(live, cell);
    const pending = !dirty && awaitsAssignment(live, cell);
    const cannot = !dirty && !!resolution && !resolution.selection && !pending;
    const name = [first ? `${modelName(first.harness, first.modelId)}, ${effortName(first)} effort` : 'No model set',
      next && `then ${modelName(next.harness, next.modelId)}${order.length > 2 ? `, plus ${order.length - 2}` : ''}`,
      changed && (scoped ? `Own setting, Set for this ${scopeKind}` : 'Differs from Studio’s pick'),
      dirty && 'not saved yet', pending && 'Determined when assigned', cannot ? 'Cannot run' : fallback && 'Falling back',
      inherited && `inherited from ${fromLeads ? `Leads · ${sourceName(configured.scope)}` : sourceName(configured.scope)}`,
    ].filter(Boolean).join(', ');
    return <button type="button" class={`model-matrix-cell${inherited ? ' inherited' : ''}${!matches(cell) ? ' dimmed' : ''}`} aria-pressed={selection.includes(cell.id)} aria-label={`${cell.label}: ${name}`}
      data-model-cell={cell.id} data-complexity={cell.key.complexity} onClick={(e) => onCell(cell, e.ctrlKey || e.metaKey || e.shiftKey)}>
      {first && <HarnessTag harness={first.harness} />}
      {first ? shortName(first.harness, first.modelId, spanning) : <span class="model-short-name">No model set</span>}
      {first && <span class="model-cell-effort">{effortName(first) === 'Medium' ? 'Med' : effortName(first)}</span>}
      {next && <span class="model-next" title={modelName(next.harness, next.modelId)}>→ {familyName(modelName(next.harness, next.modelId))}{order.length > 2 && ` +${order.length - 2}`}</span>}
      <span class="model-marks" aria-hidden="true">{pending && <span class="model-assignment-note" title="Determined when assigned">At assignment</span>}{changed && <span class={scoped ? 'model-mark own' : 'model-mark changed'} />}{dirty && <span class="model-mark unsaved" />}{fallback && <span class={cannot ? 'model-badge cannot' : 'model-badge fallback'} title={cannot ? 'Cannot run' : 'Falling back'}>{cannot ? 'Cannot run' : 'Falling back'}</span>}</span>
    </button>;
  };
  const columns = (complexity ? [complexity] : [C.LOW, C.MEDIUM, C.HIGH]).map((value) => ({ key: complexity ? 'single' : value, value }));
  const section = (complex: boolean) => {
    const entries = matrix.filter((group) => complex !== [G.LEADS, G.SMALL_JOBS].includes(group.group)).flatMap((group) => {
      const rows = group.rows.filter((r) => r.cells.filter(visibleComplexity).some(matches));
      if (!rows.length) return [];
      const cells = rows.flatMap((r) => r.cells.filter(visibleComplexity));
      const changed = cells.filter((c) => changedCell(view, c, scoped)).length;
      return [<ModelsRows key={group.group} group={group} rows={rows} cells={cells} columns={columns.length} changed={changed} guide={guide} evidenceFor={evidenceFor} onSelect={onSelect} cellContent={cellContent} visibleComplexity={visibleComplexity} />];
    });
    if (!entries.length) return null;
    return <tbody aria-label={complex ? 'Work by complexity' : 'Roles and small jobs'}>
      <tr class="model-section-head"><th scope="col">{complex ? 'Kind of work' : 'Role or task'}</th>{complex
        ? columns.map((column) => <th key={column.key} scope="col">{complexities[column.value]} complexity</th>)
        : <th scope="col" colSpan={columns.length}>{guide ? 'Suggested model' : 'Model and fallbacks'}</th>}</tr>
      {entries}
    </tbody>;
  };
  return <table ref={watchDensity} class={`model-matrix${complexity ? ' model-one-complexity' : ''}`} aria-label={guide ? 'Studio’s guide for each kind of work' : 'What runs for each kind of work'} onKeyDown={focus}>
    {guide && <caption>Studio’s guide</caption>}
    <colgroup><col class="model-work-column" />{columns.map((column) => <col key={column.key} />)}</colgroup>
    {section(false)}
    {section(true)}
  </table>;
}
function groupOfLead(cell: Cell) { return cell.key.workKind >= 1 && cell.key.workKind <= 3; }
function ModelsRows({ group, rows, cells, columns, changed, guide, evidenceFor, onSelect, cellContent, visibleComplexity }: {
  group: MatrixGroup; rows: MatrixGroup['rows']; cells: Cell[]; columns: number; changed: number; guide: boolean; evidenceFor: (cell: Cell) => string;
  onSelect: (cells: Cell[], group?: G) => void; cellContent: (cell: Cell) => JSX.Element; visibleComplexity: (cell: Cell) => boolean;
}) {
  return <>
    <tr class="model-matrix-group" aria-label={group.name}><th scope="row" colSpan={columns + 1}>
      <div class="model-group-line">{guide ? <strong>{group.name}</strong> : <button type="button" class="model-group-name" aria-label={`Select all of ${group.name}`} onClick={() => onSelect(cells, group.group)}>{group.name}{group.group === G.LEADS && <span class="model-bulk-link">Edit all</span>}</button>}
        {group.rule && <span class="model-group-rule">{group.rule}</span>}{!guide && <span class="model-group-count">{cells.length} {cells.length === 1 ? 'choice' : 'choices'}{changed > 0 && ` · ${changed} changed`}</span>}
      </div>
    </th></tr>
    {rows.map((row) => <tr key={row.id} class={row.area ? 'model-lead-area' : ''}><th scope="row" title={row.label}>
      {guide ? <span class="model-row-name">{row.label}</span> : <button class="model-row-name" type="button" aria-label={`Select row: ${row.label}`} onClick={() => onSelect(row.cells.filter(visibleComplexity))}><span>{row.label}</span></button>}
    </th>{row.cells.filter(visibleComplexity).map((cell) => <td key={columns === 1 ? 'single' : cell.id} colSpan={cell.key.complexity === C.NONE ? columns : 1} title={guide ? evidenceFor(cell) : undefined} aria-description={guide ? evidenceFor(cell) : undefined}>{cellContent(cell)}</td>)}</tr>)}
  </>;
}
