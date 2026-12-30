// The inline OpenPencil workspace and the separate recorded previews.
import { useState, useEffect, useLayoutEffect, useRef } from 'preact/hooks';
import { DesignGroup, type DesignFile, type DesignFlow } from '@lgtm/api/mockups';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { Icon, cx, swap, ago, useNow, clamp, beforeRouteChange, parseRoute } from '../lib';
import * as act from '../actions';
import { Menu } from '../ui';
import { bridgeDesignRoom, createDesignFile, openDesignEditor, openDesignFlowFrame, openMockFrame, useDesignFile, useMockAction, type MockupPlace, type MockPage } from '../server/mockups';
import { reason } from '../server/sync';
import type { ComponentChildren } from 'preact';
import type { Id } from '../types';
import { t as tx } from '../texts';

// ---- the canvas ------------------------------------------------------------------------
// A world drawn at its real size and scaled by the zoom. Fit scales the whole world into
// the window. The Mocks tab uses the same canvas for its large preview.
const ZOOMS = [0.05, 0.1, 0.15, 0.2, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.25, 1.5, 2];
export function useCanvas({ initial = 'fit' as 'fit' | number | null, min = 0.05 } = {}) {
  const view = useRef<HTMLDivElement>(null); const world = useRef<HTMLDivElement>(null);
  const [z, setZ] = useState<number | null>(null); const size = useRef({ w: 0, h: 0, cw: 0, ch: 0 });
  const fitZ = () => { const { w, h, cw, ch } = size.current; if (!w || !cw) return 1; return clamp(Math.min((cw - 64) / w, (ch - 64) / h), min, 2); };
  useLayoutEffect(() => {
    const measure = () => {
      if (!view.current || !world.current) return;
      size.current = { w: world.current.offsetWidth, h: world.current.offsetHeight, cw: view.current.clientWidth, ch: view.current.clientHeight };
      setZ((cur) => cur ?? (initial === 'fit' ? fitZ() : typeof initial === 'number' ? Math.min(1, Math.max(fitZ(), initial)) : Math.min(1, fitZ())));
    };
    measure(); const ro = new ResizeObserver(measure); if (view.current) ro.observe(view.current); if (world.current) ro.observe(world.current); return () => ro.disconnect();
  }, []);
  const zoom = z ?? 1;
  const step = (d: number) => { const i = ZOOMS.findIndex((x) => x >= zoom - 1e-6); setZ(ZOOMS[clamp((i < 0 ? ZOOMS.length - 1 : i) + d, 0, ZOOMS.length - 1)]!); };
  const fit = () => { setZ(fitZ()); requestAnimationFrame(() => view.current?.scrollTo({ left: 0, top: 0 })); };
  return { view, world, zoom, ready: z != null, step, fit, setZ };
}
export type CanvasState = ReturnType<typeof useCanvas>;
interface CanvasProps { c: CanvasState; children?: ComponentChildren; label?: ComponentChildren; empty?: boolean }
export function Canvas({ c, children, label, empty }: CanvasProps) {
  return <div class={cx('dz-canvas', empty && 'nofile')} ref={c.view} data-main>
    {label && <div class="dz-label">{label}</div>}
    <div class="dz-sizer" style={{ width: `calc(${(c.world.current?.offsetWidth || 0) * c.zoom}px + 64px)`, height: `calc(${(c.world.current?.offsetHeight || 0) * c.zoom}px + 64px)` }}>
      <div class="dz-world" ref={c.world} style={{ transform: `scale(${c.zoom})`, '--z': c.zoom, visibility: c.ready ? null : 'hidden' }}>
        {children}
      </div>
    </div>
  </div>;
}
export function ZoomControls({ c }: { c: CanvasState }) {
  return <div class="dz-zoom" role="group" aria-label={tx('design.zoom_controls.zoom')}>
    <button type="button" class="icon-btn sm" aria-label={tx('design.zoom_controls.zoom_out')} onClick={() => c.step(-1)}><Icon name="minus" size={14} /></button>
    <span class="num" aria-live="polite">{Math.round(c.zoom * 100)}%</span>
    <button type="button" class="icon-btn sm" aria-label={tx('design.zoom_controls.zoom_in')} onClick={() => c.step(1)}><Icon name="plus" size={14} /></button>
    <button type="button" class="btn sm ghost" onClick={c.fit}>{tx('design.zoom_controls.fit')}</button>
  </div>;
}

