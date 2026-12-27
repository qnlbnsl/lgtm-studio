// Home: a row of command center tabs over a grid of widgets. "Default" comes with Studio, each Dashboard add-on that
// is on adds a tab with its author, and "New" makes an empty command center. The layout of each command center is
// saved for the person through saveCommandCenter. A widget whose add-on is off is not drawn, and its placement is kept.
//
// A server without the Home service keeps the earlier Home: "Default" with "Needs attention" alone and no arranging.
import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon, cx, go } from '../../lib';
import * as act from '../../actions';
import { KIND_LABEL } from '../../data';
import { Dialog, Tabs } from '../../ui';
import {
  addonFailure, addonsOffered, commandCentersOffered, createCommandCenter, deleteCommandCenter, saveCommandCenter, watchAddons, watchCommandCenters,
  type CommandCenter,
} from '../../server/addons';
import type { Route, State } from '../../types';
import { t as tx } from '../../texts';
import { addonByline } from '../addons-shared';
import { NeedsAttention, homePath, useAttention } from './attention';
import { WidgetGrid, type Tile } from './grid';
import { centerTabs, pickCenter, isSize, joinWords, mergeShown, nearestSize, newCenterName, offeredSizes, type Size } from './layout';
import { WidgetsPanel, type PanelEntry } from './panel';
import { SaveQueue, type Intent, type Placement, type Scope } from './saves';
import { WidgetBody, type Entry } from './widgets';
import './home.css';

const ATTENTION = 'studio/needs-attention';

type Center = Pick<CommandCenter, 'key' | 'name' | 'by' | 'origin' | 'shown'> & {
  scope?: { repositoryIds: string[]; kinds: string[] } | undefined;
  placements: Placement[];
  record?: CommandCenter;
};

const FALLBACK_CENTER: Center = {
  key: 'default', name: tx('home.centers.default'), by: '', origin: 'studio', shown: true,
  scope: { repositoryIds: [], kinds: [] }, placements: [{ widget: ATTENTION, size: 'L' }],
};
const FALLBACK_ENTRY: Entry = {
  key: ATTENTION, name: tx('home.home.needs_attention'), sizes: ['M', 'L'], size: 'L', available: true, from: '',
  addonId: undefined, view: undefined, sample: undefined,
};

const sizeOf = (size: string, sizes: readonly string[]): Size => nearestSize(isSize(size) ? size : 'M', offeredSizes(sizes));
const NO_SCOPE: Scope = { repositoryIds: [], kinds: [] };
const scopeOf = (center: Center): Scope => ({ repositoryIds: [...center.scope?.repositoryIds ?? []], kinds: [...center.scope?.kinds ?? []] });
const intentOf = (center: Center): Intent => ({ placements: center.placements, scope: scopeOf(center) });
const REQUEST_KINDS = ['question', 'approval', 'merge', 'failed'];

function ScopeChips({ s, scope, onChange }: { s: State; scope: Scope; onChange?: (() => void) | undefined }) {
  const repositories = scope.repositoryIds.length
    ? scope.repositoryIds.map((id) => s.repos.find((repo) => repo.id === id)?.name ?? id)
    : [tx('home.centers.all_repositories')];
  const kinds = scope.kinds.length
    ? joinWords(scope.kinds.map((kind) => KIND_LABEL[kind] ?? kind), tx('home.centers.and'))
    : tx('home.centers.every_type');
  return <div class="hc-scope-row">
    <ul class="hc-scope" aria-label={tx('home.centers.scope')}>
      {[...repositories, kinds].map((word) => <li key={word} class="hc-chip" title={word}>{word}</li>)}
    </ul>
    {onChange && <button type="button" class="btn sm ghost" onClick={onChange}>{tx('home.centers.change_scope')}</button>}
  </div>;
}

