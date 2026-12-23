// What leads the board: the guided tour, the player of a flow, and the card of an answer.
//
// Each of the three is one strip above the board, and all three are the same player. The strip explains the current
// step in words, and the page moves the board and marks the cards. The strips hold no data of the server. They are
// driven by props, and every step is a change of the address, so a reload returns to the same step.
//
// The board keeps most of the height of the page. A strip is therefore a few short rows on a wide page and one line
// on a phone, and the whole text of an answer opens beside the board.
import type { ComponentChildren } from 'preact';
import { useEffect, useId, useRef, useState } from 'preact/hooks';
import type { ArchitectureAnswer, ArchitectureCard, ArchitectureEvidence, ArchitectureFinding, ArchitectureFlow, ArchitectureTourStop } from '@lgtm/api/architecture';
import { cx, Icon } from '../../lib';
import { t } from '../../texts';
import { Rich } from '../../ui';
import { TargetPicker } from './board/parts';
import { crossingText, findingEvidenceOf, firstWords, originWord, stepIn, stepReach } from './logic';

interface Stepper {
  index: number;
  total: number;
  onStep: (index: number) => void;
  /** Ends the strip and leaves the board where it is. */
  onClose: () => void;
  /** Ends the strip and returns the board to where the person was. Absent when the board never moved. */
  onBack?: (() => void) | undefined;
  /** True on a phone. The strip is then one line, and the rest of it opens on demand. */
  compact?: boolean | undefined;
  /** True when the board holds only the items of the strip. Absent when the strip cannot have such a board. */
  one?: boolean | undefined;
  /** Switches between the one focused board and the usual boards. */
  onOne?: (() => void) | undefined;
}

interface StripProps {
  /** The name of the strip for a screen reader, and its icon. */
  label: string;
  icon: string;
  stepper: Stepper;
  counter: string;
  /** What the strip is, in a few words: the title of a flow, or the choice between the answers. */
  kind: ComponentChildren;
  /** The name of the current step, and what stands beside the name. */
  name?: ComponentChildren;
  beside?: ComponentChildren;
  /** The one line of a phone shows this when no step is current. */
  title: string;
  /** A small mark beside the name on the one line of a phone. */
  flag?: ComponentChildren;
  /** A link beside the kind, such as the one that shows the whole answer. */
  action?: ComponentChildren;
  /** What stands above the row of steps: the first words of an answer. */
  lead?: ComponentChildren;
  /** The steps in order, as one row that scrolls. */
  row?: ComponentChildren;
  /** The note of the current step. */
  note?: ComponentChildren;
  /** How the step was reached, and its evidence. */
  more?: ComponentChildren;
  /** Save as a flow, or Remove this flow. They stand with the way back. */
  keep?: ComponentChildren;
}

/** Previous, the counter and next. */
function Pager({ index, total, onStep, counter }: Stepper & { counter: string }) {
  if (total <= 1) return null;
  return <>
    <button type="button" class="btn sm icon" aria-label={t('architecture.guide.previous')} disabled={index <= 0} onClick={() => onStep(index - 1)}><Icon name="chevron-left" size={14} /></button>
    <span class="arch-guide-count" aria-live="polite">{counter}</span>
    <button type="button" class="btn sm icon" aria-label={t('architecture.guide.next')} disabled={index >= total - 1} onClick={() => onStep(index + 1)}><Icon name="chevron-right" size={14} /></button>
  </>;
}

/**
 * The frame of a tour, a flow and an answer. All three are the same player, so a person learns it once.
 * A wide page shows the player in a few short rows, so that the board keeps most of the height.
 * A phone shows one line with the counter and the name of the step, and a button opens the rest.
 * The arrow keys step while the focus is inside the strip, and Escape closes it.
 */
