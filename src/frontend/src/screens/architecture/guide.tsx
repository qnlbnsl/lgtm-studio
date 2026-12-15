// What leads the board: the guided tour, the player of a flow, and the card of an answer.
//
// Each of the three is one strip above the board. The strip explains the current step in words, and the page moves
// the board and marks the cards. The strips hold no data of the server. They are driven by props, and every step is a
// change of the address, so a reload returns to the same step.
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import type { ArchitectureAnswer, ArchitectureEvidence, ArchitectureFlow, ArchitectureTourStop } from '@lgtm/api/architecture';
import { cx, Icon } from '../../lib';
import { t } from '../../texts';
import { Rich } from '../../ui';
import { crossingText, originWord, stepIn, stepReach } from './logic';

interface Stepper {
  index: number;
  total: number;
  onStep: (index: number) => void;
  /** Ends the strip and leaves the board where it is. */
  onClose: () => void;
  /** Ends the strip and returns the board to where the person was. Absent when the board never moved. */
  onBack?: (() => void) | undefined;
}

/** Previous, the counter, next, back and close. The arrow keys step while the focus is inside the strip. */
function Steps({ index, total, onStep, onClose, onBack, counter }: Stepper & { counter: string }) {
  return <div class="arch-guide-steps">
    {total > 1 && <>
      <button type="button" class="btn sm icon" aria-label={t('architecture.guide.previous')} disabled={index <= 0} onClick={() => onStep(index - 1)}><Icon name="chevron-left" size={14} /></button>
      <span class="arch-guide-count" aria-live="polite">{counter}</span>
      <button type="button" class="btn sm icon" aria-label={t('architecture.guide.next')} disabled={index >= total - 1} onClick={() => onStep(index + 1)}><Icon name="chevron-right" size={14} /></button>
    </>}
    {onBack && <button type="button" class="btn sm" onClick={onBack}><Icon name="undo-2" size={12} />{t('architecture.guide.back_to_where_i_was')}</button>}
    <button type="button" class="btn sm ghost icon" aria-label={t('architecture.guide.close')} onClick={onClose}><Icon name="x" size={14} /></button>
  </div>;
}

function Strip({ label, icon, stepper, children }: { label: string; icon: string; stepper: Stepper; children: ComponentChildren }) {
  const { index, total, onStep } = stepper;
  return <section class="arch-guide" aria-label={label} onKeyDown={(e) => {
    const target = e.target as HTMLElement;
    if (e.defaultPrevented || target.closest('input, textarea, select')) return;
    if (e.key === 'ArrowRight' && index < total - 1) { e.preventDefault(); onStep(index + 1); }
    else if (e.key === 'ArrowLeft' && index > 0) { e.preventDefault(); onStep(index - 1); }
    else if (e.key === 'Escape') { e.preventDefault(); stepper.onClose(); }
  }}>
    <Icon name={icon} size={15} class="faint" />
    {children}
  </section>;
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

/** Start here: one stop of the guided tour. */
export function TourStrip({ stops, onItem, ...stepper }: Stepper & { stops: readonly ArchitectureTourStop[]; onItem: (id: string) => void }) {
  const stop = stops[stepIn(stepper.index, stops.length)];
  if (!stop) return null;
  return <Strip label={t('architecture.tour.title')} icon="milestone" stepper={stepper}>
    <div class="arch-guide-body">
      <p class="arch-guide-kind">{t('architecture.tour.title')}</p>
      <h3><button type="button" class="link" onClick={() => onItem(stop.itemId)}>{stop.title}</button></h3>
      <p>{stop.note}</p>
    </div>
    <Steps {...stepper} counter={t('architecture.tour.counter', { step: stepper.index + 1, total: stops.length })} />
  </Strip>;
}

interface FlowProps extends Stepper {
  flow: ArchitectureFlow;
  onItem: (id: string) => void;
  onOpenSource: (path: string, line: number) => void;
}

/** The player of one flow: the steps in order, and the current step in words with its evidence. */
export function FlowStrip({ flow, onItem, onOpenSource, ...stepper }: FlowProps) {
  const index = stepIn(stepper.index, flow.steps.length);
  // On a narrow page the steps are one row that scrolls, so the current step is brought into view.
  const row = useRef<HTMLOListElement>(null);
  useEffect(() => { row.current?.querySelector('[aria-current]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' }); }, [flow.id, index]);
  const step = flow.steps[index];
  if (!step) return null;
  const reach = stepReach(step, index);
  const crossing = crossingText(flow.steps, index);
  const origin = originWord(flow.origin);
  return <Strip label={t('architecture.flow.player', { title: flow.title })} icon="route" stepper={stepper}>
    <div class="arch-guide-body">
      <p class="arch-guide-kind">{flow.title}{origin && <span class="muted"> · {origin}</span>}</p>
      <ol class="arch-flow-steps" ref={row} aria-label={t('architecture.flow.steps')}>
        {flow.steps.map((s, i) => <li key={i}>
          <button type="button" class={cx('arch-flow-step', i === index && 'on', i > 0 && s.crossesProcess && 'cross')} aria-current={i === index ? 'step' : undefined}
            title={s.label || s.itemId} onClick={() => stepper.onStep(i)}>
            <span class="n">{i + 1}</span><span class="name">{s.label || s.itemId}</span>
          </button>
        </li>)}
      </ol>
      <h3><button type="button" class="link" onClick={() => onItem(step.itemId)}>{step.label || step.itemId}</button>
        {step.process && <span class="tag">{step.process}</span>}</h3>
      {step.note && <p>{step.note}</p>}
      {crossing && <p class="arch-cross"><Icon name="arrow-right-from-line" size={12} />{crossing}</p>}
      <p class={cx('arch-reach', reach.tone)}>{reach.text}</p>
      <EvidenceList evidence={step.evidence} onOpenSource={onOpenSource} />
    </div>
    <Steps {...stepper} counter={t('architecture.flow.counter', { step: index + 1, total: flow.steps.length })} />
  </Strip>;
}

