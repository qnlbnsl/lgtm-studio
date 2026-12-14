// Home: a row of command center tabs over a grid of widgets. "Default" comes with Studio, each Dashboard add-on that
// is on adds a tab with its author, and "New" makes an empty command center. The layout of each command center is
// saved for the person through saveCommandCenter. A widget whose add-on is off is not drawn, and its placement is kept.
//
// A server without the Home service keeps the earlier Home: "Default" with "Needs attention" alone and no arranging.
import type { ComponentChildren } from 'preact';
import { useEffect, useState } from 'preact/hooks';
import { Icon, cx, go } from '../../lib';
import * as act from '../../actions';
import { KIND_LABEL } from '../../data';
import { Tabs } from '../../ui';
import {
  addonFailure, addonsOffered, commandCentersOffered, createCommandCenter, saveCommandCenter, watchAddons, watchCommandCenters,
  type CommandCenter,
} from '../../server/addons';
import type { Route, State } from '../../types';
import { t as tx } from '../../texts';
import { NeedsAttention, homePath, useAttention } from './attention';
import { WidgetGrid, type Tile } from './grid';
import { centerTabs, isSize, joinWords, mergeShown, nearestSize, newCenterName, offeredSizes, type Size } from './layout';
import { WidgetsPanel } from './panel';
import { WidgetBody, type Entry } from './widgets';
import './home.css';

const ATTENTION = 'studio/needs-attention';

interface Placement { widget: string; size: string }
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
const same = (a: readonly Placement[], b: readonly Placement[]) =>
  a.length === b.length && a.every((p, i) => p.widget === b[i]!.widget && p.size === b[i]!.size);

function ScopeChips({ s, scope }: { s: State; scope: Center['scope'] }) {
  const repositories = scope?.repositoryIds.length
    ? scope.repositoryIds.map((id) => s.repos.find((repo) => repo.id === id)?.name ?? id)
    : [tx('home.centers.all_repositories')];
  const kinds = scope?.kinds.length
    ? joinWords(scope.kinds.map((kind) => KIND_LABEL[kind] ?? kind), tx('home.centers.and'))
    : tx('home.centers.every_type');
  return <ul class="hc-scope" aria-label={tx('home.centers.scope')}>
    {[...repositories, kinds].map((word) => <li key={word} class="hc-chip" title={word}>{word}</li>)}
  </ul>;
}