function Strip({ label, icon, stepper, counter, kind, name, beside, title, flag, action, lead, row, note, more, keep }: StripProps) {
  const { index, total, onStep, onClose, onBack, compact, one, onOne } = stepper;
  const [open, setOpen] = useState(false);
  const details = useId();
  const back = (onOne || onBack) && <>
    {/* A phone keeps the switch to an icon, so that the details of the strip leave the board in sight. */}
    {onOne && <button type="button" class={cx('btn sm', compact && 'icon')} aria-pressed={!!one} onClick={onOne}
      aria-label={compact ? (one ? t('architecture.guide.on_the_map') : t('architecture.guide.one_board')) : undefined}
      title={compact ? (one ? t('architecture.guide.on_the_map') : t('architecture.guide.one_board')) : undefined}>
      <Icon name={one ? 'network' : 'layers'} size={12} />{!compact && (one ? t('architecture.guide.on_the_map') : t('architecture.guide.one_board'))}
    </button>}
    {onBack && <button type="button" class="btn sm" onClick={onBack}><Icon name="undo-2" size={12} />{t('architecture.guide.back_to_where_i_was')}</button>}
  </>;
  const close = <button type="button" class="btn sm ghost icon" aria-label={t('architecture.guide.close')} onClick={onClose}><Icon name="x" size={14} /></button>;
  const onKey = (e: KeyboardEvent) => {
    const target = e.target as HTMLElement;
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || target.closest('input, textarea, select')) return;
    if (e.key === 'ArrowRight' && index < total - 1) { e.preventDefault(); onStep(index + 1); }
    else if (e.key === 'ArrowLeft' && index > 0) { e.preventDefault(); onStep(index - 1); }
    else if (e.key === 'Escape') { e.preventDefault(); onClose(); }
  };
  // The keys also work while nothing has the focus, as after a click on the background of the page. Elsewhere, such as on the
  // board, the arrow keys keep their own meaning.
  const keys = useRef(onKey); keys.current = onKey;
  useEffect(() => {
    const free = (e: KeyboardEvent) => { if (e.target === document.body || e.target === document.documentElement) keys.current(e); };
    addEventListener('keydown', free);
    return () => removeEventListener('keydown', free);
  }, []);
  return <section class={cx('arch-guide', compact && 'compact')} aria-label={label} onKeyDown={onKey}>
    {compact ? <>
      <div class="arch-guide-top">
        <Pager {...stepper} counter={counter} />
        <h3 class="arch-guide-name">{name ?? title}</h3>
        {flag}
        <button type="button" class="btn sm ghost icon" aria-expanded={open} aria-controls={details} aria-label={t('architecture.guide.details')} onClick={() => setOpen(!open)}>
          <Icon name={open ? 'chevron-up' : 'chevron-down'} size={14} />
        </button>
        {close}
      </div>
      {open && <div class="arch-guide-details" id={details}>
        <div class="arch-guide-kind">{kind}</div>
        {lead}
        {row}
        {beside}
        {note}
        {more}
        {(action || back || keep) && <div class="arch-actions">{action}{keep}{back}</div>}
      </div>}
    </> : <>
      <div class="arch-guide-top">
        <Icon name={icon} size={15} class="faint" />
        <div class="arch-guide-kind">{kind}</div>
        {action}
        <span class="arch-guide-gap" />
        <div class="arch-guide-steps"><Pager {...stepper} counter={counter} />{keep}{back}{close}</div>
      </div>
      {lead}
      {row}
      {(name || note) && <div class="arch-guide-now">{name && <h3>{name}{beside}</h3>}{note}</div>}
      {more && <div class="arch-guide-more">{more}</div>}
    </>}
  </section>;
}

interface Chip { name: string; cross?: boolean }