/** Chooses the repositories and the request types a command center shows. None chosen means all of them. */
function ScopeDialog({ s, center, scope, onSave, onClose }: { s: State; center: string; scope: Scope; onSave: (scope: Scope) => void; onClose: () => void }) {
  const [repos, setRepos] = useState<string[]>(scope.repositoryIds);
  const [kinds, setKinds] = useState<string[]>(scope.kinds);
  const flip = (list: string[], id: string) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id]);
  // The chosen repositories keep the order of the repository list; one that no longer exists stays chosen.
  const ordered = (chosen: string[], order: string[]) => [...order.filter((id) => chosen.includes(id)), ...chosen.filter((id) => !order.includes(id))];
  return <Dialog title={tx('home.centers.change_scope')} context={center} onClose={onClose} size="sm"
    onSubmit={() => { onSave({ repositoryIds: ordered(repos, s.repos.map((r) => r.id)), kinds: ordered(kinds, REQUEST_KINDS) }); onClose(); }}
    foot={<>
      <button type="button" class="btn" onClick={onClose}>{tx('home.centers.cancel')}</button>
      <button type="submit" class="btn primary">{tx('home.centers.save_scope')}</button>
    </>}>
    <fieldset class="hc-scope-set">
      <legend>{tx('home.centers.repositories')}</legend>
      {s.repos.map((repo) => <label key={repo.id} class="check">
        <input type="checkbox" checked={repos.includes(repo.id)} onChange={() => setRepos(flip(repos, repo.id))} />
        <span class="mono">{repo.name}</span>
      </label>)}
    </fieldset>
    <fieldset class="hc-scope-set">
      <legend>{tx('home.centers.request_types')}</legend>
      {REQUEST_KINDS.map((kind) => <label key={kind} class="check">
        <input type="checkbox" checked={kinds.includes(kind)} onChange={() => setKinds(flip(kinds, kind))} />
        {KIND_LABEL[kind]}
      </label>)}
    </fieldset>
  </Dialog>;
}