const PALETTE = [tx('design.palette.colour'), tx('design.palette.type'), tx('design.palette.space_and_density'), tx('design.palette.shape'), tx('design.palette.motion'), tx('design.palette.icons')];
const slug = (t: string): string => t.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

interface PickItem { name: string; n: number | null }
const CATS = [tx('design.sections.components'), tx('design.sections.palette')];
const UNIT = {
  Components: 'design.pick_menu.component',
  Palette: 'design.pick_menu.token',
} as const;
interface PickMenuProps { label: string; value: string; items: PickItem[]; onPick: (name: string) => void; unit?: typeof UNIT[keyof typeof UNIT] }
function PickMenu({ label, value, items, onPick, unit }: PickMenuProps) {
  return <Menu class="btn sm filter-btn dz-pick" label={label} width={260} trigger={<><b>{value}</b><Icon name="chevron-down" size={12} /></>} items={items.map((x) => ({ label: x.name, sub: x.n == null ? '' : unit ? tx(unit, { count: x.n }) : String(x.n), checked: x.name === value, onSelect: () => onPick(x.name) }))} />;
}

// A display address is leased to this frame. Closing it also releases an address whose reply was still in flight.
type DesignFrameTarget = { place: MockupPlace; page?: MockPage; flow?: never }
  | { place?: never; page?: never; flow: { repositoryId: string; commit: string; screen: string; state: string; path: string } };
