// The details of one item of the map: what it is in plain language, where it is, what it uses and what uses it,
// the source that supports this, and the forms that correct it.
import { useMemo, useState } from 'preact/hooks';
import {
  ArchitectureBasis as Basis, ArchitectureCorrectionKind as Fix, ArchitectureItemKind as Kind, ArchitectureLinkKind as LinkKind, ArchitectureStatus as Status,
  type ArchitectureCard, type ArchitectureCorrection, type ArchitectureFinding, type ArchitectureItem, type ArchitectureNeighbor,
} from '@lgtm/api/architecture';
import { Icon, cx, uid } from '../../../lib';
import { t } from '../../../texts';
import { CardRow, EvidenceList, MoreList, Section, TargetPicker } from './parts';
import type { CorrectionDraft, ItemPanelProps } from './types';
import { FIXES, LINK_KINDS, STATUSES, badged, basisName, cardIcon, cardKind, cardTitle, findingKindName, fixName, linkKindName, partsText, sentence, sourceText, statusName, technicalWords } from './words';
import '../../../css/architecture-board.css';

/** The contract allows 2,000 bytes for the text of a correction. */
const TEXT_LIMIT = 2000;
const bytes = (text: string): number => new TextEncoder().encode(text).length;

const SEVERITY = [
  { icon: 'info', tone: 'note', name: () => t('architecture.board.finding.note') },
  { icon: 'triangle-alert', tone: 'warning', name: () => t('architecture.board.finding.warning') },
  { icon: 'circle-alert', tone: 'problem', name: () => t('architecture.board.finding.problem') },
] as const;

/** How a neighbour is connected, in words: the kinds, whether the scan saw it, and whether it crosses a process boundary. */
function neighbourWords(n: ArchitectureNeighbor): string {
  return sentence([
    partsText(n.parts) || (n.card ? cardKind(n.card) : ''),
    n.basis !== Basis.OBSERVED && n.basis !== Basis.UNSPECIFIED && basisName(n.basis),
    n.crossesProcess && t('architecture.board.link.crosses'),
  ]);
}

function describedBy(who: string): string | null {
  if (who === 'agent') return t('architecture.board.item.by_agent');
  if (who === 'scan') return t('architecture.board.item.by_scan');
  if (who === 'person') return t('architecture.board.item.by_person');
  return null;
}

/** What a saved correction changed, in one line. */
function correctionText(c: ArchitectureCorrection, name: (id: string) => string): string {
  if (c.kind === Fix.STATUS) return statusName(c.status);
  if (c.kind === Fix.MOVE) return t('architecture.board.fix.to', { label: name(c.toItemId) });
  if (c.kind === Fix.ADD_LINK || c.kind === Fix.HIDE_LINK) return t('architecture.board.link.title', { from: name(c.itemId), to: name(c.toItemId) });
  if (c.kind === Fix.EDIT_TOUR_STOP) return c.title;
  if (c.kind === Fix.EDIT_FLOW_STEP) return c.text || name(c.toItemId);
  return c.text;
}