/** The steps in order as one row. The row scrolls when it is longer than the strip, and it keeps the current step in sight. */
function StepRow({ label, chips, index, onPick }: { label: string; chips: readonly Chip[]; index: number; onPick: (index: number) => void }) {
  const row = useRef<HTMLOListElement>(null);
  useEffect(() => {
    const el = row.current;
    const on = el?.querySelector<HTMLElement>('[aria-current]');
    // Only the row itself scrolls. The page and the board stay where they are.
    if (el && on) el.scrollLeft = Math.max(0, on.offsetLeft - el.offsetLeft - (el.clientWidth - on.offsetWidth) / 2);
  }, [index, chips.length]);
  return <ol class="arch-flow-steps" ref={row} aria-label={label}>
    {chips.map((chip, i) => <li key={i}>
      <button type="button" class={cx('arch-flow-step', i === index && 'on', chip.cross && 'cross')} aria-current={i === index ? 'step' : undefined} title={chip.name} onClick={() => onPick(i)}>
        <span class="n">{i + 1}</span><span class="name">{chip.name}</span>
      </button>
    </li>)}
  </ol>;
}

/** The evidence of a step or of a finding: each row opens the file at its line. */
export function EvidenceList({ evidence, onOpenSource }: { evidence: readonly ArchitectureEvidence[]; onOpenSource: (path: string, line: number) => void }) {
  if (!evidence.length) return null;
  return <ul class="arch-evidence" aria-label={t('architecture.guide.evidence')}>
    {evidence.map((e, i) => <li key={i}>
      <button type="button" class="link mono" onClick={() => onOpenSource(e.path, e.line)}>{e.path}{e.line > 0 && ':' + e.line}</button>
      {e.note && <span class="muted"> {e.note}</span>}
    </li>)}
  </ul>;
}

/** What a person changes in a step of a flow or a stop of the tour. */
export interface StepChange {
  /** The title of a stop of the tour. Empty for a step of a flow. */
  title: string;
  note: string;
  /** The item that a step of a flow shows instead. Null keeps the item. */
  item: ArchitectureCard | null;
}

/** How a strip edits its current step, as a correction of the person that outlives every refresh. */
export interface Editing {
  onSave: (change: StepChange) => void;
  /** Removes the person's edit of the current step. Absent when the step has none. */
  onUndo?: (() => void) | undefined;
  saving?: boolean | undefined;
  error?: string | null | undefined;
  /** How many edits of the flow or the tour the newest graph cannot apply, because their steps are gone. */
  lost?: number | undefined;
  /** The items that a step of a flow can show instead, found by what the person types. */
  targets?: readonly ArchitectureCard[] | undefined;
  onTargetQuery?: ((text: string) => void) | undefined;
}

/** The longest note of a step of a flow, of a stop, and the longest title of a stop, as the server keeps them. */
const STEP_NOTE = 400;
const STOP_NOTE = 2000;
const STOP_TITLE = 120;
const byteLength = (text: string): number => new TextEncoder().encode(text).length;

/**
 * Edit this step, or Undo my edit, for the top row of a strip, and the form that opens below the steps. A stop of the tour
 * has a title and a note. A step of a flow has a note, and the person may choose another item for it. The form stays open
 * while the edit is saved, and it closes once the server took it.
 */
