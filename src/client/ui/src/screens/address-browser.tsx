import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../lib';
import { t } from '../texts';

interface PageState {
  active: number; tabs: { id: number; title: string }[];
  sharing?: boolean; inspecting?: boolean; picking?: boolean; notice?: string;
  url: string; loading: boolean; back: boolean; forward: boolean; error: string }
interface BrowserBridge {
  listen(listener: (page: PageState) => void): () => void;
  command(name: 'start' | 'new' | 'select' | 'remove' | 'inspect' | 'pick' | 'unshare' | 'open' | 'stop' | 'back' | 'forward' | 'reload' | 'bounds' | 'close', value?: number | string | Record<string, number>): void;
}
declare global { interface Window { studioBrowser?: BrowserBridge } }

// Native views sit above the renderer. Never leave one covering Studio's
// dialogs or drawer. Recompute after layout changes, including CSS transitions.
function trackStage(stage: HTMLElement, bridge: BrowserBridge, tab: number) {
  let frame: number;
  let previous = '';
  const update = () => {
    const r = stage.getBoundingClientRect();
    const covered = !!document.querySelector('.drawer-open, dialog[open], [role="dialog"]:not([hidden])[aria-modal="true"]') ||
      r.width < 2 || r.height < 2 || r.top < 0 || r.left < 0 || r.bottom > innerHeight + 1 || r.right > innerWidth + 1 ||
      document.elementFromPoint(r.left + 1, r.top + 1) !== stage ||
      document.elementFromPoint(r.right - 1, r.bottom - 1) !== stage ||
      Array.from(document.querySelectorAll('[role="dialog"], [role="alertdialog"], dialog[open], .menu, [role="menu"], .popover, .toasts > .toast')).some(el => {
        const b = el.getBoundingClientRect();
        return b.width && b.height && b.left < r.right && b.right > r.left && b.top < r.bottom && b.bottom > r.top;
      });
    const viewportWidth = Number(stage.dataset.width || 0), viewportHeight = Number(stage.dataset.height || 0);
    const key = covered ? 'hidden' : [r.x, r.y, r.width, r.height, viewportWidth, viewportHeight, devicePixelRatio].join(',');
    if (key !== previous) {
      previous = key;
      bridge.command('bounds', covered ? undefined : { tab, x: r.x, y: r.y, width: r.width, height: r.height, viewportWidth, viewportHeight });
    }
  };
  function schedule() {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(update);
  }
  const size = new ResizeObserver(schedule);
  size.observe(stage);
  const overlays = new MutationObserver(schedule);
  overlays.observe(document.body, { childList: true, attributes: true, subtree: true, attributeFilter: ['hidden', 'open', 'class', 'style', 'data-width', 'data-height'] });
  const events = ['resize', 'scroll', 'transitionrun', 'transitionend', 'transitioncancel', 'animationstart', 'animationend', 'animationcancel', 'focusin', 'focusout'];
  events.forEach(event => window.addEventListener(event, schedule, true));
  update();
  return () => {
    size.disconnect();
    overlays.disconnect();
    events.forEach(event => window.removeEventListener(event, schedule, true));
    cancelAnimationFrame(frame);
    bridge.command('bounds');
  };
}

type Size = { w: number; h: number };
const limit = (n: number) => Math.max(100, Math.min(4096, Math.round(n)));

function Dimension({ label, value, change }: { label: string; value: number; change: (n: number) => void }) {
  const [edit, setEdit] = useState<string>();
  return <input type="number" class="input mono" min={100} max={4096} aria-label={label} value={edit ?? value}
    onInput={e => setEdit(e.currentTarget.value)}
    onKeyDown={e => {
      if (e.key === 'Enter') e.currentTarget.blur();
      if (e.key === 'Escape') { e.currentTarget.value = String(value); e.currentTarget.blur(); }
    }}
    onBlur={e => {
      if (e.currentTarget.value) change(limit(e.currentTarget.valueAsNumber));
      setEdit(undefined);
    }} />;
}