export function ItemPanel({ item, loading, flows, screens = [], onScreen, targets = [], onTargetQuery, saving = false, error = null, onNavigate, onOpenSource, onAsk, onTrace, onCorrect, onRemoveCorrection, onFlow, onBuild, review = [], onClose }: ItemPanelProps) {
  const card = item?.card ?? null;
  // The build request of a planned part says whether it reached the clipboard, for the item it was copied from.
  const [copied, setCopied] = useState<{ id: string; ok: boolean } | null>(null);
  // The field for the other end of a traced path is open for one item. Another item starts with it closed.
  const [tracingFor, setTracingFor] = useState<string | null>(null);
  const tracing = !!card && tracingFor === card.id;
  const setTracing = (on: boolean) => setTracingFor(on && card ? card.id : null);
  const base = useMemo(() => uid('archb-item'), []);

  if (!item || !card) return <aside class="archb-panel" aria-label={t('architecture.board.item.region')} aria-busy={loading ? 'true' : undefined}>
    <header class="archb-panel-head">
      <h2>{t('architecture.board.item.region')}</h2>
      <button type="button" class="icon-btn" aria-label={t('architecture.board.item.close')} onClick={() => onClose()}><Icon name="x" size={16} /></button>
    </header>
    <div class="archb-panel-body">
      {loading ? <p class="archb-panel-state" role="status"><Icon name="loader-circle" size={14} class="spin" />{t('architecture.board.item.loading')}</p>
        : <p class="archb-panel-state">{t('architecture.board.item.none')}</p>}
    </div>
  </aside>;

  const title = cardTitle(card);
  const names = new Map<string, string>([[card.id, title]]);
  for (const n of [...item.uses, ...item.usedBy]) if (n.card) names.set(n.card.id, cardTitle(n.card));
  for (const c of targets) names.set(c.id, cardTitle(c));
  const name = (id: string) => names.get(id) ?? id;
  const paragraphs = item.details.split(/\n\s*\n/).map((p) => p.trim()).filter(Boolean);
  const by = describedBy(item.describedBy);
  const parents = item.breadcrumbs.filter((c) => c.id !== card.id);
  const flowTitle = (id: string) => flows?.find((f) => f.id === id)?.title ?? id;

  const neighbours = (list: ArchitectureNeighbor[], total: number, heading: string) => {
    const shown = list.filter((n) => n.card);
    return <Section title={heading} count={Math.max(total, shown.length)}>
      {shown.length === 0 ? <p class="archb-none">{t('architecture.board.item.no_links')}</p>
        : <MoreList items={shown} label={heading} row={(n) => <CardRow card={n.card!} detail={neighbourWords(n)} onPick={onNavigate} />} />}
      {total > shown.length && shown.length > 0 && <p class="archb-hint">{t('architecture.board.list.partial', { shown: shown.length, total })}</p>}
    </Section>;
  };

  return <aside class="archb-panel" aria-label={t('architecture.board.item.region_of', { label: title })} aria-busy={loading ? 'true' : undefined} data-item={card.id}>
    <header class="archb-panel-head">
      <Icon name={cardIcon(card)} size={16} />
      <h2 class={cx(card.kind === Kind.ENDPOINT && 'mono')}>{title}</h2>
      <button type="button" class="icon-btn" aria-label={t('architecture.board.item.close')} onClick={() => onClose()}><Icon name="x" size={16} /></button>
    </header>
    <div class="archb-panel-body">
      <div class="archb-panel-lead">
        <p class="archb-badges">
          <span class="badge outline">{cardKind(card)}</span>
          {badged(card.status) && <span class="badge warn">{statusName(card.status)}</span>}
          {card.planned && <span class="badge outline archb-planned-badge">{t('architecture.board.card.planned')}</span>}
          {card.entryPoint && <span class="badge info"><Icon name="log-in" size={11} />{t('architecture.board.card.entry')}</span>}
          {card.corrected && <span class="badge"><Icon name="pencil" size={11} />{t('architecture.board.item.corrected')}</span>}
          {card.changed > 0 && <span class="badge"><Icon name="file-diff" size={11} />{t('architecture.board.card.changed', { count: card.changed })}</span>}
        </p>
        {card.summary ? <p class="archb-summary">{card.summary}</p> : <p class="archb-none">{t('architecture.board.item.no_summary')}</p>}
        {technicalWords() && card.technical && <p class="archb-summary archb-technical"><b>{t('architecture.board.item.technical')}</b> {card.technical}</p>}
        {item.descriptionOutdated && <p class="archb-hint warn" role="note"><Icon name="history" size={12} />{t('architecture.board.item.outdated')}</p>}
        {paragraphs.map((p, i) => <p key={i} class="archb-detail">{p}</p>)}
        {by && <p class="archb-hint">{by}</p>}
        <div class="archb-actions">
          {item.openPath && <button type="button" class="btn sm" onClick={() => onOpenSource(item.openPath, item.openLine)}><Icon name="file-code" size={14} />{t('architecture.board.item.open_source')}</button>}
          {card.planned && onBuild && <button type="button" class="btn sm primary" onClick={() => void onBuild(item).then((ok) => setCopied({ id: card.id, ok }))}>
            <Icon name={copied?.id === card.id && copied.ok ? 'check' : 'copy'} size={14} />
            {copied?.id === card.id && copied.ok ? t('architecture.blueprint.build_copied') : t('architecture.blueprint.build_this')}
          </button>}
          {!card.planned && <button type="button" class="btn sm" onClick={() => onAsk(card.id)}><Icon name="message-square" size={14} />{t('architecture.board.item.ask')}</button>}
          <button type="button" class="btn sm" aria-expanded={tracing} onClick={() => setTracing(!tracing)}><Icon name="route" size={14} />{t('architecture.board.item.trace')}</button>
        </div>
        {copied?.id === card.id && !copied.ok && <p class="archb-error" role="alert">{t('architecture.blueprint.build_not_copied')}</p>}
        {tracing && <TargetPicker id={base + '-trace'} label={t('architecture.board.item.trace_to', { label: title })} targets={targets} exclude={card.id} value={null}
          onQuery={onTargetQuery} onPick={(to) => { if (to) { setTracing(false); onTrace(card.id, to.id); } }} />}
      </div>

      {review.length > 0 && <Section title={t('architecture.review.on_part')} count={review.length} class="archb-review">
        <ul class="archb-list" aria-label={t('architecture.review.on_part')}>{review.map((f, i) => <li key={i} class="archb-review-finding">
          <p><span class="badge warn">{findingKindName(f.kind)}</span> <strong>{f.title}</strong></p>
          {f.itemId !== card.id && f.toItemId !== card.id && <p class="archb-hint">{t('architecture.review.inside')}{' '}
            <button type="button" class="link" onClick={() => onNavigate(f.itemId)}>{f.itemLabel}</button></p>}
          <p class="archb-detail">{f.detail}</p>
          {f.toItemId && <p class="archb-hint">{t('architecture.review.depends', { from: f.itemLabel, to: f.toItemLabel })}</p>}
        </li>)}</ul>
      </Section>}

      <Section title={t('architecture.board.item.where')}>
        <dl class="archb-facts">
          {parents.length > 0 && <><dt>{t('architecture.board.item.inside')}</dt><dd class="archb-trail">{parents.map((c, i) => <span key={c.id}>
            {i > 0 && <Icon name="chevron-right" size={11} />}<button type="button" class="link" onClick={() => onNavigate(c.id)}>{c.label}</button>
          </span>)}</dd></>}
          {card.path && <><dt>{t('architecture.board.item.path')}</dt><dd>{item.openPath
            ? <button type="button" class="link mono archb-path" onClick={() => onOpenSource(item.openPath, item.openLine)}>{sourceText(card.path, card.line)}</button>
            : <span class="mono archb-path">{sourceText(card.path, card.line)}</span>}</dd></>}
          {card.kind === Kind.ENDPOINT && card.address && <><dt>{t('architecture.board.item.address')}</dt><dd class="mono">{(card.method ? card.method + ' ' : '') + card.address}</dd></>}
          {card.process && <><dt>{t('architecture.board.item.process')}</dt><dd>{card.process}</dd></>}
          {card.language && <><dt>{t('architecture.board.item.language')}</dt><dd>{card.language}</dd></>}
          {(card.files > 0 || card.lines > 0) && <><dt>{t('architecture.board.item.size')}</dt><dd class="num">{sentence([card.files > 0 && t('architecture.board.card.files', { count: card.files }), card.lines > 0 && t('architecture.board.item.lines', { count: card.lines })])}</dd></>}
        </dl>
      </Section>

      {neighbours(item.uses, item.usesTotal, t('architecture.board.item.uses'))}
      {neighbours(item.usedBy, item.usedByTotal, t('architecture.board.item.used_by'))}

      {item.endpoints.length > 0 && <Section title={t('architecture.board.item.endpoints')} count={item.endpoints.length}>
        <MoreList items={item.endpoints} label={t('architecture.board.item.endpoints')} row={(c) => <CardRow card={c} detail={sentence([c.summary || c.label, c.path && sourceText(c.path, c.line)])} onPick={onNavigate} />} />
      </Section>}
      {item.symbols.length > 0 && <Section title={t('architecture.board.item.symbols')} count={item.symbols.length}>
        <MoreList items={item.symbols} label={t('architecture.board.item.symbols')} row={(c) => <CardRow card={c} detail={sentence([c.detailKind || cardKind(c), c.line > 0 && t('architecture.board.item.line', { line: c.line })])} onPick={onNavigate} />} />
      </Section>}

      {item.evidence.length > 0 && <Section title={t('architecture.board.item.evidence')} count={item.evidence.length}>
        <EvidenceList evidence={item.evidence} onOpenSource={onOpenSource} label={t('architecture.board.item.evidence')} />
      </Section>}

      {item.findings.length > 0 && <Section title={t('architecture.board.item.findings')} count={item.findings.length}>
        <MoreList items={item.findings} limit={3} label={t('architecture.board.item.findings')} row={(f: ArchitectureFinding) => {
          const severity = SEVERITY[Math.min(3, Math.max(1, f.severity)) - 1]!;
          return <article class="archb-finding" data-severity={severity.tone}>
            <h4><Icon name={severity.icon} size={14} /><span class="archb-finding-level">{severity.name()}</span>{f.title}</h4>
            {f.detail && <p>{f.detail}</p>}
            {f.evidence.length > 0 && <EvidenceList evidence={f.evidence} onOpenSource={onOpenSource} label={t('architecture.board.item.finding_evidence', { title: f.title })} />}
          </article>;
        }} />
      </Section>}

      {item.flowIds.length > 0 && <Section title={t('architecture.board.item.flows')} count={item.flowIds.length}>
        <MoreList items={item.flowIds} label={t('architecture.board.item.flows')} row={(id) => (onFlow
          ? <button type="button" class="archb-row" onClick={() => onFlow(id)}><Icon name="workflow" size={14} /><span class="archb-row-text"><b>{flowTitle(id)}</b></span><Icon name="chevron-right" size={12} class="archb-row-go" /></button>
          : <span class="archb-row static"><Icon name="workflow" size={14} /><span class="archb-row-text"><b>{flowTitle(id)}</b></span></span>)} />
      </Section>}

      {screens.length > 0 && <Section title={t('architecture.board.item.screens')} count={screens.length}>
        <MoreList items={screens} label={t('architecture.board.item.screens')} row={(screen) => {
          const inner = <><Icon name="monitor" size={14} /><span class="archb-row-text"><b>{screen.label || screen.route || screen.path}</b>
            {screen.route && <span class="mono">{screen.route}</span>}</span></>;
          return onScreen
            ? <button type="button" class="archb-row" onClick={() => onScreen(screen)}>{inner}<Icon name="chevron-right" size={12} class="archb-row-go" /></button>
            : <span class="archb-row static">{inner}</span>;
        }} />
      </Section>}

      {item.notes.length > 0 && <Section title={t('architecture.board.item.notes')} count={item.notes.length}>
        <MoreList items={item.notes} limit={4} label={t('architecture.board.item.notes')} row={(note) => <p class="archb-note"><Icon name="pin" size={12} />{note}</p>} />
      </Section>}

      {!card.planned && <Section title={t('architecture.board.item.corrections')} count={item.corrections.length} class="archb-corrections">
        {item.corrections.length > 0 && <MoreList items={item.corrections} label={t('architecture.board.item.corrections')} row={(c) => {
          const what = sentence([fixName(c.kind), correctionText(c, name)]);
          return <div class="archb-correction" data-applied={c.applied}>
            <span class="archb-row-text"><b>{fixName(c.kind)}</b><small>{correctionText(c, name)}</small>{!c.applied && <small class="archb-unapplied"><Icon name="circle-alert" size={11} />{t('architecture.board.fix.unapplied')}</small>}{c.applied && c.needsReview && <small class="archb-unapplied"><Icon name="history" size={11} />{t('architecture.board.fix.review')}</small>}</span>
            <button type="button" class="icon-btn sm" disabled={saving} aria-label={t('architecture.board.fix.remove', { what })} title={t('architecture.board.fix.remove_short')} onClick={() => onRemoveCorrection(c.id)}><Icon name="trash-2" size={13} /></button>
          </div>;
        }} />}
        <CorrectionForm key={card.id + '|' + item.corrections.map((c) => c.id).join(',')} base={base} item={item} card={card} targets={targets} onTargetQuery={onTargetQuery} saving={saving} error={error} onCorrect={onCorrect} />
      </Section>}
    </div>
  </aside>;
}

