// The add-on step of the guided first run, drawn like the agent step: the add-ons that are on this server with a state
// and one action, a key field under a row that waits for a key, a grid of more add-ons with search and filters, and
// the other sources. The design is docs/specs/2026-12-14-addons-home-and-fonts-ui.md, section "The first-run step".
//
// The step reads the add-on catalog of the connected server. Nothing is on before the person chooses, and the foot of
// the step, which auth.tsx draws, never waits for an add-on.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { Code, ConnectError } from '@connectrpc/connect';
import { Icon, cx } from '../lib';
import { Dialog } from '../ui';
import * as act from '../actions';
import {
  addAddon, addAddonFromSource, addonFailure, addonsOffered, checkForAddonUpdates, saveAddonKey, setAddonOn, watchAddons, type Addon, type Staged,
} from '../server/addons';
import type { Machine } from '../types';
import { KindIcon, kindLabel } from './addons-shared';
import {
  FILTERS, PAGE, chosenAddons, filterCounts, hasMore, indexNote, matching, needNames, offeredAddons, rowAction, rowState, summary, visible,
  type Filter, type Word,
} from './addons-step-logic';
import { t } from '../texts';

function Spinner({ size = 14 }: { size?: number }) { return <Icon name="loader-circle" size={size} class="auth-spin" />; }

const rowId = (id: string) => 'addon-row-' + id;
const nameOf = (a: Addon) => a.manifest?.name || a.id;

/** How long the step waits for the catalog before it says that the reading is slow. */
const SLOW_MS = 12_000;

/** The reply of a call that turns something on: a plan when the person still has to approve, and nothing when it is done. */
type Reply = { staged?: Staged };

/**
 * One thing the person asked for that can need an approval. `prepare` is the call without a digest. `confirm` repeats it
 * with the digest of the plan the person read. Both stay together, so a refused or changed plan prepares again.
 */
interface Action {
  /** The add-on the person acted on, and the one that takes the focus when the action is done. */
  id: string;
  name: string;
  prepare: () => Promise<Reply>;
  confirm: (digest: string) => Promise<Reply>;
  /** The line the screen reader hears when the action is done. */
  done: 'added' | 'on';
  /** The approval came from the dialog of a folder or Git link, which is gone by then: focus goes back to its button. */
  fromSource?: boolean;
}

/** The one approval that the person is reading: the plan, whether it replaced an earlier plan, and a refusal of the last confirm. */
interface Review { action: Action; staged: Staged; changed: boolean; error: string }

/** A digest that the server no longer accepts: the plan changed after the person was shown it. */
const isStale = (error: unknown): boolean => ConnectError.from(error).code === Code.FailedPrecondition;

// ---- the state word of a row -------------------------------------------------------------------------------------
function StateWord({ addon }: { addon: Addon }) {
  const { word } = rowState(addon);
  const view: Record<Word, [string, string, string]> = {
    on: ['ok', 'circle-check', t('setup.addons.state_on')],
    off: ['off', 'circle', t('setup.addons.state_off')],
    needs_key: ['warn', 'key-round', t('setup.addons.state_needs_key')],
    needs: ['warn', 'circle-alert', t('setup.addons.state_needs', { names: needNames(addon).join(', ') })],
    errored: ['err', 'circle-x', t('setup.addons.state_errored')],
    blocked: ['err', 'shield-alert', t('setup.addons.state_blocked')],
  };
  const [tone, icon, text] = view[word];
  return <span class={cx('gs-state', 'ad-state', tone)}><Icon name={icon} size={14} /><span>{text}</span></span>;
}

