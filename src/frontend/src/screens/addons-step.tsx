// The add-on step of the guided first run, drawn like the agent step: the add-ons that are on this server with a state
// and one action, a key field under a row that waits for a key, a grid of more add-ons with search and filters, and
// the other sources. The design is docs/specs/2026-12-14-addons-home-and-fonts-ui.md, section "The first-run step".
//
// The step reads the add-on catalog of the connected server. Nothing is on before the person chooses, and the foot of
// the step, which auth.tsx draws, never waits for an add-on.
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { Icon, cx } from '../lib';
import { Dialog } from '../ui';
import * as act from '../actions';
import {
  addAddon, addAddonFromSource, addonFailure, addonsOffered, saveAddonKey, setAddonOn, watchAddons, type Addon, type Staged,
} from '../server/addons';
import type { Machine } from '../types';
import { KindIcon, kindLabel } from './addons-shared';
import {
  FILTERS, PAGE, chosenAddons, filterCounts, matching, needNames, offeredAddons, rowAction, rowState, summary, visible,
  type Filter, type Word,
} from './addons-step-logic';
import { t } from '../texts';

function Spinner({ size = 14 }: { size?: number }) { return <Icon name="loader-circle" size={size} class="auth-spin" />; }

const rowId = (id: string) => 'addon-row-' + id;
const nameOf = (a: Addon) => a.manifest?.name || a.id;

/** How long the step waits for the catalog before it says that the reading is slow. */
const SLOW_MS = 12_000;