function useEdit({ edit, stop, index, title, note, compact = false }: {
  edit?: Editing | undefined; stop: boolean; index: number; title: string; note: string; compact?: boolean | undefined;
}) {
  const [open, setOpen] = useState<number | null>(null);
  const [text, setText] = useState({ title, note });
  const [item, setItem] = useState<ArchitectureCard | null>(null);
  const [sent, setSent] = useState(false);
  const base = useId();
  const saving = !!edit?.saving;
  // The form belongs to one step. Another step closes it.
  useEffect(() => { if (open !== null && open !== index) setOpen(null); }, [index]);
  useEffect(() => {
    if (!sent || saving) return;
    setSent(false);
    if (!edit?.error) setOpen(null);
  }, [sent, saving]);
  if (!edit) return { editButton: null, editForm: null };
  const shown = open === index;
  const name = stop ? t('architecture.tour.edit') : t('architecture.flow.edit_step');
  const undo = stop ? t('architecture.tour.undo') : t('architecture.flow.undo_step');
  const begin = () => { setText({ title, note }); setItem(null); setOpen(index); };
  const button = (icon: string, label: string, run: () => void) => <button type="button" class={cx('btn sm', compact && 'icon')} disabled={saving}
    aria-label={compact ? label : undefined} title={compact ? label : undefined} onClick={run}><Icon name={icon} size={12} />{!compact && label}</button>;
  const long = byteLength(text.note) > (stop ? STOP_NOTE : STEP_NOTE) || byteLength(text.title) > STOP_TITLE;
  const ready = !saving && !long && (!stop || !!text.title.trim());
  const editButton = <>
    {!shown && button('pencil', name, begin)}
    {edit.onUndo && button('undo-2', undo, edit.onUndo)}
  </>;
  const editForm = (shown || !!edit.lost) && <>
    {!!edit.lost && <p class="arch-reach warn" role="note"><Icon name="triangle-alert" size={12} />
      {stop ? t('architecture.tour.edits_lost', { count: edit.lost }) : t('architecture.flow.edits_lost', { count: edit.lost })}</p>}
    {shown && <form class="arch-edit-step" aria-label={stop ? t('architecture.tour.edit_form', { step: index + 1 }) : t('architecture.flow.edit_form', { step: index + 1 })}
      onSubmit={(e) => { e.preventDefault(); if (!ready) return; setSent(true); edit.onSave({ title: text.title.trim(), note: text.note.trim(), item }); }}
      onKeyDown={(e) => { if (e.key === 'Escape' && !e.defaultPrevented) { e.preventDefault(); e.stopPropagation(); setOpen(null); } }}>
      {stop && <div class="field">
        <label for={base + '-title'}>{t('architecture.tour.stop_title')}</label>
        <input id={base + '-title'} class="input" type="text" maxLength={STOP_TITLE} disabled={saving} value={text.title} autoFocus
          onInput={(e) => { const title = e.currentTarget.value; setText((v) => ({ ...v, title })); }} />
      </div>}
      {!stop && <TargetPicker id={base + '-item'} label={t('architecture.flow.step_item')} targets={edit.targets ?? []} exclude="" value={item}
        disabled={saving} onQuery={edit.onTargetQuery} onPick={setItem} />}
      <div class="field">
        <label for={base + '-note'}>{stop ? t('architecture.tour.stop_note') : t('architecture.flow.step_note')}</label>
        <textarea id={base + '-note'} class="textarea" rows={2} disabled={saving} value={text.note}
          onInput={(e) => { const note = e.currentTarget.value; setText((v) => ({ ...v, note })); }} />
      </div>
      {long && <p class="archb-error" role="alert">{t('architecture.board.fix.too_long')}</p>}
      {edit.error && <p class="archb-error" role="alert">{edit.error}</p>}
      <div class="arch-actions">
        <button type="submit" class="btn sm primary" disabled={!ready}>{stop ? t('architecture.tour.save_stop') : t('architecture.flow.save_step')}</button>
        <button type="button" class="btn sm ghost" disabled={saving} onClick={() => setOpen(null)}>{t('architecture.flow.edit_cancel')}</button>
      </div>
    </form>}
  </>;
  return { editButton, editForm };
}

/** Start here: one stop of the guided tour. */
interface TourProps extends Stepper {
  stops: readonly ArchitectureTourStop[];
  /** The flow that the last stop offers, as Floorplan's tour ends by playing a real request. */
  next?: ArchitectureFlow | undefined;
  onItem: (id: string) => void;
  onFlow: (flowId: string) => void;
  /** Edits the current stop. Absent when the tour cannot be edited. */
  edit?: Editing | undefined;
}