function Grips({ size, scale, resize }: { size: Size; scale: number; resize: (next: Size) => void }) {
  const drag = useRef<{ x: number; y: number; size: Size; scale: number; id: number } | null>(null);
  return <>{(['left', 'right', 'bottom', 'corner'] as const).map(edge => {
    const adjust = (base: Size, x: number, y: number) => resize({
      w: limit(base.w + (edge === 'left' ? -x : edge === 'bottom' ? 0 : x)),
      h: limit(base.h + (edge === 'bottom' || edge === 'corner' ? y : 0)),
    });
    return <button type="button" key={edge} class={'bw-grip ' + edge} aria-label={t(`browser.tools.${edge}`)}
      onPointerDown={e => {
        if (e.button !== 0 || !e.isPrimary) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        drag.current = { x: e.clientX, y: e.clientY, size, scale, id: e.pointerId };
      }}
      onPointerMove={e => {
        const start = drag.current;
        if (!start || e.pointerId !== start.id) return;
        adjust(start.size, (e.clientX - start.x) * 2 / start.scale, (e.clientY - start.y) * 2 / start.scale);
      }}
      onLostPointerCapture={() => { drag.current = null; }}
      onKeyDown={e => {
        const step = e.shiftKey ? 10 : 1;
        if (!e.key.startsWith('Arrow')) return;
        e.preventDefault();
        adjust(size, e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0,
          e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0);
      }} />;
  })}</>;
}

