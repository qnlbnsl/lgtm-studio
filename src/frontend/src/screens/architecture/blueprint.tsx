// The forms of a blueprint: plan one from a specification, and change the newest one.
//
// The parity work of 2026-12-18 adds blueprints after Floorplan. A blueprint is a map that the agent plans from a
// specification before any code exists. It starts only when a person presses the button of this form. The agent reads
// the specification that the form sends and nothing else: a file of the checkout is read here, by the website, and sent
// as text. The checkout only names the client whose agent plans.
//
// A blueprint is kept apart from the scanned map of the repository. It never replaces the scanned map, and the scanned
// map stays the default view when both exist.
//
// A design review of the version that the page shows starts from the same form, without a text. The agent reads that
// version and its specification, never the checkout. A review of an older version is stale: the page says so, and its
// findings no longer mark the cards.
import { useEffect, useMemo, useState } from 'preact/hooks';
import { ArchitectureItemKind, type ArchitectureItem, type ArchitectureReview, type ArchitectureReviewFinding } from '@lgtm/api/architecture';
import type { Checkout } from '@lgtm/api/checkouts';
import { Icon, uid } from '../../lib';
import { CHANGE_LIMIT, SPECIFICATION_LIMIT, scanCheckouts, type BlueprintChoice } from '../../server/architecture';
import { readFile, refKey } from '../../server/checkouts';
import { reason, type SessionScope } from '../../server/sync';
import { t } from '../../texts';
import type { State } from '../../types';
import { AccountFields, useAccount } from './account';
import { findingKindName } from './board/words';

const bytes = (text: string): number => new TextEncoder().encode(text).length;

/** Starts a blueprint or a change. The page owns the call, its request key and its failure. */
export type StartBlueprint = (choice: BlueprintChoice) => void;

interface PanelProps {
  s: State;
  scope: SessionScope | null;
  repositoryId: string;
  /** A new blueprint from a specification, a change of the newest blueprint, or a design review of it. */
  mode: 'new' | 'change' | 'review';
  /** True while the call is on its way, or while a job runs. */
  busy: boolean;
  /** Why the last call failed. */
  error: string;
  onStart: StartBlueprint;
  onClose?: () => void;
}