export function ServerDesignFrame({ place, page, flow, title, fallback, onDirty, width = '100%', height = '100%', interactive = false }: DesignFrameTarget & {
  title: string; fallback?: ComponentChildren; onDirty?: (dirty: boolean) => void; width?: number | string; height?: number | string; interactive?: boolean;
}) {
  const [url, setUrl] = useState('');
  const [disconnected, setDisconnected] = useState(false);
  const [error, setError] = useState('');
  const [attempt, retry] = useState(0);
  const [loaded, setLoaded] = useState(false);
  useEffect(() => {
    const mounted = new AbortController();
    let release: (() => Promise<void>) | undefined;
    void (async () => {
      try {
        const frame = await (flow ? openDesignFlowFrame(flow.repositoryId, flow.commit, { screen: flow.screen, state: flow.state, path: flow.path })
          : page ? openMockFrame(place, page) : openDesignEditor(place, () => { if (!mounted.signal.aborted) setDisconnected(true); }, mounted.signal));
        if (mounted.signal.aborted) { void frame.release(); return; }
        release = frame.release;
        setUrl(frame.url);
      } catch (e) { if (!mounted.signal.aborted) setError(reason(e)); }
    })();
    return () => { mounted.abort(); void release?.(); };
  }, [attempt]);
  // A recorded page says when it has drawn something, because it can finish loading long before that. A page that
  // draws nothing shows itself after a while.
  const frame = useRef<HTMLIFrameElement>(null);
  const [arrived, setArrived] = useState(false);
  // A Studio route change can remove the iframe without firing beforeunload
  // in the child. Trust only this editor's own window and display origin.
  const editor = !flow && !page;
  const projectFile = !!place?.projectId;
  useLayoutEffect(() => {
    // The desktop assigns a separate local origin when it mounts the frame.
    if (editor && place && url && frame.current) return bridgeDesignRoom(frame.current, place, frame.current.src);
  }, [editor, url, place?.projectId, place?.repositoryId]);
  useLayoutEffect(() => {
    if (!editor || !url) return;
    const origin = new URL(url).origin;
    const [area, id] = parseRoute().parts;
    let dirty = false;
    let here = location.hash;
    let state = history.state;
    function receive(event: MessageEvent) {
      if (event.source !== frame.current?.contentWindow || event.origin !== origin) return;
      if (event.data?.type === 'lgtm-design-dirty' && typeof event.data.dirty === 'boolean') {
        dirty = event.data.dirty;
        onDirty?.(dirty);
      }
    }
    const stop = beforeRouteChange(() => {
      const [nextArea, nextId, tab, view] = parseRoute().parts;
      // Project links to /file open the repository drawing instead.
      const changesFile = area === 'p' && (projectFile ? view === 'file' : !view);
      const stays = area === nextArea && id === nextId && tab === 'design' && !changesFile;
      if (dirty && !stays && !confirm(tx('design.discard'))) {
        history.replaceState(state, '', here);
        return false;
      }
      here = location.hash;
      state = history.state;
      return true;
    });
    addEventListener('message', receive);
    return () => { stop(); removeEventListener('message', receive); };
  }, [editor, projectFile, url, onDirty]);
  useEffect(() => {
    // Listen before the frame exists, because a fast page reports its drawing before a later listener hears it.
    if (loaded) return;
    const painted = (e: MessageEvent) => {
      if (e.source === frame.current?.contentWindow && e.data === 'lgtm-frame-painted') setLoaded(true);
    };
    addEventListener('message', painted);
    const timer = arrived && setTimeout(() => setLoaded(true), 10_000);
    return () => { removeEventListener('message', painted); if (timer) clearTimeout(timer); };
  }, [url, loaded, arrived]);
  // The design editor shows its own progress.
  const covered = !url || (page || flow) && !loaded;
  if (error && flow) return <span class="dz-ph" role="alert">{error}</span>;
  if (error) return <div class="row" style={{ flexWrap: 'wrap' }} role="alert">
    <span>{error}</span>
    <button type="button" class="btn sm" onClick={() => { setError(''); setUrl(''); setLoaded(false); setArrived(false); retry((n) => n + 1); }}>{tx('mocks.server.retry')}</button>
    {fallback}
  </div>;
  // The text covers the frame until then, because an unfinished page is a white area.
  const box = {
    width: typeof width === 'number' ? `${width}px` : width,
    height: typeof height === 'number' ? `${height}px` : height,
  };
  return <>
    {disconnected && <p class="page warn-text" role="alert">{tx('design.server.disconnected')}</p>}
    <div class="dz-live" style={box}>{url && <iframe
      title={title} src={url} referrerPolicy="no-referrer" ref={frame} onLoad={() => setArrived(true)}
      allow={editor && window.studioFrames ? 'clipboard-read; clipboard-write' : undefined}
      sandbox={page ? 'allow-scripts allow-popups allow-forms' : flow ? 'allow-scripts allow-popups' : 'allow-scripts allow-popups allow-forms allow-same-origin allow-downloads'}
      tabindex={interactive ? 0 : -1}
      style={{ width: '100%', height: '100%', display: 'block', border: 0, pointerEvents: interactive ? undefined : 'none' }}
    />}{covered && <span class="dz-ph" role="status">{tx('app.app.loading')}</span>}</div>
  </>;
}

const VALUE_GROUPS = [DesignGroup.PALETTE, DesignGroup.TYPE, DesignGroup.SPACE, DesignGroup.SHAPE, DesignGroup.MOTION, DesignGroup.ICONS];

export function RefreshDesignButton({ pending, refresh }: { pending: boolean; refresh: () => void }) {
  const label = tx('mocks.design_tab.refresh_the_design');
  return <button type="button" class="icon-btn sm" aria-label={label} data-tip={label} disabled={pending} onClick={refresh}>
    <Icon name="refresh-cw" size={13} />
  </button>;
}

function serverItems(cat: string, file?: DesignFile | null): PickItem[] {
  if (cat === 'Components') {
    const counts = new Map<string, number>();
    for (const component of file?.components ?? []) {
      if (component.group) counts.set(component.group, (counts.get(component.group) ?? 0) + 1);
    }
    return [{ name: tx('design.sections.overview'), n: file?.components.length ?? 0 }, ...[...counts].map(([name, n]) => ({ name, n }))];
  }
  return PALETTE.map((name, i) => ({ name, n: file?.values.filter((v) => v.group === VALUE_GROUPS[i]).length ?? 0 }));
}