export function CommandCenters({ s, route, top }: { s: State; route: Route; top?: ComponentChildren }) {
  const offered = commandCentersOffered();
  const home = offered ? watchCommandCenters() : undefined;
  const catalog = addonsOffered() ? watchAddons() : undefined;
  const loading = offered && !home;
  const [editing, setEditing] = useState(false);
  const [panel, setPanel] = useState(false);
  const [drafts, setDrafts] = useState<Record<string, Placement[]>>({});
  const [saving, setSaving] = useState(0);
  const [creating, setCreating] = useState(false);

  const centers: Center[] = home
    ? centerTabs(home.centers).map((record) => ({ ...record, placements: record.placements.map(({ widget, size }) => ({ widget, size })), record }))
    : [FALLBACK_CENTER];
  const registry = new Map<string, Entry>((home?.widgets ?? [FALLBACK_ENTRY]).map((entry) => [entry.key, entry]));
  const wanted = route.query.get('center') ?? 'default';
  const center = centers.find((c) => c.key === wanted) ?? centers[0]!;
  const placements = drafts[center.key] ?? center.placements;
  const shown = (p: Placement) => !!registry.get(p.widget)?.available;
  const visible = placements.filter(shown);
  const attention = useAttention(s, center.scope);

  // Arranging ends with a change of tab.
  useEffect(() => setEditing(false), [center.key]);
  // A draft stands in for the saved layout until the server's layout matches it.
  const saved = JSON.stringify(center.placements);
  useEffect(() => {
    const draft = drafts[center.key];
    if (draft && same(draft, center.placements)) setDrafts(({ [center.key]: _, ...rest }) => rest);
  }, [saved, center.key]);

  const save = async (next: Placement[]) => {
    const record = center.record;
    if (!record) return;
    const key = center.key;
    setDrafts((all) => ({ ...all, [key]: next }));
    setSaving((n) => n + 1);
    try {
      const { $typeName: _, ...fields } = record;
      await saveCommandCenter({ center: { ...fields, placements: next } });
    } catch (error) {
      setDrafts(({ [key]: _, ...rest }) => rest);
      act.toast(addonFailure(error), 'error');
    } finally {
      setSaving((n) => n - 1);
    }
  };
  const order = (keys: string[]) => {
    const byKey = new Map(visible.map((p) => [p.widget, p]));
    void save(mergeShown(placements, shown, keys.map((key) => byKey.get(key)!).filter(Boolean)));
  };
  const resize = (key: string, size: Size) => void save(placements.map((p) => (p.widget === key ? { ...p, size } : p)));
  const remove = (key: string) => void save(placements.filter((p) => p.widget !== key));
  const add = (entry: Entry) => void save([...placements, { widget: entry.key, size: sizeOf(entry.size, entry.sizes) }]);
  const makeNew = async () => {
    if (!home || creating) return;
    setCreating(true);
    try {
      const { key } = await createCommandCenter({ name: newCenterName(tx('home.centers.new_name'), home.centers.map((c) => c.name)) });
      go(homePath(key, null));
      setPanel(true);
    } catch (error) {
      act.toast(addonFailure(error), 'error');
    } finally {
      setCreating(false);
    }
  };

  const sourceOf = (entry: Entry): ComponentChildren => {
    if (!entry.addonId) return undefined;
    const manifest = catalog?.addons.find((addon) => addon.id === entry.addonId)?.manifest;
    const label = !manifest ? entry.from : manifest.name === entry.name ? tx('home.centers.by', { name: manifest.by }) : manifest.name;
    return <><Icon name="package" size={12} /><span>{label}</span></>;
  };
  const tiles: Tile[] = visible.map((placement) => {
    const entry = registry.get(placement.widget)!;
    const size = sizeOf(placement.size, entry.sizes);
    return {
      key: entry.key, name: entry.name, size, sizes: entry.sizes, source: sourceOf(entry),
      count: entry.key === ATTENTION ? attention.all.length + attention.files.length : undefined,
      body: entry.key === ATTENTION
        ? <NeedsAttention s={s} route={route} center={center.key} scope={center.scope} size={size} panelOpen={panel} />
        : <WidgetBody entry={entry} size={size} />,
    };
  });
  const placedKeys = new Set(visible.map((p) => p.widget));
  const available = [...registry.values()].filter((entry) => entry.available);

  return <div class="view home hc-home">
    <h1 class="sr">{tx('home.centers.title')}</h1>
    <div class="hc-bar" aria-busy={loading || saving > 0}>
      <nav class="tabrow hc-tabs" aria-label={tx('home.centers.tabs')}>
        <Tabs base="/home?center=" current={center.key} tabs={centers.map((c) => ({
          id: c.key, icon: c.key === 'default' ? 'house' : 'layout-dashboard',
          label: <>{c.name}{(c.origin === 'person' || c.by) && <>{' '}<small class="hc-by">{c.origin === 'person' ? tx('home.centers.by_you') : tx('home.centers.by', { name: c.by })}</small></>}</>,
        }))} />
        {offered && <button type="button" class="tab hc-new" disabled={!home || creating} aria-busy={creating} onClick={() => void makeNew()}>
          <Icon name="plus" size={14} /><span>{tx('home.centers.new')}</span>
        </button>}
      </nav>
      {offered && <div class="hc-actions">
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
    <div class={cx('hc', panel && home && 'open')}>
      <div class="hc-body">
        {center.key === 'default' && top}
        <ScopeChips s={s} scope={center.scope} />
        {tiles.length
          ? <WidgetGrid tiles={tiles} editing={editing} onOrder={order} onSize={resize} onRemove={remove} />
          : <div class="hc-empty">
            <p>{tx('home.centers.empty')}</p>
            <button type="button" class="btn sm" disabled={!home} onClick={() => setPanel(true)}><Icon name="plus" size={14} />{tx('home.centers.add_widgets')}</button>
          </div>}
      </div>
      {panel && home && <WidgetsPanel center={center.name} busy={saving > 0}
        placed={visible.map((p) => registry.get(p.widget)!)} more={available.filter((entry) => !placedKeys.has(entry.key))}
        onAdd={add} onRemove={remove} onClose={() => setPanel(false)} />}
    </div>
  </div>;
}