/** The form of a blueprint. It asks for the text, the client whose agent plans, and the account of that agent. */
export function BlueprintPanel({ s, scope, repositoryId, mode, busy, error, onStart, onClose }: PanelProps) {
  const base = useMemo(() => uid('arch-blueprint'), []);
  const [checkouts, setCheckouts] = useState<Checkout[]>();
  const [listError, setListError] = useState('');
  const [chosen, choose] = useState('');
  const [fromFile, setFromFile] = useState(false);
  const [text, setText] = useState('');
  const [path, setPath] = useState('');
  const [reading, setReading] = useState(false);
  const [readError, setReadError] = useState('');
  useEffect(() => {
    if (!scope) return undefined;
    const stop = new AbortController();
    scanCheckouts(scope, repositoryId, stop.signal).then(
      (list) => {
        if (stop.signal.aborted) return;
        setCheckouts(list);
        // One online checkout is the only choice, so it is chosen.
        const online = list.filter((c) => c.online);
        if (online.length === 1) choose(refKey(online[0]!.ref));
      },
      (e) => { if (!stop.signal.aborted) setListError(reason(e)); },
    );
    return () => stop.abort();
  }, [scope, repositoryId]);
  const checkout = checkouts?.find((c) => refKey(c.ref) === chosen);
  const account = useAccount(s, scope, checkout?.clientId ?? '', checkout?.clientName ?? '', !!checkout);
  const limit = mode === 'change' ? CHANGE_LIMIT : SPECIFICATION_LIMIT;
  const long = bytes(text) > limit;
  const filled = mode === 'review' || (mode === 'new' && fromFile ? path.trim() !== '' : text.trim() !== '' && !long);
  const ready = !!checkout && checkout.online && account.valid && filled && !busy && !reading;

  const submit = async (e: Event) => {
    e.preventDefault();
    if (!ready || !checkout) return;
    setReadError('');
    let specification = mode === 'new' ? text.trim() : '';
    const specificationPath = mode === 'new' && fromFile ? path.trim().replace(/^\.\//, '') : '';
    if (specificationPath) {
      // The website reads the file and sends its text. The agent never reads the checkout.
      setReading(true);
      try {
        const opened = await readFile(refKey(checkout.ref), specificationPath, true);
        if (opened.bytes.length > SPECIFICATION_LIMIT) { setReadError(t('architecture.blueprint.file_too_long')); return; }
        specification = new TextDecoder('utf-8', { fatal: true }).decode(opened.bytes).trim();
        if (!specification) { setReadError(t('architecture.blueprint.file_empty')); return; }
      } catch (failure) {
        setReadError(failure instanceof TypeError ? t('architecture.blueprint.file_not_text') : reason(failure));
        return;
      } finally {
        setReading(false);
      }
    }
    onStart({ checkout: checkout.ref, ...account.choice, specification, specificationPath, change: mode === 'change' ? text.trim() : '' });
  };

  const title = mode === 'review' ? t('architecture.review.title') : mode === 'change' ? t('architecture.blueprint.change_title') : t('architecture.blueprint.title');
  return <form class="arch-start arch-blueprint" aria-label={title} onSubmit={(e) => void submit(e)}>
    <header>
      <Icon name="pencil-ruler" size={20} class="faint" />
      <h2>{title}</h2>
      {onClose && <button type="button" class="btn sm ghost icon" aria-label={t('architecture.words.close')} onClick={onClose}><Icon name="x" size={13} /></button>}
    </header>

    {mode === 'new' && <fieldset class="arch-options" disabled={busy}>
      <legend class="label">{t('architecture.blueprint.source')}</legend>
      <label class="arch-option">
        <input type="radio" name={base + '-source'} checked={!fromFile} onChange={() => setFromFile(false)} />
        <span><strong>{t('architecture.blueprint.source_text')}</strong></span>
      </label>
      <label class="arch-option">
        <input type="radio" name={base + '-source'} checked={fromFile} onChange={() => setFromFile(true)} />
        <span><strong>{t('architecture.blueprint.source_file')}</strong></span>
      </label>
    </fieldset>}

    {mode === 'review' ? null : mode === 'new' && fromFile
      ? <div class="field">
        <label for={base + '-path'}>{t('architecture.blueprint.path')}</label>
        <input id={base + '-path'} class="input mono" type="text" placeholder="docs/product.md" disabled={busy} value={path} onInput={(e) => setPath(e.currentTarget.value)} />
      </div>
      : <div class="field">
        <label for={base + '-text'}>{mode === 'change' ? t('architecture.blueprint.change') : t('architecture.blueprint.specification')}</label>
        <textarea id={base + '-text'} class="textarea" rows={mode === 'change' ? 3 : 8} disabled={busy} value={text} onInput={(e) => setText(e.currentTarget.value)} />
        {long && <p class="arch-note error" role="alert">{t('architecture.blueprint.too_long', { limit: limit.toLocaleString() })}</p>}
      </div>}

    <fieldset class="arch-options" disabled={busy}>
      <legend class="label">{t('architecture.blueprint.client')}</legend>
      {listError && <p class="arch-note error" role="alert">{listError}</p>}
      {!listError && !checkouts && <p class="arch-note" role="status">{t('app.app.loading')}</p>}
      {checkouts && !checkouts.length && <p class="arch-note warn" role="status">{t('architecture.start.no_checkout')}</p>}
      {checkouts?.map((c) => {
        const key = refKey(c.ref);
        return <label key={key} class="arch-option">
          <input type="radio" name={base + '-checkout'} checked={chosen === key} onChange={() => choose(key)} />
          <span>
            <strong>{c.label}{c.branch ? ' · ' + c.branch : ''}</strong>
            <span class={c.online ? 'muted' : 'warn-text'}>
              {c.online ? t('architecture.start.on_client', { client: c.clientName }) : t('architecture.start.on_client_offline', { client: c.clientName })}
            </span>
          </span>
        </label>;
      })}
    </fieldset>
    {checkout && <AccountFields view={account} disabled={busy} />}

    {readError && <p class="arch-note error" role="alert">{readError}</p>}
    {error && <p class="arch-note error" role="alert">{error}</p>}
    <div class="arch-actions">
      <button type="submit" class="btn primary" disabled={!ready}>
        <Icon name={reading ? 'loader-circle' : mode === 'review' ? 'list-checks' : 'pencil-ruler'} size={13} class={reading ? 'spin' : undefined} />
        {mode === 'review' ? t('architecture.review.start') : mode === 'change' ? t('architecture.blueprint.start_change') : t('architecture.blueprint.start')}
      </button>
    </div>
  </form>;
}

/** The text that a person copies to have a planned part built. It names the part and what it is planned to do. */
export function buildRequest(product: string, item: ArchitectureItem): string {
  const card = item.card!;
  const lines = [t('architecture.blueprint.request_intro', { part: card.label, product }), '', card.summary];
  if (card.technical) lines.push(card.technical);
  const parts = item.breadcrumbs.filter((c) => c.id !== card.id && c.kind !== ArchitectureItemKind.SYSTEM).map((c) => c.label);
  if (parts.length) lines.push('', t('architecture.blueprint.request_inside', { parts: parts.join(' > ') }));
  const uses = item.uses.filter((n) => n.card).map((n) => '- ' + n.card!.label + (n.card!.summary ? ': ' + n.card!.summary : ''));
  if (uses.length) lines.push('', t('architecture.blueprint.request_uses'), ...uses);
  const usedBy = item.usedBy.filter((n) => n.card).map((n) => '- ' + n.card!.label);
  if (usedBy.length) lines.push('', t('architecture.blueprint.request_used_by'), ...usedBy);
  return lines.join('\n');
}

/** The findings of a current review by the planned card that they name. A risky dependency counts on both of its parts. */
export function reviewByCard(review: ArchitectureReview | undefined): Map<string, ArchitectureReviewFinding[]> {
  const byCard = new Map<string, ArchitectureReviewFinding[]>();
  if (!review || review.stale) return byCard;
  for (const finding of review.findings) {
    for (const id of new Set([finding.itemId, finding.toItemId].filter(Boolean))) byCard.set(id, [...(byCard.get(id) ?? []), finding]);
  }
  return byCard;
}

/**
 * The design review beside the version of the blueprint: its summary and every finding. A finding of a current review
 * opens the part that it names. A stale review stays readable and says which version it read.
 */
export function ReviewPanel({ review, version, onPick }: { review: ArchitectureReview; version: number; onPick: (itemId: string) => void }) {
  const [open, setOpen] = useState(false);
  return <details class="arch-review" open={open} onToggle={(e) => setOpen(e.currentTarget.open)} aria-label={t('architecture.review.panel')}>
    <summary class="arch-strip-row">
      <Icon name="list-checks" size={14} />
      <span class="arch-strip-text">
        <strong>{t('architecture.review.of_version', { version: review.version })}</strong>
        {' · '}{t('architecture.review.count', { count: review.findings.length })}
      </span>
      {review.stale && <span class="arch-note warn" role="status">{t('architecture.review.stale', { reviewed: review.version, version })}</span>}
    </summary>
    <p class="arch-review-summary">{review.summary}</p>
    {review.findings.length > 0 && <ol class="arch-review-list" aria-label={t('architecture.review.findings')}>
      {review.findings.map((f, i) => <li key={i}>
        <p>
          <span class="badge warn">{findingKindName(f.kind)}</span>{' '}
          {review.stale ? <span>{f.itemLabel}</span> : <button type="button" class="link" onClick={() => onPick(f.itemId)}>{f.itemLabel}</button>}
          {f.toItemLabel && <> → {review.stale ? <span>{f.toItemLabel}</span> : <button type="button" class="link" onClick={() => onPick(f.toItemId)}>{f.toItemLabel}</button>}</>}
          {' · '}<strong>{f.title}</strong>
        </p>
        <p class="muted">{f.detail}</p>
      </li>)}
    </ol>}
  </details>;
}