export function ServerRepoDesign({ repositoryId, base, catSlug, itemSlug }: {
  repositoryId: Id; base: string; catSlug?: string; itemSlug?: string;
}) {
  const { value: current, error, pending, refresh } = useDesignFile(repositoryId, true, true);
  // A watch can announce a new path while the editor still has unsaved work.
  // Keep the original frame until the user saves, undoes or leaves Design.
  const [dirty, setDirty] = useState(false);
  const previous = useRef(current);
  const replaced = dirty && previous.current?.exists && (!current?.exists || current.path !== previous.current.path);
  const file = replaced ? previous.current : current;
  useLayoutEffect(() => { previous.current = file; }, [file]);
  const creation = useMockAction();
  const requestFile = async (importExisting: boolean) => {
    if (await creation.run(() => createDesignFile(repositoryId, importExisting))) {
      act.toast(tx(importExisting ? 'design.server.import_requested' : 'design.server.creation_requested'));
    }
  };
  const waiting = file === undefined || creation.busy;
  const now = useNow();
  const requested = CATS.find((name) => slug(name) === catSlug);
  const cat = requested ?? CATS[0]!;
  const items = serverItems(cat, file);
  const item = (items.find((value) => slug(value.name) === itemSlug) ?? items[0]!).name;
  const to = (category: string, choice: string) => swap(`${base}/${slug(category)}/${slug(choice)}`);
  const changed = file?.modifiedAt ? timestampMs(file.modifiedAt) : null;
  const age = changed === null ? '' : ago(changed, now);
  return <>
    {(error || creation.error) && <p role="alert" class="page warn-text">{creation.error || error}</p>}
    {pending && file !== undefined && <p class="page muted" role="status">{tx('mocks.server.refreshing')}</p>}
    {replaced && <p class="page warn-text" role="status">{tx('design.server.replaced')}</p>}
    {!file?.exists && <div class="page">
      {file === undefined && !error ? <p role="status">{tx('app.app.loading')}</p> : <>
        <h2>{tx('design.server.no_file')}</h2>
        <div class="row" style={{ flexWrap: 'wrap' }}>
          <RefreshDesignButton pending={pending} refresh={refresh} />
          <button type="button" class="btn sm" disabled={waiting} onClick={() => requestFile(false)}>
            <Icon name="plus" size={13} />
            {tx('design.repo_design.create_design_file')}
          </button>
          <button type="button" class="btn sm primary" disabled={waiting} onClick={() => requestFile(true)}>
            {tx('design.server.import_existing')}
          </button>
        </div>
      </>}
    </div>}
    {file?.exists && <details class="dz-info" open={!!requested}>
      <summary>{tx('design.server.details')}</summary>
      <div class="row">
        <RefreshDesignButton pending={pending} refresh={refresh} />
        <span class="dz-file muted" title={file.path}>
          <span class="mono">{file.path}</span>
          {file.commit && <>{' · '}<span class="mono" title={file.commit}>{file.commit.slice(0, 7)}</span></>}
        </span>
        {file.outdated && <span class="dz-flag warn">{tx('design.server.outdated')}</span>}
        {file.uncommitted && <span class="dz-flag warn">{tx('design.server.uncommitted_changes')}</span>}
        {changed !== null && <time class="muted dz-file" dateTime={new Date(changed).toISOString()}>
          {age === 'now' ? tx('design.server.file_changed_now') : tx('design.server.file_changed_ago', { ago: age })}
        </time>}
      </div>
      {file.sourcePaths.length > 0 && <details class="dz-sources">
        <summary>{tx('design.server.source_paths')} ({file.sourcePaths.length})</summary>
        <ul>{file.sourcePaths.map((path) => <li key={path}><code>{path}</code></li>)}</ul>
      </details>}
      {file.missingFontFamilies.length > 0 && <div style={{ overflowWrap: 'anywhere' }}>
        <span class="warn-text" role="status">
          {tx('design.server.missing_font_families', { families: file.missingFontFamilies.join(', ') })}
        </span>
      </div>}
      <div class="row" style={{ flexWrap: 'wrap' }}>
        <PickMenu label={tx('design.repo_design.category')} value={cat} items={CATS.map((name) => ({ name, n: null }))} onPick={(name) => to(name, serverItems(name, file)[0]!.name)} />
        <Icon name="chevron-right" size={13} class="faint" />
        <PickMenu label={cat} value={item} items={items} unit={UNIT[cat as keyof typeof UNIT]} onPick={(name) => to(cat, name)} />
      </div>
      <DesignDetails cat={cat} item={item} file={file} />
    </details>}
    {file?.exists && <ServerDesignFrame key={file.path} place={{ repositoryId }} onDirty={setDirty} interactive title={tx('design.openpencil')} />}
  </>;
}