export function AddressBrowser({ bridge }: { bridge: BrowserBridge }) {
  const [page, setPage] = useState<PageState>({ active: 0, tabs: [], url: '', loading: false, back: false, forward: false, error: '' });
  const [draft, setDraft] = useState<string | null>(null);
  const [sizes, setSizes] = useState<Record<number, Size>>({});
  const [room, setRoom] = useState<Size>({ w: 0, h: 0 });
  const canvas = useRef<HTMLDivElement>(null);
  const address = useRef<HTMLInputElement>(null);
  const strip = useRef<HTMLDivElement>(null);
  const custom = sizes[page.active];
  const width = custom?.w ?? 0;
  const size = custom ?? { w: limit(room.w), h: limit(room.h) };
  const scale = Math.max(0.001, Math.min(1, room.w / size.w, room.h / size.h));
  function resize(next?: Size) {
    const updated = { ...sizes };
    if (next) updated[page.active] = next;
    else delete updated[page.active];
    setSizes(updated);
  }
  const stage = useRef<HTMLDivElement>(null);
  const visible = !!page.url && !page.error;
  useLayoutEffect(() => {
    const unsubscribe = bridge.listen(setPage);
    bridge.command('start');
    return () => { unsubscribe(); bridge.command('close'); };
  }, [bridge]);
  useLayoutEffect(() => {
    setDraft(null);
    if (page.active && !page.url) address.current?.focus();
  }, [page.active]);
  useLayoutEffect(() => {
    strip.current?.querySelector('[aria-pressed="true"]')?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    setSizes(prev => Object.fromEntries(Object.entries(prev).filter(([id]) => page.tabs?.some(tab => tab.id === +id))));
  }, [page.active, page.tabs?.length]);
  useLayoutEffect(() => {
    const el = canvas.current;
    if (!el) return;
    const measure = () => setRoom({ w: Math.max(0, el.clientWidth - 36), h: Math.max(0, el.clientHeight - 36) });
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    measure();
    return () => observer.disconnect();
  }, [visible]);
  useLayoutEffect(() => visible && stage.current ? trackStage(stage.current, bridge, page.active) : undefined, [visible, bridge, page.active, page.inspecting]);
  const open = () => {
    const url = (draft ?? page.url).trim();
    if (!url) return;
    bridge.command('open', url);
    setDraft(null);
  };
  return <div class="bw bw-native">
    <div class="bw-tabs" role="group" aria-label={t('browser.tools.tabs')}>
      <div class="bw-strip" ref={strip}>
        {page.tabs?.map(tab => <div class="bw-tab" key={tab.id} data-current={tab.id === page.active}>
          <button type="button" class="truncate" title={tab.title} aria-pressed={tab.id === page.active}
            onClick={() => bridge.command('select', tab.id)}>{tab.title || t('browser.tools.new')}</button>
          <button type="button" class="icon-btn" aria-label={[t('browser.tools.close'), tab.title || t('browser.tools.new')].join(' ')}
            onClick={() => bridge.command('remove', tab.id)}><Icon name="x" size={13} /></button>
        </div>)}
      </div>
      <button type="button" class="icon-btn" aria-label={t('browser.tools.new')} disabled={page.tabs?.length >= 16}
        onClick={() => bridge.command('new')}><Icon name="plus" size={16} /></button>
    </div>
    <form class="bw-bar" onSubmit={e => { e.preventDefault(); open(); }}>
      <div class="bw-nav">
        <button class="icon-btn" type="button" aria-label={t('browser.address.back')} disabled={!page.back} onClick={() => { setDraft(null); bridge.command('back'); }}><Icon name="arrow-left" size={15} /></button>
        <button class="icon-btn" type="button" aria-label={t('browser.address.forward')} disabled={!page.forward} onClick={() => { setDraft(null); bridge.command('forward'); }}><Icon name="arrow-right" size={15} /></button>
        <button class="icon-btn" type="button" aria-label={page.loading ? t('browser.browser_page.stop') : t('browser.browser_page.reload')} disabled={!page.url}
          onClick={() => bridge.command(page.loading ? 'stop' : 'reload')}><Icon name={page.loading ? 'square' : 'refresh-cw'} size={14} /></button>
      </div>
      <div class="bw-url">
        <input ref={address} class="input mono" aria-label={t('browser.address.url')} placeholder={t('browser.address.example')} autoComplete="off" spellcheck={false}
          value={draft ?? page.url} onInput={e => setDraft(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Escape') setDraft(null); }} />
        <button class="btn sm" type="submit" disabled={!(draft ?? page.url).trim()}>{t('browser.address.go')}</button>
      </div>
      <div class="seg" role="group" aria-label={t('browser.browser_page.size')}>
        {([390, 820, 0] as const).map(n => <button key={n} type="button" aria-pressed={width === n} onClick={() => resize(n ? { w: n, h: n === 390 ? 844 : 1180 } : undefined)}>
          {n === 390 ? t('browser.viewport.phone') : n ? t('browser.viewport.tablet') : t('browser.viewport.full')}
        </button>)}
      </div>
      <div class="bw-tools">
        {page.sharing && <button type="button" class="btn sm" onClick={() => bridge.command('unshare')}>{t('browser.tools.unshare')}</button>}
        <button type="button" class="btn sm" disabled={!visible || page.loading} aria-pressed={!!page.picking}
          aria-label={t('browser.browser_page.pick_an_element')} onClick={() => bridge.command('pick')}>
          <Icon name="target" size={14} />{t('browser.tools.pick')}</button>
        <button type="button" class="btn sm" disabled={!visible} aria-pressed={!!page.inspecting}
          onClick={() => bridge.command('inspect')}><Icon name="scan-search" size={14} />{t('browser.tools.inspect')}</button>
      </div>
    </form>
    {page.inspecting && visible && <div class="bw-dimensions" key={page.active}>
      <Dimension label={t('browser.tools.width')} value={size.w} change={w => resize({ ...size, w })} /> ×
      <Dimension label={t('browser.tools.height')} value={size.h} change={h => resize({ ...size, h })} />
      <button type="button" class="icon-btn" aria-label={t('browser.tools.rotate')} onClick={() => resize({ w: size.h, h: size.w })}><Icon name="arrow-up-down" size={14} /></button>
      <span class="mono muted">{Math.round(scale * 100)}%</span>
      <button type="button" class="btn sm" onClick={() => resize()}>{t('browser.tools.reset')}</button>
    </div>}
    {visible ? <div class={'bw-canvas' + (page.inspecting ? ' inspect' : '')} ref={canvas}>
      <div class="bw-surface" style={page.inspecting ? { width: Math.round(size.w * scale) + 'px', height: Math.round(size.h * scale) + 'px' } : { maxWidth: width ? width + 'px' : 'none' }}>
        <div class="bw-host" ref={stage} data-width={page.inspecting ? size.w : undefined} data-height={page.inspecting ? size.h : undefined} aria-busy={page.loading} />
        {page.inspecting && <Grips size={size} scale={scale} resize={resize} />}
      </div>
    </div>
      : <div class="bw-none">
        <Icon name={page.error ? 'triangle-alert' : 'monitor'} size={22} class="muted" />
        {page.error ? <strong role="alert">{page.error === 'invalid' || page.error === 'blocked' ? t('browser.address.invalid') : t('browser.address.failed')}</strong> : <strong>{t('browser.address.start')}</strong>}
        <span class="muted">{t('browser.address.note')}</span>
      </div>}
    <div class="bw-origin mono truncate" role="status">{page.picking ? t('browser.tools.picking') : page.notice === 'copied' ? t('browser.tools.copied') : page.notice === 'failed' ? t('browser.tools.failed') : page.loading ? t('browser.address.loading') : page.url && !page.error ? new URL(page.url).origin : ''}</div>
  </div>;
}