// ---- the approval -----------------------------------------------------------------------------------------------
/** What will turn on, what it can do, what it sends and which keys it needs, with the one button that confirms. */
function ApprovalDialog({ review, title, keyLabel, working, onApprove, onClose }: {
  review: Review; title: string; keyLabel: (id: string) => string; working: boolean; onApprove: () => void; onClose: () => void;
}) {
  const { staged } = review;
  const together = staged.activations.length > 1;
  const blocked = staged.errors.length > 0;
  const part = (heading: string, items: ComponentChildren[]) => items.length > 0 && <section class="ad-review-part">
    <h3 class="gs-sect">{heading}</h3>
    <ul>{items.map((item, i) => <li key={i}>{item}</li>)}</ul>
  </section>;
  return <Dialog title={t('setup.addons.approve_title', { name: title })} onClose={onClose} onSubmit={() => { if (!blocked && !working) onApprove(); }}
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{t('setup.addons.cancel')}</button>
      <button type="submit" class="btn primary" disabled={blocked || working}>{working && <Spinner />}{t('setup.addons.approve')}</button>
    </>}>
    <div class="ad-review">
      {review.changed && <p class="ad-changed" role="status">{t('setup.addons.review_changed')}</p>}
      {together && part(t('setup.addons.review_turns_on'), staged.activations.map((a) => <b>{a.name || a.id}</b>))}
      {part(t('setup.addons.review_access'), staged.newPermissions.map((p) => <span class="mono">{p}</span>))}
      {part(t('setup.addons.review_network'), staged.newNetwork.map((n) => t('setup.addons.review_network_line', { sends: n.sends, to: n.to, host: n.host })))}
      {part(t('setup.addons.review_keys'), staged.keysNeeded.map((id) => keyLabel(id)))}
      {part(t('setup.addons.review_errors'), staged.errors.map((e) => e.text))}
      {review.error && <p class="error-text" role="alert">{review.error}</p>}
    </div>
  </Dialog>;
}

// ---- the other sources ------------------------------------------------------------------------------------------
/** A Git link, or a folder on a machine. The add-on is checked first, and the approval follows when it asks for one. */
function SourceDialog({ machine, onClose, onChecked }: {
  machine: Machine | undefined; onClose: () => void; onChecked: (source: { gitLink?: string; folder?: string }) => Promise<void>;
}) {
  const [link, setLink] = useState('');
  const [folder, setFolder] = useState('');
  const [error, setError] = useState('');
  const [working, setWorking] = useState(false);
  const ready = !!link.trim() || !!folder.trim();
  const submit = async () => {
    if (!ready || working) return;
    setWorking(true);
    setError('');
    try {
      // The step closes this dialog in the same moment as it opens the approval, so focus passes from one to the next.
      await onChecked(link.trim() ? { gitLink: link.trim() } : { folder: folder.trim() });
    } catch (e) {
      setError(addonFailure(e));
    } finally {
      setWorking(false);
    }
  };
  return <Dialog title={t('setup.addons.source')} onClose={onClose} onSubmit={submit} initialFocus="#addon-source-link"
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{t('setup.addons.cancel')}</button>
      <button type="submit" class="btn primary" disabled={!ready || working}>{working && <Spinner />}{t('setup.addons.source_review')}</button>
    </>}>
    <div class="ad-source">
      <div class="field">
        <label for="addon-source-link">{t('setup.addons.source_link')}</label>
        <input id="addon-source-link" class="input mono" type="url" autocomplete="off" spellcheck={false} value={link}
          placeholder={t('setup.addons.source_link_placeholder')} disabled={!!folder.trim()}
          onInput={(e) => setLink(e.currentTarget.value)} />
      </div>
      {machine && <div class="field">
        <label for="addon-source-folder">{t('setup.addons.source_folder', { machine: machine.name })}</label>
        <input id="addon-source-folder" class="input mono" autocomplete="off" spellcheck={false} value={folder}
          placeholder={t('setup.addons.source_folder_placeholder')} disabled={!!link.trim()}
          onInput={(e) => setFolder(e.currentTarget.value)} />
      </div>}
      {error && <p class="error-text" role="alert">{error}</p>}
    </div>
  </Dialog>;
}

// ---- the step ---------------------------------------------------------------------------------------------------
const without = <T,>(record: Record<string, T>, id: string): Record<string, T> => { const { [id]: _gone, ...rest } = record; return rest; };
/** A link that the person may follow: the manifest asks for it, and only a secure link is drawn as one. */
const safeLink = (link: string | undefined): string | undefined => link && /^https:\/\//i.test(link) ? link : undefined;