export function CommandCenters({ s, route, top }: { s: State; route: Route; top?: ComponentChildren }) {
  const offered = commandCentersOffered();
  const home = offered ? watchCommandCenters() : undefined;
  const hasAddons = addonsOffered();
  const catalog = hasAddons ? watchAddons() : undefined;
  const loading = offered && !home;
  const [editing, setEditing] = useState(false);
  const [panel, setPanel] = useState(false);
  const [scoping, setScoping] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [removing, setRemoving] = useState(false);
  const [creating, setCreating] = useState(false);
  const [, redraw] = useState(0);

  const centers: Center[] = home
    ? centerTabs(home.centers).map((record) => ({ ...record, placements: record.placements.map(({ widget, size, columns, height }) => ({ widget, size, columns, height })), record }))
    : [FALLBACK_CENTER];
  const registry = new Map<string, Entry>((home?.widgets ?? [FALLBACK_ENTRY]).map((entry) => [entry.key, entry]));
  const addons = new Map((catalog?.addons ?? []).map((addon) => [addon.id, addon]));
  const wanted = route.query.get('center') ?? 'default';
  const center = pickCenter(centers, wanted);

  // One queue of saves for each command center. The latest server copy is read when a save is sent.
  const latest = useRef(new Map<string, Center>());
  latest.current = new Map(centers.map((c) => [c.key, c]));
  const queues = useRef(new Map<string, SaveQueue>());
  const queueOf = (key: string) => {
    let queue = queues.current.get(key);
    if (!queue) {
      queue = new SaveQueue({
        send: (intent) => {
          const record = latest.current.get(key)?.record;
          if (!record) return Promise.reject(new Error(tx('home.centers.gone')));
          const { $typeName: _, ...fields } = record;
          return saveCommandCenter({ center: { ...fields, placements: intent.placements, scope: intent.scope } });
        },
        saved: () => { const c = latest.current.get(key); return c && intentOf(c); },
        changed: () => redraw((n) => n + 1),
        failed: (error) => act.toast(addonFailure(error), 'error'),
      });
      queues.current.set(key, queue);
    }
    return queue;
  };
  // Each copy the watch brings is offered to that command center's queue.
  const copies = home ? JSON.stringify(home.centers.map((c) => [c.key, c.placements, c.scope])) : '';
  useEffect(() => {
    for (const [key, queue] of queues.current) {
      const c = latest.current.get(key);
      if (c) queue.arrived(intentOf(c));
    }
  }, [copies]);

  const key = center?.key ?? '';
  const draft = center && queues.current.get(key)?.draft;
  const placements = draft?.placements ?? center?.placements ?? [];
  const scope = draft?.scope ?? (center ? scopeOf(center) : NO_SCOPE);
  const shown = (p: Placement) => !!registry.get(p.widget)?.available;
  const visible = placements.filter(shown);
  const attention = useAttention(s, scope);
  const busy = !!center && !!queues.current.get(key)?.busy;

  // Arranging and the scope dialog end with a change of tab.
  useEffect(() => { setEditing(false); setScoping(false); setDeleting(false); }, [key]);

  const save = (next: Placement[], nextScope = scope) => { if (center?.record) queueOf(key).edit({ placements: next, scope: nextScope }); };
  const order = (keys: string[]) => {
    const byKey = new Map(visible.map((p) => [p.widget, p]));
    save(mergeShown(placements, shown, keys.map((k) => byKey.get(k)!).filter(Boolean)));
  };
  const resize = (widget: string, size: Size, columns = 0, height = 0) => save(placements.map((p) => (p.widget === widget ? { ...p, size, columns, height } : p)));
  const remove = (widget: string) => save(placements.filter((p) => p.widget !== widget));
  const add = (entry: Entry) => save([...placements, { widget: entry.key, size: sizeOf(entry.size, entry.sizes) }]);
  const removeCenter = async () => {
    if (center?.origin !== 'person' || removing || busy) return;
    setRemoving(true);
    try {
      await deleteCommandCenter({ key });
      queues.current.delete(key);
      setDeleting(false);
      setPanel(false);
      go('/home');
    } catch (error) {
      act.toast(addonFailure(error), 'error');
    } finally {
      setRemoving(false);
    }
  };
  const makeNew = async () => {
    if (!home || creating) return;
    setCreating(true);
    try {
      const { key: made } = await createCommandCenter({ name: newCenterName(tx('home.centers.new_name'), home.centers.map((c) => c.name)) });
      go(homePath(made, null));
      setPanel(true);
    } catch (error) {
      act.toast(addonFailure(error), 'error');
    } finally {
      setCreating(false);
    }
  };

  const sourceOf = (entry: Entry): ComponentChildren => {
    if (!entry.addonId) return undefined;
    const addon = addons.get(entry.addonId);
    const manifest = addon?.manifest;
    const label = !manifest ? entry.from : manifest.name === entry.name ? addonByline(addon.shipped, manifest.by) : manifest.name;
    return <><Icon name="package" size={12} /><span>{label}</span></>;
  };
  const panelSource = (entry: Entry) => {
    if (!entry.addonId && entry.key.startsWith('studio/')) return addonByline(true);
    const addon = entry.addonId ? addons.get(entry.addonId) : undefined;
    const manifest = addon?.manifest;
    const byline = addon && addonByline(addon.shipped, manifest?.by);
    if (!manifest || !byline) return entry.from;
    return manifest.name === entry.name ? byline : tx('home.centers.widget_source', { name: manifest.name, byline });
  };
  const tiles: Tile[] = visible.map((placement) => {
    const entry = registry.get(placement.widget)!;
    const size = sizeOf(placement.size, entry.sizes);
    return {
      key: entry.key, name: entry.name, size, columns: placement.columns || 0, height: placement.height || 0, sizes: entry.sizes, source: sourceOf(entry),
      count: entry.key === ATTENTION ? attention.all.length + attention.files.length + attention.signIns.length : undefined,
      // Each command center keeps its own search and filters.
      body: entry.key === ATTENTION
        ? <NeedsAttention key={key} s={s} route={route} center={key} scope={scope} attention={attention} size={size} panelOpen={panel} />
        : <WidgetBody s={s} scope={scope} entry={entry} size={size} />,
    };
  });
  // A placed widget whose add-on is off is not drawn, but the panel lists it so it can be removed.
  const placed: PanelEntry[] = placements.map((p) => {
    const entry = registry.get(p.widget);
    return entry ? { ...entry, from: panelSource(entry), off: !entry.available } : { ...FALLBACK_ENTRY, key: p.widget, name: p.widget, from: '', off: true };
  });
  const placedKeys = new Set(placements.map((p) => p.widget));
  const available = [...registry.values()].filter((entry) => entry.available && !placedKeys.has(entry.key))
    .map((entry) => ({ ...entry, from: panelSource(entry) }));

  return <div class="view home hc-home">
    <h1 class="sr">{tx('home.centers.title')}</h1>
    <div class="hc-bar" aria-busy={loading || busy}>
      <nav class="tabrow hc-tabs" aria-label={tx('home.centers.tabs')}>
        <Tabs base="/home?center=" current={key} tabs={centers.map((c) => {
          const addon = c.origin === 'addon' ? addons.get(c.key.split('/', 1)[0]!) : undefined;
          const byline = c.origin === 'person' ? tx('home.centers.by_you')
            : c.origin === 'addon' && hasAddons && !catalog ? undefined : addonByline(addon?.shipped ?? false, c.by);
          return {
            id: c.key, icon: c.key === 'default' ? 'house' : 'layout-dashboard',
            label: <>{c.name}{byline && <>{' '}<small class="hc-by">{byline}</small></>}</>,
          };
        })} />
        {offered && <button type="button" class="tab hc-new" disabled={!home || creating} aria-busy={creating} onClick={() => void makeNew()}>
          <Icon name="plus" size={14} /><span>{tx('home.centers.new')}</span>
        </button>}
      </nav>
      {offered && center && <div class="hc-actions">
        {center.origin === 'person' && <button type="button" class="btn sm" disabled={busy || removing} onClick={() => setDeleting(true)}
          aria-label={tx('home.centers.delete')} title={tx('home.centers.delete')}><Icon name="trash-2" size={14} /></button>}
        {editing
          ? <button type="button" class="btn sm primary" onClick={() => setEditing(false)}><Icon name="check" size={14} /><span class="hc-label">{tx('home.centers.done')}</span></button>
          : <button type="button" class="btn sm" disabled={!home || !tiles.length} onClick={() => setEditing(true)}>
            <Icon name="grip-vertical" size={14} /><span class="hc-label">{tx('home.centers.arrange')}</span>
          </button>}
        <button type="button" class="btn sm" aria-expanded={panel} disabled={!home} onClick={() => setPanel(!panel)}>
          <Icon name="sliders-horizontal" size={14} /><span class="hc-label">{tx('home.centers.widgets')}</span><span class="seg-n">{tiles.length}</span>
        </button>
      </div>}
    </div>
    {!center ? <div class="hc-body">
      <div class="hc-empty">
        <p>{tx('home.centers.no_centers')}</p>
        <button type="button" class="btn sm" disabled={creating} onClick={() => void makeNew()}><Icon name="plus" size={14} />{tx('home.centers.new')}</button>
      </div>
    </div> : <div class={cx('hc', panel && home && 'open')}>
      <div class="hc-body">
        {loading && <p class="hc-status" role="status">{tx('home.centers.loading')}</p>}
        {key === 'default' && top}
        <ScopeChips s={s} scope={scope} onChange={home && key !== 'default' ? () => setScoping(true) : undefined} />
        {tiles.length
          ? <WidgetGrid tiles={tiles} editing={editing} onOrder={order} onSize={resize} onRemove={remove} />
          : <div class="hc-empty">
            <p>{tx('home.centers.empty')}</p>
            <button type="button" class="btn sm" disabled={!home} onClick={() => setPanel(true)}><Icon name="plus" size={14} />{tx('home.centers.add_widgets')}</button>
          </div>}
      </div>
      {panel && home && <WidgetsPanel center={center.name} busy={busy} placed={placed} more={available}
        onAdd={add} onRemove={remove} onClose={() => setPanel(false)} />}
    </div>}
    {deleting && center && <Dialog title={tx('home.centers.delete')} onClose={() => setDeleting(false)} size="sm"
      onSubmit={() => void removeCenter()} foot={<>
        <button type="button" class="btn" disabled={removing} onClick={() => setDeleting(false)}>{tx('home.centers.cancel')}</button>
        <button type="submit" class="btn danger" disabled={busy || removing}>{tx('home.centers.delete')}</button>
      </>}>
      <p>{tx('home.centers.delete_body', { name: center.name })}</p>
    </Dialog>}
    {scoping && center && <ScopeDialog s={s} center={center.name} scope={scope} onClose={() => setScoping(false)}
      onSave={(next) => save(placements, next)} />}
  </div>;
}