export function RecordedRepositoryFlows({ repositoryId, file, frameVersion }: { repositoryId: string; file: DesignFile; frameVersion: number }) {
  const [selection, select] = useState<string>();
  const flowKey = (flow: DesignFlow) => JSON.stringify([flow.screen, flow.state]);
  const opened = file.flows.find((flow) => flowKey(flow) === selection);
  const title = (flow: DesignFlow) => flow.state ? tx('design.flow.screen_and_state', { screen: flow.screen, state: flow.state }) : flow.screen;
  return <section class="page" aria-label={tx('design.server.recorded_flows')}>
    <h3>{tx('design.server.recorded_flows')}</h3>
    <div class="row" style={{ flexWrap: 'wrap' }}>
      {file.flows.map((flow, i) => <button key={i} type="button" class="btn sm" aria-pressed={opened === flow}
        onClick={() => select(opened === flow ? undefined : flowKey(flow))}>{title(flow)}</button>)}
    </div>
    {opened && <ServerDesignFrame key={JSON.stringify([selection, opened.path, file.commit, frameVersion])}
      title={title(opened)} flow={{ ...opened, repositoryId, commit: file.commit }} height="min(65vh, 640px)" interactive />}
  </section>;
}

function DesignDetails({ cat, item, file }: { cat: string; item: string; file: DesignFile }) {
  const components = file.components.filter((component) => item === 'Overview' || component.group === item);
  const values = file.values.filter((value) => value.group === VALUE_GROUPS[PALETTE.indexOf(item)]);
  return cat === 'Components' ? <div class="dz-sheet">
    {components.length ? <div class="dz-comps">
      {components.map((component, index) => <section class="dz-comp" key={index}>
        <header><b>{component.name}</b>{component.group && <span class="dz-flag">{component.group}</span>}</header>
        {(component.rows.length > 0 || component.columns.length > 0) && <table class="table">
          <thead><tr><th>{component.property}</th>{component.columns.map((column, i) => <th key={i}>{column}</th>)}</tr></thead>
          <tbody>{component.rows.map((row, i) => <tr key={i}><th scope="row">{row}</th>{component.columns.map((_, j) => <td key={j} />)}</tr>)}</tbody>
        </table>}
        {component.demoPath && <p class="mono muted">{component.demoPath}</p>}
      </section>)}
    </div> : <p class="muted" data-empty>{tx('design.recorded_design.no_components')}</p>}
  </div> : <div class="dz-sheet wide">
    <table class="table dz-tokens">
      <thead><tr><th>{tx('design.recorded_design.token')}</th><th>{tx('design.palette_sheet.design_file')}</th><th>{tx('design.server.website')}</th></tr></thead>
      <tbody>{values.map((value, index) => <tr key={index}><td class="mono">{value.name}</td><td class="mono">{value.designValue}</td><td class="mono">{value.websiteValue}</td></tr>)}
        {!values.length && <tr><td colspan={3} class="muted" data-empty>{tx('design.recorded_design.no_tokens')}</td></tr>}
      </tbody>
    </table>
  </div>;
}
