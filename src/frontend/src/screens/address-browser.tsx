import { useLayoutEffect, useRef, useState } from 'preact/hooks';
import { Icon } from '../lib';
import { t } from '../texts';

interface PageState { url: string; loading: boolean; back: boolean; forward: boolean; error: string }
interface BrowserBridge {
  listen(listener: (page: PageState) => void): () => void;
  command(name: 'open' | 'stop' | 'back' | 'forward' | 'reload' | 'bounds' | 'close', value?: string | Record<string, number>): void;
}
declare global { interface Window { studioBrowser?: BrowserBridge } }

// Native views sit above the renderer. Never leave one covering Studio's
// dialogs or drawer. Recompute after layout changes, including CSS transitions.
function trackStage(stage: HTMLElement, bridge: BrowserBridge) {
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
    const key = covered ? 'hidden' : [r.x, r.y, r.width, r.height, devicePixelRatio].join(',');
    if (key !== previous) {
      previous = key;
      bridge.command('bounds', covered ? undefined : { x: r.x, y: r.y, width: r.width, height: r.height });
    }
  };
  function schedule() {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(update);
  }
  const size = new ResizeObserver(schedule);
  size.observe(stage);
  const overlays = new MutationObserver(schedule);
  overlays.observe(document.body, { childList: true, attributes: true, subtree: true, attributeFilter: ['hidden', 'open', 'class', 'style'] });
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

export function AddressBrowser({ bridge }: { bridge: BrowserBridge }) {
  const [page, setPage] = useState<PageState>({ url: '', loading: false, back: false, forward: false, error: '' });
  const [draft, setDraft] = useState<string | null>(null);
  const [width, setWidth] = useState(0);
  const stage = useRef<HTMLDivElement>(null);
  const visible = !!page.url && !page.error;
  useLayoutEffect(() => {
    const unsubscribe = bridge.listen(setPage);
    return () => { unsubscribe(); bridge.command('close'); };
  }, [bridge]);
  useLayoutEffect(() => visible && stage.current ? trackStage(stage.current, bridge) : undefined, [visible, bridge]);
  const open = () => {
    const url = (draft ?? page.url).trim();
    if (!url) return;
    bridge.command('open', url);
    setDraft(null);
  };
  return <div class="bw bw-native">
    <form class="bw-bar" onSubmit={e => { e.preventDefault(); open(); }}>
      <div class="bw-nav">
        <button class="icon-btn" type="button" aria-label={t('browser.address.back')} disabled={!page.back} onClick={() => { setDraft(null); bridge.command('back'); }}><Icon name="arrow-left" size={15} /></button>
        <button class="icon-btn" type="button" aria-label={t('browser.address.forward')} disabled={!page.forward} onClick={() => { setDraft(null); bridge.command('forward'); }}><Icon name="arrow-right" size={15} /></button>
        <button class="icon-btn" type="button" aria-label={page.loading ? t('browser.browser_page.stop') : t('browser.browser_page.reload')} disabled={!page.url}
          onClick={() => bridge.command(page.loading ? 'stop' : 'reload')}><Icon name={page.loading ? 'square' : 'refresh-cw'} size={14} /></button>
      </div>
      <div class="bw-url">
        <input class="input mono" aria-label={t('browser.address.url')} placeholder={t('browser.address.example')} autoComplete="off" spellcheck={false}
          value={draft ?? page.url} onInput={e => setDraft(e.currentTarget.value)} onKeyDown={e => { if (e.key === 'Escape') setDraft(null); }} />
        <button class="btn sm" type="submit" disabled={!(draft ?? page.url).trim()}>{t('browser.address.go')}</button>
      </div>
      <div class="seg" role="group" aria-label={t('browser.browser_page.size')}>
        {([390, 820, 0] as const).map(n => <button key={n} type="button" aria-pressed={width === n} onClick={() => setWidth(n)}>
          {n === 390 ? t('browser.viewport.phone') : n ? t('browser.viewport.tablet') : t('browser.viewport.full')}
        </button>)}
      </div>
    </form>
    {visible ? <div class="bw-host" ref={stage} style={{ maxWidth: width || 'none' }} aria-busy={page.loading} />
      : <div class="bw-none">
        <Icon name={page.error ? 'triangle-alert' : 'monitor'} size={22} class="muted" />
        {page.error ? <strong role="alert">{page.error === 'invalid' || page.error === 'blocked' ? t('browser.address.invalid') : t('browser.address.failed')}</strong> : <strong>{t('browser.address.start')}</strong>}
        <span class="muted">{t('browser.address.note')}</span>
      </div>}
    <div class="bw-origin mono truncate" role="status">{page.loading ? t('browser.address.loading') : page.url && !page.error ? new URL(page.url).origin : ''}</div>
  </div>;
}