export function TourStrip({ stops, next, onItem, onFlow, edit, ...stepper }: TourProps) {
  const at = stepIn(stepper.index, stops.length);
  const stop = stops[at];
  const { editButton, editForm } = useEdit({ edit, stop: true, index: at, title: stop?.title ?? '', note: stop?.note ?? '', compact: stepper.compact });
  if (!stop) return null;
  const last = at === stops.length - 1;
  const play = last && next && <button type="button" class="btn sm primary" onClick={() => onFlow(next.id)}>
    <Icon name="play" size={12} />{t('architecture.tour.play_flow', { title: next.title })}</button>;
  return <Strip label={t('architecture.tour.title')} icon="milestone" stepper={stepper} title={t('architecture.tour.title')}
    counter={t('architecture.tour.counter', { step: stepper.index + 1, total: stops.length })}
    kind={t('architecture.tour.title')}
    name={<button type="button" class="link" onClick={() => onItem(stop.itemId)}>{stop.title}</button>}
    beside={stop.correctionId && <span class="arch-edited"><Icon name="pencil" size={11} />{t('architecture.flow.edited')}</span>}
    note={stop.note && <p class="arch-guide-note">{stop.note}</p>}
    more={(play || editForm) && <>{play}{editForm}</>} keep={editButton} />;
}

/** How a strip keeps its steps as a flow of the graph, or lets go of a flow that the person saved. */
interface Keeping {
  /** Saves the steps as a flow under a title. Absent when the strip cannot be saved. */
  onSave?: ((title: string) => void) | undefined;
  /** Removes a flow that the person saved. */
  onForget?: (() => void) | undefined;
  /** True while a flow is saved or removed. */
  saving?: boolean | undefined;
}

/** The longest title of a saved flow, as the server keeps it. */
const SAVED_TITLE = 120;

/**
 * Save as a flow, or Remove this flow, for the top row of a strip, and the field for the title, which opens below the steps
 * while the person names the flow. A saved flow whose code is partly gone says how many steps it left out.
 */
function useKeep({ title, onSave, onForget, saving = false, dropped = 0, compact = false }: Keeping & { title: string; dropped?: number | undefined; compact?: boolean | undefined }) {
  const [text, setText] = useState<string | null>(null);
  const ready = !!text?.trim() && !saving;
  // A phone keeps these buttons to an icon with a name, so that the actions of the strip stay on one line.
  const button = (icon: string, name: string, run: () => void) => <button type="button" class={cx('btn sm', compact && 'icon')} disabled={saving} onClick={run}
    aria-label={compact ? name : undefined} title={compact ? name : undefined}><Icon name={icon} size={12} />{!compact && name}</button>;
  const keep = (onSave || onForget) && <>
    {onSave && text === null && button('pin', t('architecture.flow.save'), () => setText(title.slice(0, SAVED_TITLE)))}
    {onForget && button('trash-2', t('architecture.flow.forget'), onForget)}
  </>;
  const form = (text !== null || dropped > 0) && <div class="arch-keep">
    {dropped > 0 && <p class="arch-reach warn" role="note"><Icon name="triangle-alert" size={12} />{t('architecture.flow.dropped', { count: dropped })}</p>}
    {onSave && text !== null && <form class="arch-save-flow" aria-label={t('architecture.flow.save')}
      onSubmit={(e) => { e.preventDefault(); if (ready) { onSave(text.trim()); setText(null); } }}>
      <input class="input" type="text" value={text} maxLength={SAVED_TITLE} aria-label={t('architecture.flow.save_title')} autoFocus
        onInput={(e) => setText(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setText(null); } }} />
      <button type="submit" class="btn sm primary" disabled={!ready}>{t('architecture.flow.save_button')}</button>
      <button type="button" class="btn sm ghost" onClick={() => setText(null)}>{t('architecture.flow.save_cancel')}</button>
    </form>}
  </div>;
  return { keep, form };
}

interface FlowProps extends Stepper, Keeping {
  flow: ArchitectureFlow;
  onItem: (id: string) => void;
  onOpenSource: (path: string, line: number) => void;
  /** Edits the current step. Absent when the flow cannot be edited, such as a path that was only traced. */
  edit?: Editing | undefined;
}