/** The form that writes one correction. It starts closed, so that reading comes first. */
function CorrectionForm({ base, item, card, targets, onTargetQuery, saving, error, onCorrect }: {
  base: string; item: ArchitectureItem; card: ArchitectureCard; targets: readonly ArchitectureCard[]; onTargetQuery: ItemPanelProps['onTargetQuery'];
  saving: boolean; error: string | null; onCorrect: (draft: CorrectionDraft) => void;
}) {
  const [open, setOpen] = useState(false);
  const [kind, setKind] = useState<Fix>(Fix.RENAME);
  const [text, setText] = useState(card.label);
  const [status, setStatus] = useState<Status>(card.status === Status.UNSPECIFIED ? Status.SHIPPED : card.status);
  const [linkKind, setLinkKind] = useState<LinkKind>(LinkKind.CALL);
  const [target, setTarget] = useState<ArchitectureCard | null>(null);
  const [hidden, setHidden] = useState('');
  const title = cardTitle(card);

  // The arrows that the person can hide: those that leave the item, then those that reach it.
  const arrows = [
    ...item.uses.filter((n) => n.card).map((n) => ({ from: card.id, to: n.card!.id, words: t('architecture.board.link.title', { from: title, to: cardTitle(n.card!) }) })),
    ...item.usedBy.filter((n) => n.card).map((n) => ({ from: n.card!.id, to: card.id, words: t('architecture.board.link.title', { from: cardTitle(n.card!), to: title }) })),
  ];
  const choose = (next: Fix) => {
    setKind(next); setTarget(null);
    setText(next === Fix.RENAME ? card.label : next === Fix.DESCRIBE ? card.summary : '');
  };
  const typed = kind === Fix.RENAME || kind === Fix.DESCRIBE || kind === Fix.NOTE;
  const long = typed && bytes(text) > TEXT_LIMIT;
  const arrow = arrows.find((a) => a.from + '\n' + a.to === hidden) ?? arrows[0];
  const ready = !saving && !long && (typed ? text.trim() !== '' : kind === Fix.STATUS ? true : kind === Fix.HIDE_LINK ? !!arrow : !!target);
  const submit = (e: Event) => {
    e.preventDefault();
    if (!ready) return;
    if (typed) onCorrect({ kind, itemId: card.id, text: text.trim() });
    else if (kind === Fix.STATUS) onCorrect({ kind, itemId: card.id, status });
    else if (kind === Fix.MOVE) onCorrect({ kind, itemId: card.id, toItemId: target!.id });
    else if (kind === Fix.ADD_LINK) onCorrect({ kind, itemId: card.id, toItemId: target!.id, linkKind });
    else if (kind === Fix.HIDE_LINK) onCorrect({ kind, itemId: arrow!.from, toItemId: arrow!.to });
  };

  if (!open) return <button type="button" class="btn sm archb-correct-open" onClick={() => setOpen(true)}><Icon name="pencil" size={14} />{t('architecture.board.fix.open')}</button>;
  return <form class="archb-form" aria-label={t('architecture.board.fix.form', { label: title })} onSubmit={submit}>
    <p class="archb-hint">{t('architecture.board.fix.hint')}</p>
    <div class="field">
      <label for={base + '-kind'}>{t('architecture.board.fix.kind')}</label>
      <select id={base + '-kind'} class="select" disabled={saving} value={kind} onChange={(e) => choose(Number(e.currentTarget.value) as Fix)}>
        {FIXES.map((f) => <option key={f} value={f}>{fixName(f)}</option>)}
      </select>
    </div>
    {kind === Fix.RENAME && <div class="field">
      <label for={base + '-text'}>{t('architecture.board.fix.name')}</label>
      <input id={base + '-text'} class="input" type="text" disabled={saving} value={text} onInput={(e) => setText(e.currentTarget.value)} />
    </div>}
    {(kind === Fix.DESCRIBE || kind === Fix.NOTE) && <div class="field">
      <label for={base + '-text'}>{kind === Fix.DESCRIBE ? t('architecture.board.fix.summary') : t('architecture.board.fix.note_text')}</label>
      <textarea id={base + '-text'} class="textarea" rows={3} disabled={saving} value={text} onInput={(e) => setText(e.currentTarget.value)} />
    </div>}
    {kind === Fix.STATUS && <div class="field">
      <label for={base + '-status'}>{t('architecture.board.fix.status_value')}</label>
      <select id={base + '-status'} class="select" disabled={saving} value={status} onChange={(e) => setStatus(Number(e.currentTarget.value) as Status)}>
        {STATUSES.map((s) => <option key={s} value={s}>{statusName(s)}</option>)}
      </select>
    </div>}
    {kind === Fix.MOVE && <TargetPicker id={base + '-target'} label={t('architecture.board.fix.move_to')} targets={targets.filter((c) => c.kind === Kind.AREA || c.kind === Kind.SYSTEM)} exclude={card.id} value={target} disabled={saving} onQuery={onTargetQuery} onPick={setTarget} />}
    {kind === Fix.ADD_LINK && <>
      <TargetPicker id={base + '-target'} label={t('architecture.board.fix.link_to', { label: title })} targets={targets} exclude={card.id} value={target} disabled={saving} onQuery={onTargetQuery} onPick={setTarget} />
      <div class="field">
        <label for={base + '-link-kind'}>{t('architecture.board.fix.link_kind')}</label>
        <select id={base + '-link-kind'} class="select" disabled={saving} value={linkKind} onChange={(e) => setLinkKind(Number(e.currentTarget.value) as LinkKind)}>
          {LINK_KINDS.map((k) => <option key={k} value={k}>{linkKindName(k)}</option>)}
        </select>
      </div>
      <p class="archb-hint">{t('architecture.board.fix.link_hint')}</p>
    </>}
    {kind === Fix.HIDE_LINK && (arrows.length === 0 ? <p class="archb-none">{t('architecture.board.item.no_links')}</p> : <div class="field">
      <label for={base + '-arrow'}>{t('architecture.board.fix.hide_which')}</label>
      <select id={base + '-arrow'} class="select" disabled={saving} value={arrow ? arrow.from + '\n' + arrow.to : ''} onChange={(e) => setHidden(e.currentTarget.value)}>
        {arrows.map((a) => <option key={a.from + '\n' + a.to} value={a.from + '\n' + a.to}>{a.words}</option>)}
      </select>
    </div>)}
    {long && <p class="archb-error" role="alert">{t('architecture.board.fix.too_long')}</p>}
    {error && <p class="archb-error" role="alert">{error}</p>}
    <div class="archb-actions">
      <button type="submit" class="btn sm primary" disabled={!ready}>{saving ? t('architecture.board.fix.saving') : t('architecture.board.fix.save')}</button>
      <button type="button" class="btn sm ghost" disabled={saving} onClick={() => setOpen(false)}>{t('architecture.board.fix.cancel')}</button>
    </div>
  </form>;
}
