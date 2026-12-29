// The progress of an import in four steps: built, checked automatically, reviewed by an independent agent, and delivered.
//
// Two layouts wait for the owner's choice. The first follows the time: what runs, what waits for the drawing and what
// comes next. The second has a row for each deliverable. Each count names what it counts.
import type { ComponentChildren } from 'preact';
import { useState } from 'preact/hooks';
import { ago, clock, cx, href, Icon, useNow } from '../../lib';
import type { Count, Deliverable, DeliverableRow, ImportPlan, ReviewState, WorkRow } from '../../project-run';
import { t } from '../../texts';
import '../../css/import-plan.css';
import '../../css/project-notices.css';

const b = (c: unknown) => <b>{c as string}</b>;
const STEPS = ['built', 'checked', 'reviewed', 'delivered'] as const;
type StepId = (typeof STEPS)[number];
const REVIEW_ICON: Record<ReviewState, string> = { queued: 'circle-dot', running: 'loader-circle', accepted: 'check', rejected: 'x' };
const SHOWN = 3;

/** The state of a review as a sign, so a row of the sidebar keeps its width for the name of the deliverable. */
export function ReviewMark({ state, paused }: { state: ReviewState; paused: boolean }) {
  const word = paused ? t('pause.word') : t(`reviews.state.${state}`);
  return <span class="tree-mark" role="img" aria-label={word} title={word}><Icon name={paused ? 'pause' : REVIEW_ICON[state]} size={13} class={cx(!paused && state === 'running' && 'ip-spin', !paused && state === 'accepted' && 'success-text')} /></span>;
}

/** The number and the short title of a deliverable, the same pair everywhere. */
export function DeliverableTag({ d, to }: { d: Deliverable; to?: string | undefined }) {
  const body = <><span class="n">{d.number}</span><span class="truncate">{d.title}</span></>;
  return to ? <a class="dl-tag" href={href(to)} title={d.number + ' · ' + d.title}>{body}</a> : <span class="dl-tag" title={d.number + ' · ' + d.title}>{body}</span>;
}

/** The counts of all deliverables, one for each unit. */
function sum(rows: DeliverableRow[], step: StepId): Count[] {
  if (step === 'reviewed') return [{ done: rows.filter((r) => r.review?.state === 'accepted').length, total: rows.length, unit: 'deliverables' }];
  if (step === 'delivered') return [{ done: rows.filter((r) => r.delivered).length, total: rows.length, unit: 'deliverables' }];
  const units = new Map<string, Count>();
  for (const c of rows.flatMap((r) => r[step])) {
    const old = units.get(c.unit);
    units.set(c.unit, old ? { ...old, done: old.done + c.done, total: old.total + c.total } : c);
  }
  return [...units.values()];
}
const full = (counts: Count[]) => counts.every((c) => c.done === c.total);
/** Each unit weighs the same, so many tests do not hide a few missing screens. */
const share = (counts: Count[]) => counts.length ? counts.reduce((n, c) => n + (c.total ? c.done / c.total : 1), 0) / counts.length * 100 : 0;
const unit = (c: Count) => t(`import_plan.unit.${c.unit}`, { count: c.total });
/** The name of a deliverable already says that its states are those of components. */
const shortUnit = (c: Count) => c.unit === 'components' ? t('import_plan.unit.states', { count: c.total }) : unit(c);

function Head({ plan, button }: { plan: ImportPlan; button: ComponentChildren }) {
  return <header class="pl-head">
    <b class="pl-pct">{plan.pct}%</b><span class="muted">{t('import_plan.of_steps')}</span>
    {button}
  </header>;
}

/** One piece of work. The time is how long it runs, or when it finished. */
function Row({ x, icon }: { x: WorkRow; icon: string }) {
  const now = useNow();
  return <li class="pl-row">
    <Icon name={icon} size={14} class={icon === 'loader-circle' ? 'ip-spin run' : icon === 'circle-check' ? 'success-text' : 'faint'} />
    <span class="pl-what" title={x.title}>{x.to ? <a href={href(x.to)}>{x.title}</a> : x.title}</span>
    {x.deliverable ? <DeliverableTag d={x.deliverable} /> : <span />}
    <span class="pl-team truncate" title={x.team}>{x.team}</span>
    <time>{x.finished ? clock(x.finished) : x.since ? ago(x.since, now) : ''}</time>
  </li>;
}
function Rows({ list, icon }: { list: WorkRow[]; icon: string }) {
  const [all, setAll] = useState(false);
  const more = list.length - SHOWN;
  return <>
    {(all || more <= 1 ? list : list.slice(0, SHOWN)).map((x) => <Row key={x.id} x={x} icon={icon} />)}
    {more > 1 && !all && <li class="pl-more"><button type="button" class="link" onClick={() => setAll(true)}>{t('import_plan.more', { count: more })}</button></li>}
  </>;
}
function Group({ title, n, children }: { title: string; n?: string | number | undefined; children: ComponentChildren }) {
  return <section class="pl-group" aria-label={title}>
    <h3 class="ip-head">{title}{n !== undefined && <span class="n">{n}</span>}</h3>
    <ul class="pl-list">{children}</ul>
  </section>;
}