/** The player of one flow: the steps in order, and the current step in words with its evidence. */
export function FlowStrip({ flow, onItem, onOpenSource, onSave, onForget, saving, edit, ...stepper }: FlowProps) {
  const { keep, form } = useKeep({ title: flow.title, onSave, onForget, saving, dropped: flow.droppedSteps, compact: stepper.compact });
  const index = stepIn(stepper.index, flow.steps.length);
  const step = flow.steps[index];
  const { editButton, editForm } = useEdit({ edit, stop: false, index, title: '', note: step?.note ?? '', compact: stepper.compact });
  if (!step) return null;
  const reach = stepReach(step, index);
  const crossing = crossingText(flow.steps, index);
  const origin = originWord(flow.origin);
  return <Strip label={t('architecture.flow.player', { title: flow.title })} icon="route" stepper={stepper} title={flow.title}
    counter={t('architecture.flow.counter', { step: index + 1, total: flow.steps.length })}
    kind={<>{flow.title}{origin && <span class="muted"> · {origin}</span>}</>}
    name={<button type="button" class="link" onClick={() => onItem(step.itemId)}>{step.label || step.itemId}</button>}
    beside={(step.process || step.correctionId) && <>{step.process && <span class="tag">{step.process}</span>}
      {step.correctionId && <span class="arch-edited"><Icon name="pencil" size={11} />{t('architecture.flow.edited')}</span>}</>}
    flag={crossing && <span class="arch-cross-mark" role="img" aria-label={crossing} title={crossing}><Icon name="arrow-right-from-line" size={13} /></span>}
    row={<StepRow label={t('architecture.flow.steps')} index={index} onPick={stepper.onStep}
      chips={flow.steps.map((s, i) => ({ name: s.label || s.itemId, cross: i > 0 && s.crossesProcess }))} />}
    note={step.note && <p class="arch-guide-note">{step.note}</p>}
    more={<>
      {crossing && <p class="arch-cross"><Icon name="arrow-right-from-line" size={12} />{crossing}</p>}
      <p class={cx('arch-reach', reach.tone)}>{reach.text}</p>
      <EvidenceList evidence={step.evidence} onOpenSource={onOpenSource} />
      {form}
      {editForm}
    </>} keep={(editButton || keep) && <>{editButton}{keep}</>} />;
}

interface AnswerProps extends Stepper, Keeping {
  answer: ArchitectureAnswer;
  /** The last answers, newest first, so that the person can show an earlier one again. */
  answers: readonly ArchitectureAnswer[];
  /** The names of the items of the answer, as far as the page knows them. */
  labels: ReadonlyMap<string, string>;
  /** True while the panel beside the board shows the whole answer. */
  whole: boolean;
  onWhole: () => void;
  onAnswer: (id: string) => void;
  onItem: (id: string) => void;
  /** Asks one of the questions that the agent offered next. */
  onFollowUp: (question: string) => void;
}

/** The questions that the agent offered next. Choosing one asks it. */
function FollowUps({ answer, onFollowUp }: { answer: ArchitectureAnswer; onFollowUp: (question: string) => void }) {
  if (answer.followUps.length === 0) return null;
  return <ul class="arch-follow-ups" aria-label={t('architecture.answer.follow_ups')}>
    {answer.followUps.map((question) => <li key={question}>
      <button type="button" class="btn sm" onClick={() => onFollowUp(question)}><Icon name="corner-down-right" size={12} />{question}</button>
    </li>)}
  </ul>;
}

/** The name of an answer: its title, or its first words for an answer without one. */
export const answerName = (answer: ArchitectureAnswer): string => answer.title || firstWords(answer.text).slice(0, 48);

/**
 * One answer of the agent, as the same player as a flow: the first words of the answer, its items in one row, and the
 * current item with its note. The whole text and the whole list open in a panel beside the board, so that a long
 * answer never takes the height of the board.
 */