/** An approval that waits for the person: what will turn on, and the call that confirms it with the digest. */
interface Approval { name: string; staged: Staged; confirm: (digest: string) => Promise<unknown> }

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
function ApprovalDialog({ approval, names, keyLabel, working, onApprove, onClose }: {
  approval: Approval; names: (id: string) => string; keyLabel: (id: string) => string; working: boolean; onApprove: () => void; onClose: () => void;
}) {
  const { staged } = approval;
  const together = staged.activations.length > 1;
  const blocked = staged.errors.length > 0;
  const part = (title: string, items: ComponentChildren[]) => items.length > 0 && <section class="ad-review-part">
    <h3 class="gs-sect">{title}</h3>
    <ul>{items.map((item, i) => <li key={i}>{item}</li>)}</ul>
  </section>;
  return <Dialog title={t('setup.addons.approve_title', { name: approval.name })} onClose={onClose} onSubmit={() => { if (!blocked && !working) onApprove(); }}
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{t('setup.addons.cancel')}</button>
      <button type="submit" class="btn primary" disabled={blocked || working}>{working && <Spinner />}{t('setup.addons.approve')}</button>
    </>}>
    <div class="ad-review">
      {together && part(t('setup.addons.review_turns_on'), staged.activations.map((a) => <b>{a.name || a.id}</b>))}
      {part(t('setup.addons.review_access'), staged.newPermissions.map((p) => <span class="mono">{p}</span>))}
      {part(t('setup.addons.review_network'), staged.newNetwork.map((n) => t('setup.addons.review_network_line', { sends: n.sends, to: n.to, host: n.host })))}
      {part(t('setup.addons.review_keys'), staged.keysNeeded.map((id) => keyLabel(id)))}
      {part(t('setup.addons.review_errors'), staged.errors.map((e) => e.text))}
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
      await onChecked(link.trim() ? { gitLink: link.trim() } : { folder: folder.trim() });
      onClose();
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
export function AddonsStep({ machine }: { machine: Machine | undefined }) {
  const catalog = watchAddons();
  const offered = addonsOffered();
  const addons = catalog?.addons;
  const recommended = useMemo(() => new Set(catalog?.recommended ?? []), [catalog?.recommended]);
  const byId = useMemo(() => new Map((addons ?? []).map((a) => [a.id, a])), [addons]);
  const names = (id: string) => { const a = byId.get(id); return a ? nameOf(a) : id; };
  const keyLabel = (id: string) => byId.get(id)?.manifest?.key?.label || names(id);

  const [query, setQuery] = useState('');
  const [filter, setFilter] = useState<Filter>('recommended');
  const [shown, setShown] = useState(PAGE);
  const [busy, setBusy] = useState<Record<string, boolean>>({});
  const [keys, setKeys] = useState<Record<string, string>>({});
  const [keyErrors, setKeyErrors] = useState<Record<string, string>>({});
  const [approval, setApproval] = useState<Approval | null>(null);
  const [approving, setApproving] = useState(false);
  const [source, setSource] = useState(false);
  const [note, setNote] = useState('');
  const [slow, setSlow] = useState(false);
  const focusId = useRef<string | null>(null);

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

  const chosen = useMemo(() => chosenAddons(addons ?? []), [addons]);
  const pool = useMemo(() => offeredAddons(addons ?? []), [addons]);
  const counts = useMemo(() => filterCounts(pool, query, recommended), [pool, query, recommended]);
  const found = useMemo(() => matching(pool, query, filter, recommended), [pool, query, filter, recommended]);
  const cards = visible(found, shown);
  const figures = summary(chosen);

  const pick = (next: Filter) => { setFilter(next); setShown(PAGE); };
  const search = (value: string) => { setQuery(value); setShown(PAGE); };
  const clear = () => { setQuery(''); setShown(PAGE); };

  /** Runs one call for an add-on, marks it busy meanwhile and tells the person when it errored. */
  async function work(id: string, run: () => Promise<void>) {
    setBusy((b) => ({ ...b, [id]: true }));
    try { await run(); } catch (e) { act.toast(addonFailure(e), 'error'); } finally { setBusy((b) => { const { [id]: _gone, ...rest } = b; return rest; }); }
  }

  /** Runs the first call. When it stages an approval the sheet opens, and its button runs `confirm` with the digest. */
  async function activate(id: string, name: string, first: () => Promise<{ staged?: Staged }>, confirm: (digest: string) => Promise<unknown>, added?: boolean) {
    await work(id, async () => {
      const { staged } = await first();
      if (staged) setApproval({ name, staged, confirm });
      else if (added) { focusId.current = id; setNote(t('setup.addons.added', { name })); }
    });
  }

  const turnOn = (a: Addon) => activate(a.id, nameOf(a),
    () => setAddonOn({ id: a.id, on: true }), (approve) => setAddonOn({ id: a.id, on: true, approve }));
  const add = (a: Addon) => activate(a.id, nameOf(a),
    () => addAddon({ id: a.id }), (approve) => addAddon({ id: a.id, approve }), true);
  const turnOff = (a: Addon) => work(a.id, async () => { await setAddonOn({ id: a.id, on: false }); });
  const turnOnNeeded = (a: Addon) => {
    const id = a.installed?.missingNeeds[0]?.id;
    const needed = id ? byId.get(id) : undefined;
    if (needed) return needed.installed ? turnOn(needed) : add(needed);
  };

  const approve = async () => {
    if (!approval || approving) return;
    setApproving(true);
    try {
      await approval.confirm(approval.staged.digest);
      focusId.current = approval.staged.activations[0]?.id ?? null;
      setNote(t('setup.addons.added', { name: approval.name }));
      setApproval(null);
    } catch (e) {
      act.toast(addonFailure(e), 'error');
      setApproval(null);
    } finally {
      setApproving(false);
    }
  };

  const saveKey = async (a: Addon) => {
    const value = (keys[a.id] ?? '').trim();
    if (!value) return;
    setKeyErrors((v) => ({ ...v, [a.id]: '' }));
    await work(a.id, async () => {
      try {
        await saveAddonKey({ id: a.id, value });
        setKeys((v) => { const { [a.id]: _gone, ...rest } = v; return rest; });
      } catch (e) {
        setKeyErrors((v) => ({ ...v, [a.id]: addonFailure(e) || t('setup.addons.key_error') }));
      }
    });
  };

  const checkSource = async (from: { gitLink?: string; folder?: string }) => {
    const { staged, id } = await addAddonFromSource(from.folder && machine ? { folder: from.folder, machineId: machine.id } : { gitLink: from.gitLink ?? '' });
    if (staged) setApproval({ name: names(id) || id, staged, confirm: (digest) => addAddon({ id, approve: digest }) });
  };

  // ---- what stands in place of the lists --------------------------------------------------------------------
  const head = <>
    <h1 class="gs-title">{t('setup.addons.title')}</h1>
    <p class="gs-lede">{t('setup.addons.lede')}</p>
  </>;
  if (!offered) return <>{head}<p class="gs-hint err" role="status"><Icon name="circle-alert" size={14} />{t('setup.addons.not_offered')}</p></>;
  if (!catalog) return <>{head}
    <p class="gs-hint" role="status"><Spinner />{t('setup.addons.loading')}</p>
    {slow && <p class="gs-hint" role="status">{t('setup.addons.loading_slow')}</p>}
  </>;

  const sect = [t('setup.addons.on_server'),
    t('setup.addons.on_count', { count: figures.on }),
    figures.needsKey > 0 && t('setup.addons.needs_key_count', { count: figures.needsKey })];
  const kindCount = (f: Filter) => counts[f];
  const label = (f: Filter) => f === 'recommended' ? t('setup.addons.filter_recommended') : f === 'all' ? t('setup.addons.filter_all') : kindLabel(f);
  const empty = query.trim() ? 'search' : pool.length ? 'filter' : 'none';

  return <>
    {head}
    <p class="gs-sect">{sect.filter(Boolean).join(' · ')}</p>
    <ul class="gs-rows" aria-label={t('setup.addons.list_label')}>
      {chosen.map((a) => {
        const action = rowAction(a);
        const working = !!busy[a.id];
        const name = nameOf(a);
        const state = rowState(a).word;
        const wantsKey = state === 'needs_key';
        const missing = a.installed?.missingNeeds[0];
        return <li key={a.id} id={rowId(a.id)} tabIndex={-1} class="gs-row ad-row">
          <span class="gs-tile"><KindIcon kind={a.manifest?.kind ?? ''} /></span>
          <span><b>{name}</b>{a.manifest?.line && <small>{a.manifest.line}</small>}</span>
          <span class="gs-end">
            <StateWord addon={a} />
            {working && <Spinner />}
            {action === 'turn_on' && <button type="button" class="btn sm" disabled={working} aria-label={t('setup.addons.turn_on_name', { name })} onClick={() => void turnOn(a)}>{t('setup.addons.turn_on')}</button>}
            {action === 'turn_off' && <button type="button" class="btn sm ghost" disabled={working} aria-label={t('setup.addons.turn_off_name', { name })} onClick={() => void turnOff(a)}>{t('setup.addons.turn_off')}</button>}
            {action === 'cancel' && <button type="button" class="btn sm ghost" disabled={working} aria-label={t('setup.addons.cancel_name', { name })} onClick={() => void turnOff(a)}>{t('setup.addons.cancel')}</button>}
            {action === 'turn_on_needed' && missing && <button type="button" class="btn sm" disabled={working} onClick={() => void turnOnNeeded(a)}>
              {t('setup.addons.turn_on_name', { name: missing.name || missing.id })}
            </button>}
          </span>
          {wantsKey && <form class="gs-row-body ad-key" onSubmit={(e) => { e.preventDefault(); void saveKey(a); }}>
            <label for={'addon-key-' + a.id}>{a.manifest?.key?.label || t('setup.addons.key_default')}</label>
            <div class="ad-key-line">
              <input id={'addon-key-' + a.id} class="input mono" type="password" autocomplete="off" spellcheck={false} value={keys[a.id] ?? ''}
                placeholder={t('setup.addons.key_placeholder')} aria-invalid={keyErrors[a.id] ? 'true' : undefined}
                aria-describedby={'addon-key-note-' + a.id} onInput={(e) => setKeys((v) => ({ ...v, [a.id]: e.currentTarget.value }))} />
              <button type="submit" class="btn primary sm" disabled={working || !(keys[a.id] ?? '').trim()}>{t('setup.addons.key_save')}</button>
            </div>
            {keyErrors[a.id] ? <p class="error-text" role="alert" id={'addon-key-note-' + a.id}>{keyErrors[a.id]}</p>
              : <small id={'addon-key-note-' + a.id}>{t('setup.addons.key_note')}</small>}
          </form>}
        </li>;
      })}
      {!chosen.length && <li class="gs-row gs-empty" data-empty>{t('setup.addons.empty_server')}</li>}
    </ul>

    <p class="gs-sect">{t('setup.addons.add_more')} · {t('setup.addons.in_list', { count: pool.length })}</p>
    <input type="search" class="input gs-search" value={query} aria-label={t('setup.addons.search_label')}
      placeholder={t('setup.addons.search_placeholder')} autocomplete="off" onInput={(e) => search(e.currentTarget.value)} />
    <div class="gs-seg flat ad-kinds" role="group" aria-label={t('setup.addons.filter_label')}>
      {FILTERS.map((f) => <button key={f} type="button" aria-pressed={filter === f} onClick={() => pick(f)}>
        {label(f)} <span class="gs-count">{kindCount(f)}</span>
      </button>)}
    </div>

    {found.length === 0 && <p class="ad-empty" role="status">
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
          <button type="button" class="btn sm" disabled={!!busy[a.id]} aria-label={t('setup.addons.add_name', { name })} onClick={() => void add(a)}>
            {busy[a.id] ? <Spinner /> : <Icon name="plus" size={14} />}<span>{t('setup.addons.add')}</span>
          </button>
        </li>;
      })}
    </ul>}
    <div class="ad-more">
      {found.length > cards.length && <button type="button" class="btn sm" onClick={() => setShown((n) => n + PAGE)}>{t('setup.addons.show_more')}</button>}
      {found.length > 0 && <span class="gs-count" role="status">{t('setup.addons.showing', { shown: cards.length, total: found.length })}</span>}
    </div>

    <div class="gs-agents-foot">
      <button type="button" class="btn ghost sm" onClick={() => setSource(true)}>
        <Icon name="folder" size={14} /><span>{t('setup.addons.source')}</span>
      </button>
    </div>
    <p class="gs-sr" role="status" aria-live="polite">{note}</p>
    {approval && <ApprovalDialog approval={approval} names={names} keyLabel={keyLabel} working={approving} onApprove={() => void approve()} onClose={() => { if (!approving) setApproval(null); }} />}
    {source && <SourceDialog machine={machine} onClose={() => setSource(false)} onChecked={checkSource} />}
  </>;
}