/** Layout 1: the four steps as one strip, then the work in the order of time. */
export function PlanByTime({ plan, button }: { plan: ImportPlan; button: ComponentChildren }) {
  const { drawing } = plan;
  const counts = STEPS.map((step) => sum(plan.rows, step));
  return <>
    <div class="ip-card pl-card">
      <Head plan={plan} button={button} />
      <ol class="pl-steps">{STEPS.map((step, i) => { const done = full(counts[i]!); return <li key={step} class={done ? 'done' : undefined}>
        <span class="pl-step">{done && <Icon name="check" size={13} />}{t(`import_plan.step.${step}`)}</span>
        <span class="ip-bar"><i class={done ? 'ok' : undefined} style={{ width: share(counts[i]!) + '%' }} /></span>
        {counts[i]!.map((c) => <span key={c.unit} class="pl-count">{t('import_plan.count', { done: c.done, total: c.total, unit: unit(c), b })}</span>)}
      </li>; })}</ol>
    </div>
    {plan.running.length > 0 && <Group title={t('import_plan.running')} n={plan.running.length}><Rows list={plan.running} icon="loader-circle" /></Group>}
    {(drawing.now || drawing.waiting.length > 0 || drawing.last) && <Group title={t('import_plan.drawing')} n={drawing.waiting.length ? t('import_plan.waiting', { count: drawing.waiting.length }) : undefined}>
      {drawing.now && <Row x={drawing.now} icon="loader-circle" />}<Rows list={drawing.waiting} icon="circle-dot" />
      {drawing.last && <Row x={drawing.last} icon="circle-check" />}
    </Group>}
    {plan.next.length > 0 && <Group title={t('import_plan.next')} n={plan.next.length}><Rows list={plan.next} icon="circle" /></Group>}
    {plan.last && plan.last.id !== drawing.last?.id && <Group title={t('import_plan.last')}><Row x={plan.last} icon="circle-check" /></Group>}
  </>;
}

function Cell({ counts }: { counts: Count[] }) {
  if (!counts.length) return <span class="faint">—</span>;
  return <>{counts.map((c) => <span key={c.unit} class={cx('pl-cell', c.done === c.total && 'ok')}>
    <span>{t('import_plan.short', { done: c.done, total: c.total, b })}</span> <small>{shortUnit(c)}</small>{c.done === c.total && <Icon name="check" size={12} />}
  </span>)}</>;
}

/** Layout 2: a row for each deliverable and a column for each step, then the work and the drawing side by side. */
export function PlanByDeliverable({ plan, button, to }: { plan: ImportPlan; button: ComponentChildren; to: string }) {
  const now = useNow();
  const { drawing } = plan;
  const small = (x: WorkRow, icon: string) => <li key={x.id} class="pl-small">
    <Icon name={icon} size={14} class={icon === 'loader-circle' ? 'ip-spin run' : icon === 'circle-check' ? 'success-text' : 'faint'} />
    <span class="pl-what" title={x.title}>{x.title}</span><time>{x.finished ? clock(x.finished) : x.since ? ago(x.since, now) : ''}</time>
    <span class="pl-team truncate">{x.deliverable ? <>{x.deliverable.number} · {x.team}</> : x.team}</span>
  </li>;
  const block = (title: string, list: ComponentChildren, n?: number) => <section class="pl-block" aria-label={title}><h3 class="ip-head">{title}{n !== undefined && <span class="n">{n}</span>}</h3><ul>{list}</ul></section>;
  return <>
    <div class="ip-card pl-card">
      <Head plan={plan} button={button} />
      <table class="pl-table">
        <thead><tr><th scope="col">{t('import_plan.deliverable')}</th>{STEPS.map((step) => <th key={step} scope="col">{t(`import_plan.step.${step}`)}</th>)}</tr></thead>
        <tbody>{plan.rows.map((r) => <tr key={r.number}>
          <th scope="row"><DeliverableTag d={r} to={to} /></th>
          <td><Cell counts={r.built} /></td><td><Cell counts={r.checked} /></td>
          <td>{r.review ? <span class={cx('pl-verdict', r.review.state)}><Icon name={REVIEW_ICON[r.review.state]} size={12} class={r.review.state === 'running' ? 'ip-spin' : undefined} />{t(`reviews.state.${r.review.state}`)}
            {r.review.round > 1 && <small>{t('reviews.round', { round: r.review.round })}</small>}</span> : <span class="faint">—</span>}</td>
          <td>{r.delivered ? <Icon name="check" size={13} class="success-text" /> : <span class="faint">—</span>}</td>
        </tr>)}</tbody>
      </table>
    </div>
    <div class="ip-card pl-blocks">
      <div>{plan.running.length > 0 && block(t('import_plan.running'), <Short list={plan.running} draw={(x) => small(x, 'loader-circle')} />, plan.running.length)}
        {plan.next.length > 0 && block(t('import_plan.next'), <Short list={plan.next} draw={(x) => small(x, 'circle')} />, plan.next.length)}
        {plan.last && plan.last.id !== drawing.last?.id && block(t('import_plan.last'), small(plan.last, 'circle-check'))}</div>
      {(drawing.now || drawing.waiting.length > 0 || drawing.last) && <div>{drawing.now && block(t('import_plan.drawing_now'), small(drawing.now, 'loader-circle'))}
        {drawing.waiting.length > 0 && block(t('import_plan.drawing_waits'), <Short list={drawing.waiting} draw={(x) => small(x, 'circle-dot')} />, drawing.waiting.length)}
        {drawing.last && block(t('import_plan.drawing_last'), small(drawing.last, 'circle-check'))}</div>}
    </div>
  </>;
}
function Short({ list, draw }: { list: WorkRow[]; draw: (x: WorkRow) => ComponentChildren }) {
  const [all, setAll] = useState(false);
  const more = list.length - SHOWN;
  return <>{(all || more <= 1 ? list : list.slice(0, SHOWN)).map(draw)}
    {more > 1 && !all && <li class="pl-more"><button type="button" class="link" onClick={() => setAll(true)}>{t('import_plan.more', { count: more })}</button></li>}</>;
}