interface AnswerProps extends Stepper {
  answer: ArchitectureAnswer;
  /** The last answers, newest first, so that the person can show an earlier one again. */
  answers: readonly ArchitectureAnswer[];
  /** The names of the items of the answer, as far as the page knows them. */
  labels: ReadonlyMap<string, string>;
  onAnswer: (id: string) => void;
  onItem: (id: string) => void;
  onChat: () => void;
}

/** One answer of the agent: its text, the items that the board marks, and the earlier answers. */
export function AnswerStrip({ answer, answers, labels, onAnswer, onItem, onChat, ...stepper }: AnswerProps) {
  const [whole, setWhole] = useState(false);
  const long = answer.text.length > 280;
  const index = stepIn(stepper.index, answer.items.length);
  const steps = answer.walkthrough ? stepper : { ...stepper, total: 1 };
  return <Strip label={t('architecture.answer.title')} icon="sparkles" stepper={steps}>
    <div class="arch-guide-body">
      <p class="arch-guide-kind">
        {answers.length > 1
          ? <select class="select arch-answer-pick" aria-label={t('architecture.answer.pick')} value={answer.id} onChange={(e) => onAnswer(e.currentTarget.value)}>
            {answers.map((a, i) => <option key={a.id} value={a.id}>{i === 0 ? t('architecture.answer.newest') : t('architecture.answer.earlier', { number: i + 1 })}{' · '}{a.text.slice(0, 48)}</option>)}
          </select>
          : t('architecture.answer.title')}
      </p>
      {/* The text is an agent's, so it is formatted in the mode that makes no link and offers no action. */}
      <div class={cx('arch-answer-text', long && !whole && 'clamp')}><Rich mode="inert" text={answer.text} /></div>
      {long && <button type="button" class="link" aria-expanded={whole} onClick={() => setWhole(!whole)}>{whole ? t('architecture.answer.show_less') : t('architecture.answer.show_all')}</button>}
      {answer.items.length > 0 && <ol class="arch-answer-items" aria-label={t('architecture.answer.items')}>
        {answer.items.map((item, i) => <li key={item.itemId + i}>
          <button type="button" class={cx('arch-flow-step', answer.walkthrough && i === index && 'on')} aria-current={answer.walkthrough && i === index ? 'step' : undefined}
            onClick={() => (answer.walkthrough ? stepper.onStep(i) : onItem(item.itemId))}>
            <span class="n">{i + 1}</span><span class="name">{labels.get(item.itemId) ?? item.itemId}</span>
          </button>
          {item.note && <span class="muted"> {item.note}</span>}
        </li>)}
      </ol>}
      {answer.unknownItems.length > 0 && <p class="arch-note warn">{t('architecture.answer.unknown_items', { count: answer.unknownItems.length, items: answer.unknownItems.join(', ') })}</p>}
      <button type="button" class="link" onClick={onChat}>{t('architecture.answer.open_chat')}</button>
    </div>
    <Steps {...steps} counter={t('architecture.answer.counter', { step: index + 1, total: answer.items.length })} />
  </Strip>;
}

/** A strip that only says something, such as a path that is still traced or that does not exist. */
export function NoteStrip({ text, busy, onClose, onBack }: { text: string; busy?: boolean; onClose: () => void; onBack?: (() => void) | undefined }) {
  return <section class="arch-guide" aria-label={t('architecture.flow.trace')} aria-busy={busy}>
    <Icon name={busy ? 'loader-circle' : 'route'} size={15} class={cx('faint', busy && 'spin')} />
    <div class="arch-guide-body"><p role="status">{text}</p></div>
    <Steps index={0} total={1} onStep={() => {}} onClose={onClose} onBack={onBack} counter="" />
  </section>;
}