export function AnswerStrip({ answer, answers, labels, whole, onWhole, onAnswer, onItem, onFollowUp, onSave, saving, ...stepper }: AnswerProps) {
  const { keep, form } = useKeep({ title: answerName(answer), onSave, saving, compact: stepper.compact });
  const index = stepIn(stepper.index, answer.items.length);
  const steps = answer.walkthrough ? stepper : { ...stepper, total: 1 };
  const item = answer.walkthrough ? answer.items[index] : undefined;
  const nameOf = (id: string) => labels.get(id) ?? id;
  return <Strip label={t('architecture.answer.title')} icon="sparkles" stepper={steps} title={answer.title || t('architecture.answer.title')}
    counter={t('architecture.answer.counter', { step: index + 1, total: answer.items.length })}
    kind={answers.length > 1
      ? <select class="select arch-answer-pick" aria-label={t('architecture.answer.pick')} value={answer.id} onChange={(e) => onAnswer(e.currentTarget.value)}>
        {answers.map((a, i) => <option key={a.id} value={a.id}>{i === 0 ? t('architecture.answer.newest') : t('architecture.answer.earlier', { number: i + 1 })}{' · '}{answerName(a)}</option>)}
      </select>
      : <span class="arch-answer-name">{answer.title || t('architecture.answer.title')}</span>}
    action={<button type="button" class="link arch-answer-whole" aria-expanded={whole} onClick={onWhole}>{t('architecture.answer.show_all')}</button>}
    // The strip shows plain words. The panel of the whole answer formats the text of the agent.
    lead={<p class="arch-answer-lead">{firstWords(answer.text)}</p>}
    row={answer.items.length > 0 && <StepRow label={t('architecture.answer.items')} index={answer.walkthrough ? index : -1}
      onPick={(i) => (answer.walkthrough ? stepper.onStep(i) : onItem(answer.items[i]!.itemId))}
      chips={answer.items.map((one) => ({ name: nameOf(one.itemId) }))} />}
    name={item && <button type="button" class="link" onClick={() => onItem(item.itemId)}>{nameOf(item.itemId)}</button>}
    note={item?.note && <p class="arch-guide-note">{item.note}</p>}
    more={(answer.followUps.length > 0 || form) && <>
      {answer.followUps.length > 0 && <FollowUps answer={answer} onFollowUp={onFollowUp} />}
      {form}
    </>} keep={keep} />;
}

interface FindingProps extends Stepper {
  finding: ArchitectureFinding;
  /** The names of the items of the finding, as far as the page knows them. */
  labels: ReadonlyMap<string, string>;
  onItem: (id: string) => void;
  onOpenSource: (path: string, line: number) => void;
  /** Puts a request to fix the finding on the clipboard. It resolves to false when the browser refused. */
  onCopy: () => Promise<boolean>;
}

/** A health finding on the board: every item of it is marked together, and the strip names them, as Floorplan's Show on map does. */
export function FindingStrip({ finding, labels, onItem, onOpenSource, onCopy, ...stepper }: FindingProps) {
  const [copied, setCopied] = useState<'' | 'yes' | 'no'>('');
  useEffect(() => { if (!copied) return; const timer = setTimeout(() => setCopied(''), 4000); return () => clearTimeout(timer); }, [copied]);
  const nameOf = (id: string) => labels.get(id) ?? id;
  const one = finding.itemIds.length === 1 ? finding.itemIds[0] : undefined;
  return <Strip label={t('architecture.findings.strip', { title: finding.title })} icon="shield-alert" stepper={{ ...stepper, total: 1 }} title={finding.title}
    counter={t('architecture.findings.counter', { count: finding.itemIds.length })}
    kind={<span class="arch-answer-name">{finding.title}</span>}
    action={<button type="button" class="link arch-copy-request" onClick={() => void onCopy().then((ok) => setCopied(ok ? 'yes' : 'no'))}>
      <Icon name={copied === 'yes' ? 'check' : 'copy'} size={12} />{t('architecture.findings.copy_request')}</button>}
    lead={<p class="arch-answer-lead">{finding.detail}</p>}
    row={finding.itemIds.length > 1 && <StepRow label={t('architecture.findings.items')} index={-1}
      onPick={(i) => onItem(finding.itemIds[i]!)} chips={finding.itemIds.map((id) => ({ name: nameOf(id) }))} />}
    name={one && <button type="button" class="link" onClick={() => onItem(one)}>{nameOf(one)}</button>}
    more={<>
      {copied && <p class="arch-guide-note" role="status">{copied === 'yes' ? t('architecture.findings.copied') : t('architecture.findings.copy_failed')}</p>}
      <EvidenceList evidence={one ? findingEvidenceOf(finding, one).concat(finding.evidence.filter((e) => 'f:' + e.path !== one)) : finding.evidence} onOpenSource={onOpenSource} />
    </>} />;
}