export function AddonsStep({ machine }: { machine: Machine | undefined }) {
  const catalog = watchAddons();
  const offered = addonsOffered();
  const addons = catalog?.addons;
  const order = catalog?.recommended;
  const byId = useMemo(() => new Map((addons ?? []).map((a) => [a.id, a])), [addons]);
  const names = (id: string) => { const a = byId.get(id); return a ? nameOf(a) : id; };
  const keyLabel = (id: string) => byId.get(id)?.manifest?.key?.label || names(id);

  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<Filter>('recommended');
  const [shown, setShown] = useState(PAGE);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [keys, setKeys] = useState<Record<string, string>>({});
  const [keyErrors, setKeyErrors] = useState<Record<string, string>>({});
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({});
  const [preparing, setPreparing] = useState<string | null>(null);
  const [review, setReview] = useState<Review | null>(null);
  const [approving, setApproving] = useState(false);
  const [source, setSource] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [note, setNote] = useState('');
  const [slow, setSlow] = useState(false);
  const focusId = useRef<string | null>(null);
  const searchBox = useRef<HTMLInputElement>(null);
  const sourceButton = useRef<HTMLButtonElement>(null);
  const focusSource = useRef(false);
  /** True from the moment an action that can need an approval starts until it is done, so only one waits at a time. */
  const pending = useRef(false);
  /** Counts the opening and closing of the source dialog, so the reply to a dialog that was closed is ignored. */
  const sourceRun = useRef(0);
  const locked = preparing !== null || review !== null;

  useEffect(() => {
    if (catalog || !offered) { setSlow(false); return; }
    const timer = setTimeout(() => setSlow(true), SLOW_MS);
    return () => clearTimeout(timer);
  }, [!!catalog, offered]);

  // A new row takes the focus after its card went away, so the keyboard does not fall back to the top of the page.
  useEffect(() => {
    const id = focusId.current;
    if (!id) return;
    const row = document.getElementById(rowId(id));
    if (row) { row.focus(); focusId.current = null; }
  });
  useEffect(() => {
    if (!focusSource.current) return;
    focusSource.current = false;
    sourceButton.current?.focus();
  });

  const chosen = useMemo(() => chosenAddons(addons ?? []), [addons]);
  const pool = useMemo(() => offeredAddons(addons ?? []), [addons]);
  const counts = useMemo(() => filterCounts(pool, query, order ?? []), [pool, query, order]);
  const found = useMemo(() => matching(pool, query, filter, order ?? []), [pool, query, filter, order]);
  const cards = visible(found, shown);
  const figures = summary(chosen);
  const isBusy = (id: string) => !!busy[id] || preparing === id;

  const pick = (next: Filter) => { setFilter(next); setShown(PAGE); };
  const search = (value: string) => { setQuery(value); setShown(PAGE); };
  const clear = () => { setQuery(''); setShown(PAGE); searchBox.current?.focus(); };

  /** Tells the person that a call errored, beside the row when the add-on has one and in a toast when it has not. */
  const fail = (id: string, error: unknown) => {
    const text = addonFailure(error);
    if (byId.get(id)?.installed) setRowErrors((v) => ({ ...v, [id]: text }));
    else act.toast(text, 'error');
  };
  const clearFail = (id: string) => setRowErrors((v) => (v[id] ? without(v, id) : v));

  /** Runs one call for an add-on, marks it busy meanwhile and tells the person when it errored. Says whether it worked. */
  async function work(id: string, run: () => Promise<void>): Promise<boolean> {
    setBusy((b) => ({ ...b, [id]: true }));
    clearFail(id);
    try { await run(); return true; } catch (e) { fail(id, e); return false; } finally { setBusy((b) => without(b, id)); }
  }

  function finish(action: Action) {
    pending.current = false;
    focusId.current = action.id;
    setNote(t(action.done === 'added' ? 'setup.addons.added' : 'setup.addons.turned_on', { name: action.name }));
  }
  function closeReview() {
    pending.current = false;
    setReview(null);
  }

  /**
   * Starts an action. One action that can need an approval runs at a time: a second one is ignored until the first is
   * done, so a late reply never takes the place of the plan the person is reading. `ready` is a plan that is already there.
   */
  async function begin(action: Action, ready?: Staged) {
    if (pending.current) return;
    pending.current = true;
    clearFail(action.id);
    if (ready) { setReview({ action, staged: ready, changed: false, error: '' }); return; }
    setPreparing(action.id);
    try {
      const { staged } = await action.prepare();
      if (staged) setReview({ action, staged, changed: false, error: '' });
      else finish(action);
    } catch (e) {
      pending.current = false;
      fail(action.id, e);
    } finally {
      setPreparing(null);
    }
  }

  const turnOnAction = (a: Addon): Action => ({
    id: a.id, name: nameOf(a), done: 'on',
    prepare: () => setAddonOn({ id: a.id, on: true }), confirm: (approve) => setAddonOn({ id: a.id, on: true, approve }),
  });
  const turnOn = (a: Addon) => begin(turnOnAction(a));
  const add = (a: Addon) => begin({
    id: a.id, name: nameOf(a), done: 'added',
    prepare: () => addAddon({ id: a.id }), confirm: (approve) => addAddon({ id: a.id, approve }),
  });
  /** Turning off cannot need an approval. It says whether it worked. */
  const turnOff = async (a: Addon) => {
    const done = await work(a.id, async () => { await setAddonOn({ id: a.id, on: false }); });
    if (done) focusId.current = a.id;
    return done;
  };
  const cancelKey = async (a: Addon) => {
    if (!(await turnOff(a))) return;
    setKeys((v) => without(v, a.id));
    setKeyErrors((v) => without(v, a.id));
  };
  /**
   * A row that waits for add-ons it needs turns itself on again. The server works out which add-ons that takes, at which
   * version, so one plan covers every missing add-on and any replacement of one that is on at the wrong version.
   */
  const turnOnNeeded = (a: Addon) => begin(turnOnAction(a));

  /** The person read the plan and chose to turn it on: repeat the call with its digest, and read a plan that changed again. */
  const approve = async () => {
    if (!review || approving) return;
    const { action, staged } = review;
    setApproving(true);
    try {
      const reply = await action.confirm(staged.digest);
      if (reply.staged) setReview({ action, staged: reply.staged, changed: true, error: '' });
      else { closeReview(); finish(action); }
    } catch (e) {
      if (isStale(e)) {
        try {
          const { staged: next } = await action.prepare();
          if (next) setReview({ action, staged: next, changed: true, error: '' });
          else { closeReview(); finish(action); }
        } catch (again) {
          setReview({ action, staged, changed: false, error: addonFailure(again) });
        }
      } else {
        setReview({ action, staged, changed: review.changed, error: addonFailure(e) });
      }
    } finally {
      setApproving(false);
    }
  };

  const saveKey = async (a: Addon) => {
    const draft = keys[a.id] ?? '';
    const value = draft.trim();
    if (!value || locked || busy[a.id]) return;
    setKeyErrors((v) => without(v, a.id));
    setBusy((b) => ({ ...b, [a.id]: true }));
    try {
      try {
        await saveAddonKey({ id: a.id, value });
      } catch (e) {
        setKeyErrors((v) => ({ ...v, [a.id]: addonFailure(e) || t('setup.addons.key_error') }));
        document.getElementById('addon-key-' + a.id)?.focus();
        return;
      }
      // What was typed meanwhile stays. The key only turns the add-on on: the server keeps its desired state.
      setKeys((v) => (v[a.id] === draft ? without(v, a.id) : v));
      await begin(turnOnAction(a));
    } finally {
      setBusy((b) => without(b, a.id));
    }
  };

  const closeSource = () => { sourceRun.current++; setSource(false); };
  const openSource = () => { sourceRun.current++; setSource(true); };
  const checkSource = async (from: { gitLink?: string; folder?: string }) => {
    const run = sourceRun.current;
    const { staged, id } = await addAddonFromSource(from.folder && machine ? { folder: from.folder, machineId: machine.id } : { gitLink: from.gitLink ?? '' });
    // The person closed the dialog while the server read the add-on: the reply is not theirs to approve any more.
    if (run !== sourceRun.current) return;
    const name = staged?.activations.find((x) => x.id === id)?.name || (byId.has(id) ? names(id) : staged?.activations[0]?.name) || id;
    const action: Action = { id, name, done: 'added', fromSource: true, prepare: () => addAddon({ id }), confirm: (approve) => addAddon({ id, approve }) };
    // One update closes the source dialog and opens the approval, so the focus passes on instead of back to the button.
    setSource(false);
    sourceRun.current++;
    await begin(action, staged);
  };

  const retry = async () => {
    setRetrying(true);
    try { await checkForAddonUpdates(); } catch (e) { act.toast(addonFailure(e), 'error'); } finally { setRetrying(false); }
  };

  // ---- what stands in place of the lists --------------------------------------------------------------------
  const head = <>
    <h1 class="gs-title">{t('setup.addons.title')}</h1>
    <p class="gs-lede">{t('setup.addons.lede')}</p>
  </>;
  if (!offered) return <>{head}<p class="gs-hint err" role="status"><Icon name="circle-alert" size={14} />{t('setup.addons.not_offered')}</p></>;
  if (!catalog) return <>{head}
    <p class="gs-hint" role="status"><Spinner />{slow ? t('setup.addons.loading_slow') : t('setup.addons.loading')}</p>
    {slow && <p class="gs-hint"><button type="button" class="btn sm" disabled={retrying} onClick={() => void retry()}>{retrying && <Spinner />}{t('setup.addons.retry')}</button></p>}
  </>;

  const sect = [t('setup.addons.on_server'),
    t('setup.addons.on_count', { count: figures.on }),
    figures.needsKey > 0 && t('setup.addons.needs_key_count', { count: figures.needsKey })];
  const label = (f: Filter) => f === 'recommended' ? t('setup.addons.filter_recommended') : f === 'all' ? t('setup.addons.filter_all') : kindLabel(f);
  const searching = !!query.trim();
  const empty = searching ? 'search' : pool.length ? 'filter' : 'none';
  const index = indexNote(catalog.index?.state);
  // A list that cannot be read says why, in place of the line that says it is empty.
  const indexLine = index && !searching && (pool.length === 0 || index !== 'off') ? index : null;
  // The name that the person knows: the catalog's, else the plan's for that add-on, else the first the plan turns on.
  const reviewed = review && byId.get(review.action.id);
  const reviewTitle = !review ? '' : reviewed ? nameOf(reviewed)
    : review.staged.activations.find((x) => x.id === review.action.id)?.name || review.staged.activations[0]?.name || review.action.name;

  return <>
    {head}
    <p class="gs-sect">{sect.filter(Boolean).join(' · ')}</p>
    <ul class="gs-rows" aria-label={t('setup.addons.list_label')}>
      {chosen.map((a) => {
        const action = rowAction(a);
        const working = isBusy(a.id);
        const name = nameOf(a);
        const state = rowState(a).word;
        const wantsKey = state === 'needs_key';
        const missing = a.installed?.missingNeeds ?? [];
        const known = missing.some((n) => byId.has(n.id));
        const keyLink = safeLink(a.manifest?.key?.get);
        return <li key={a.id} id={rowId(a.id)} tabIndex={-1} class="gs-row ad-row">
          <span class="gs-tile"><KindIcon kind={a.manifest?.kind ?? ''} /></span>
          <span><b>{name}</b>{a.manifest?.line && <small>{a.manifest.line}</small>}</span>
          <span class="gs-end">
            <StateWord addon={a} />
            {working && <Spinner />}
            {action === 'turn_on' && <button type="button" class="btn sm" disabled={working || locked} aria-label={t('setup.addons.turn_on_name', { name })} onClick={() => void turnOn(a)}>{t('setup.addons.turn_on')}</button>}
            {action === 'turn_off' && <button type="button" class="btn sm ghost" disabled={working} aria-label={t('setup.addons.turn_off_name', { name })} onClick={() => void turnOff(a)}>{t('setup.addons.turn_off')}</button>}
            {action === 'cancel' && <button type="button" class="btn sm ghost" disabled={working} aria-label={t('setup.addons.cancel_name', { name })} onClick={() => void cancelKey(a)}>{t('setup.addons.cancel')}</button>}
            {action === 'turn_on_needed' && known && <button type="button" class="btn sm" disabled={working || locked}
              aria-label={t('setup.addons.turn_on_name', { name: needNames(a).join(', ') })} onClick={() => void turnOnNeeded(a)}>{t('setup.addons.turn_on')}</button>}
          </span>
          {action === 'turn_on_needed' && !known && missing.length > 0 && <p class="gs-row-body ad-note">{t('setup.addons.need_unlisted', { names: needNames(a).join(', ') })}</p>}
          {rowErrors[a.id] && <p class="gs-row-body error-text" role="alert">{rowErrors[a.id]}</p>}
          {wantsKey && <form class="gs-row-body ad-key" onSubmit={(e) => { e.preventDefault(); void saveKey(a); }}>
            <label for={'addon-key-' + a.id}>{a.manifest?.key?.label || t('setup.addons.key_default')}</label>
            <div class="ad-key-line">
              <input id={'addon-key-' + a.id} class="input mono" type="password" autocomplete="off" spellcheck={false} value={keys[a.id] ?? ''}
                placeholder={t('setup.addons.key_placeholder')} aria-invalid={keyErrors[a.id] ? 'true' : undefined}
                aria-describedby={'addon-key-note-' + a.id} onInput={(e) => setKeys((v) => ({ ...v, [a.id]: e.currentTarget.value }))} />
              <button type="submit" class="btn primary sm" disabled={working || locked || !(keys[a.id] ?? '').trim()}>{t('setup.addons.key_save')}</button>
            </div>
            {keyErrors[a.id] ? <p class="error-text" role="alert" id={'addon-key-note-' + a.id}>{keyErrors[a.id]}</p>
              : <small id={'addon-key-note-' + a.id}>{t('setup.addons.key_note')}{keyLink && <> · <a href={keyLink} target="_blank" rel="noopener noreferrer">{t('setup.addons.key_get')}</a></>}</small>}
          </form>}
        </li>;
      })}
      {!chosen.length && <li class="gs-row gs-empty" data-empty>{t('setup.addons.empty_server')}</li>}
    </ul>

    <p class="gs-sect">{t('setup.addons.add_more')} · {t('setup.addons.in_list', { count: pool.length })}</p>
    {indexLine && <p class="ad-empty" role="status">
      {t(indexLine === 'stale' ? 'setup.addons.index_stale' : indexLine === 'missing' ? 'setup.addons.index_missing' : 'setup.addons.index_off')}
      {indexLine !== 'off' && <> <button type="button" class="btn sm" disabled={retrying} onClick={() => void retry()}>{retrying && <Spinner />}{t('setup.addons.retry')}</button></>}
    </p>}
    <input ref={searchBox} type="search" class="input gs-search" value={query} aria-label={t('setup.addons.search_label')}
      placeholder={t('setup.addons.search_placeholder')} autocomplete="off" onInput={(e) => search(e.currentTarget.value)} />
    <div class="gs-seg flat ad-kinds" role="group" aria-label={t('setup.addons.filter_label')}>
      {FILTERS.map((f) => <button key={f} type="button" aria-pressed={filter === f} onClick={() => pick(f)}>
        {label(f)} <span class="gs-count">{counts[f]}</span>
      </button>)}
    </div>

    {found.length === 0 && !(indexLine && pool.length === 0) && <p class="ad-empty" role="status">
      {t(empty === 'search' ? 'setup.addons.empty_search' : empty === 'filter' ? 'setup.addons.empty_filter' : 'setup.addons.empty_none')}
      {empty === 'search' && <> <button type="button" class="btn sm" onClick={clear}>{t('setup.addons.clear')}</button></>}
    </p>}
    {cards.length > 0 && <ul class="gs-agrid ad-cards" aria-label={t('setup.addons.add_more')}>
      {cards.map((a) => {
        const name = nameOf(a);
        const kind = kindLabel(a.manifest?.kind ?? '');
        const needs = (a.manifest?.needs ?? []).map((n) => names(n.id));
        const line = needs.length ? t('setup.addons.card_needs', { kind, names: needs.join(', ') }) : t('setup.addons.by', { kind, author: a.manifest?.by ?? '' });
        return <li key={a.id} class="gs-agc">
          <span class="gs-tile"><KindIcon kind={a.manifest?.kind ?? ''} size={14} /></span>
          <span title={a.manifest?.line || undefined}><b title={name}>{name}</b><small>{line}</small></span>
          <button type="button" class="btn sm" disabled={isBusy(a.id) || locked} aria-label={t('setup.addons.add_name', { name })} onClick={() => void add(a)}>
            {isBusy(a.id) ? <Spinner /> : <Icon name="plus" size={14} />}<span>{t('setup.addons.add')}</span>
          </button>
        </li>;
      })}
    </ul>}
    <div class="ad-more">
      {hasMore(found.length, cards.length) && <button type="button" class="btn sm" onClick={() => setShown((n) => n + PAGE)}>{t('setup.addons.show_more')}</button>}
      {hasMore(found.length, cards.length) && <span class="gs-count">{t('setup.addons.showing', { shown: cards.length, total: found.length })}</span>}
    </div>

    <div class="gs-agents-foot">
      <button ref={sourceButton} type="button" class="btn ghost sm" disabled={locked} onClick={openSource}>
        <Icon name="folder" size={14} /><span>{t('setup.addons.source')}</span>
      </button>
    </div>
    <p class="gs-sr" role="status" aria-live="polite">{note}</p>
    <p class="gs-sr" role="status" aria-live="polite">{searching ? t('setup.addons.found', { count: found.length }) : ''}</p>
    {review && <ApprovalDialog key={review.staged.digest} review={review} title={reviewTitle} keyLabel={keyLabel} working={approving} onApprove={() => void approve()}
      onClose={() => { if (approving) return; closeReview(); focusSource.current = !!review.action.fromSource; }} />}
    {source && <SourceDialog machine={machine} onClose={closeSource} onChecked={checkSource} />}
  </>;
}
