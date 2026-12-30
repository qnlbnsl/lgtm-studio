import { website } from '../../host/runtime';
export async function control(selector: string) {
  for (let i = 0; i < 200; i++) {
    const el = document.querySelector<HTMLElement>(selector);
    if (el && !el.matches(':disabled')) return el;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Missing sample control: ' + selector);
}
export async function clickText(text: string) {
  for (let i = 0; i < 200; i++) {
    const el = [...document.querySelectorAll<HTMLButtonElement>('button')].find(b => b.textContent?.trim() === text);
    if (el && !el.disabled) { el.click(); return; }
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('Missing sample button: ' + text);
}
// Use the desktop app's address normalization with no protected local endpoints in the sample.
export function sampleAddress(raw: unknown) {
  if (typeof raw !== 'string' || !raw.trim() || raw.length > 8192 || /[\u0000-\u001f\\]/.test(raw)) return null;
  let text = raw.trim();
  if (!/^https?:\/\//i.test(text)) {
    if (/^[a-z][\w+.-]*:/i.test(text) && !/^[\w.-]+:\d+(?:[/?#]|$)/.test(text)) return null;
    text = (/^(?:localhost|\d+(?:\.\d+){3}|\[::1\]|[\w.-]+(?=:\d+))(?:[:/?#]|$)/i.test(text) ? 'http://' : 'https://') + text;
  }
  try {
    const url = new URL(text);
    return url.username || url.password ? null : url.href;
  } catch { return null; }
}
// Desktop BrowserBridge stand-in. The native page surface intentionally stays empty.
export function desktopStandIn(state: string) {
  let listener = (_: any) => {};
  let sequence = 1;
  const initial = state !== 'design-browser';
  const page: any = { active: 1, tabs: [{ id: 1, title: initial ? 'Orchard sample' : 'New tab' }], url: initial ? 'https://orchard.invalid/collection' : '', loading: state === 'design-browser-page-loading', back: initial, forward: false, error: state === 'design-browser-invalid' ? 'invalid' : state === 'design-browser-failed' ? 'failed' : '', sharing: state === 'design-browser-shared', inspecting: false, picking: false, notice: '' };
  const blank = () => ({ url: '', error: '', back: false, forward: false, loading: false, sharing: false, notice: '', inspecting: false, picking: false });
  const saved = new Map<number, any>();
  const emit = () => { saved.set(page.active, { ...page }); listener({ ...page, tabs: [...page.tabs] }); };
  window.studioBrowser = {
    listen(fn) { listener = fn; return () => { listener = () => {}; }; },
    command(name, value) {
      document.documentElement.dataset.bridgeCommand = name;
      if (name === 'bounds') { document.documentElement.dataset.sampleBounds = JSON.stringify(value ?? null); return; }
      if (name === 'close') return;
      if (name === 'new') { saved.set(page.active, { ...page }); page.active = ++sequence; page.tabs.push({ id: sequence, title: 'New tab' }); Object.assign(page, blank()); }
      if (name === 'select') { const tabs = page.tabs; Object.assign(page, saved.get(Number(value)) ?? {}, { active: Number(value), tabs }); }
      if (name === 'remove') {
        const id = Number(value);
        const index = page.tabs.findIndex((t: any) => t.id === id);
        if (index < 0) return;
        page.tabs = page.tabs.filter((t: any) => t.id !== id);
        saved.delete(id);
        if (!page.tabs.length) {
          saved.clear();
          Object.assign(page, blank(), { active: ++sequence, tabs: [{ id: sequence, title: 'New tab' }] });
        } else if (page.active === id) {
          const tabs = page.tabs;
          const active = tabs[Math.min(index, tabs.length - 1)].id;
          Object.assign(page, saved.get(active) ?? blank(), { tabs, active });
        }
      }
      if (name === 'inspect') page.inspecting = !page.inspecting;
      if (name === 'pick') page.picking = !page.picking;
      if (name === 'unshare') page.sharing = false;
      if (name === 'stop') page.loading = false;
      if (name === 'reload') { page.loading = false; page.error = ''; }
      if (name === 'back') { page.url = 'https://orchard.invalid/'; page.back = false; page.forward = true; }
      if (name === 'forward') { page.url = 'https://orchard.invalid/collection'; page.back = true; page.forward = false; }
      if (name === 'open') {
        const url = sampleAddress(value);
        if (url) { page.url = url; page.error = ''; page.back = true; page.loading = false; } else { page.error = 'invalid'; }
      }
      emit();
    },
  };
}
export async function mount(state: string) {
  const { designProduct } = await import('../../records/design-product');
  document.documentElement.dataset.state = state;
  await website(designProduct(state));
}