interface WholeAnswerProps {
  answer: ArchitectureAnswer;
  labels: ReadonlyMap<string, string>;
  /** The current item of a walkthrough, or minus one. */
  index: number;
  onStep: (index: number) => void;
  onItem: (id: string) => void;
  onChat: () => void;
  onClose: () => void;
  onFollowUp: (question: string) => void;
}

/** The whole answer beside the board: the text as the agent wrote it, and every item with its note. */
export function WholeAnswer({ answer, labels, index, onStep, onItem, onChat, onClose, onFollowUp }: WholeAnswerProps) {
  return <aside class="arch-list arch-whole" aria-label={t('architecture.answer.whole')}>
    <header class="arch-list-head">
      <Icon name="sparkles" size={14} class="faint" />
      <h3>{answer.title || t('architecture.answer.whole')}</h3>
      <button type="button" class="btn sm ghost icon" aria-label={t('architecture.answer.close_whole')} onClick={onClose}><Icon name="x" size={14} /></button>
    </header>
    <div class="arch-list-body">
      {/* The text is an agent's, so it is formatted in the mode that makes no link and offers no action. */}
      <div class="arch-answer-text"><Rich mode="inert" text={answer.text} /></div>
      {answer.items.length > 0 && <ol class="arch-answer-items" aria-label={t('architecture.answer.all_items')}>
        {answer.items.map((item, i) => <li key={item.itemId + i}>
          <button type="button" class={cx('arch-flow-step', i === index && 'on')} aria-current={i === index ? 'step' : undefined}
            onClick={() => (answer.walkthrough ? onStep(i) : onItem(item.itemId))}>
            <span class="n">{i + 1}</span><span class="name">{labels.get(item.itemId) ?? item.itemId}</span>
          </button>
          {item.note && <span class="muted"> {item.note}</span>}
        </li>)}
      </ol>}
      {answer.unknownItems.length > 0 && <p class="arch-note warn">{t('architecture.answer.unknown_items', { count: answer.unknownItems.length, items: answer.unknownItems.join(', ') })}</p>}
      <FollowUps answer={answer} onFollowUp={onFollowUp} />
      <button type="button" class="btn sm arch-more" onClick={onChat}><Icon name="message-square" size={13} />{t('architecture.answer.open_chat')}</button>
    </div>
  </aside>;
}

/** A strip that only says something, such as a path that is still traced or that does not exist. */
export function NoteStrip({ text, busy, icon = 'route', label, onClose, onBack }: {
  text: string; busy?: boolean; icon?: string; label?: string; onClose: () => void; onBack?: (() => void) | undefined;
}) {
  return <section class="arch-guide" aria-label={label ?? t('architecture.flow.trace')} aria-busy={busy}>
    <div class="arch-guide-top">
      <Icon name={busy ? 'loader-circle' : icon} size={15} class={cx('faint', busy && 'spin')} />
      <p class="arch-guide-note" role="status">{text}</p>
      <span class="arch-guide-gap" />
      <div class="arch-guide-steps">
        {onBack && <button type="button" class="btn sm" onClick={onBack}><Icon name="undo-2" size={12} />{t('architecture.guide.back_to_where_i_was')}</button>}
        <button type="button" class="btn sm ghost icon" aria-label={t('architecture.guide.close')} onClick={onClose}><Icon name="x" size={14} /></button>
      </div>
    </div>
  </section>;
}
