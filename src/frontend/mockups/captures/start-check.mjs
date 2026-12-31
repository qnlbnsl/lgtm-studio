#!/usr/bin/env node
// Serve the sample pages with a check of every placement in the start capture lists.
// Usage: node start-check.mjs --port <1..65535>
// Open /?check=<n>&count=<m>&first=1. It walks through m states from state n and writes the result to --check on the root.
// One result is [number, state, placements, milliseconds, ...faults]. Use a count of 4 to stay within the preview's time limit.
// Start it with --bounds to read where the placements lie in a page of 1280 x 800 px, the size of a drawing frame.
// The preview's window is larger, so the served styles then get 1280 x 800 px in place of the window size.
// One result is [number, state, placements, scroll position of the page, ...parts outside the frame, ...faults].
// One part is [number in the capture list, side, left, top, width, height]. The side is where the frame or a scrolling parent cuts it off.
// Add &bad=1 to test the check itself: it must report one missing, one nested and one wrong text.
// The sample pages stay as they are. Only the served copy gets the script.
import { createServer } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { resolve, extname, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
const site = resolve(fileURLToPath(new URL('../site/', import.meta.url)));
const read = name => JSON.parse(readFileSync(new URL(name + '.json', import.meta.url), 'utf8'));
const args = process.argv.slice(2);
const port = Number(args[args.indexOf('--port') + 1]);
if (args.indexOf('--port') < 0 || !Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Use --port <1..65535>');
const bounds = args.includes('--bounds');
// Fixed parts use the root as their window when the root has a transform.
const frame = '<style>html{width:1280px!important;height:800px!important;transform:translateZ(0)}</style>'
  + "<script>Object.defineProperty(window,'innerWidth',{value:1280});Object.defineProperty(window,'innerHeight',{value:800})</script>";
const resize = css => css.replace(/([0-9.]+)[dsl]?v([hw])\b/g, (_, n, side) => n * (side === 'h' ? 8 : 12.8) + 'px').replace(/\(width<=(1280|1400)px\)/g, '(width>0px)');
const load = () => {
  const keys = new Map(read('start-keys').map(k => [k.screen + '/' + k.state, k]));
  return ['entry', 'setup', 'base', 'settings', 'addons', 'home', 'machines', 'workflows'].flatMap(list =>
    read('start-' + list).flatMap(screen => screen.states.map(state => {
      const name = (screen.screen ?? screen.id) + '/' + state.name;
      const { page, route, start } = keys.get(name);
      return { name, page, route, start: start ?? route, clicks: state.clicks ?? [], focus: state.focus, instances: state.instances };
    })));
};
// This function runs in the page.
async function check(job, total) {
  const root = document.documentElement;
  const store = job.first ? [] : JSON.parse(sessionStorage.getItem('check') ?? '[]');
  const pause = ms => new Promise(done => setTimeout(done, ms));
  const visible = el => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0 && getComputedStyle(el).visibility === 'visible'; };
  const find = selector => [...document.querySelectorAll(selector)];
  // The capture tool uses the first match and waits until it is visible.
  const wait = async selector => {
    for (const end = performance.now() + 2500; ; await pause(25)) {
      const all = find(selector);
      if (all[0] && visible(all[0])) return all;
      if (performance.now() > end) return all[0] ? 'hidden' : 'missing';
    }
  };
  const text = el => [el.innerText, ...[el, ...el.querySelectorAll('input,textarea,select')].map(n => (n.value || n.placeholder || '') + ' ' + (n.selectedOptions?.[0]?.text ?? ''))]
    .join(' ').replace(/\s+/g, ' ').toLowerCase();
  // The capture is 1280 px wide.
  root.style.width = document.body.style.width = '1280px';
  const faults = [];
  if (job.bounds) {
    // The first text starts the load of its font. Another font moves the parts below it.
    for (const selector of job.instances.map(item => item.selector)) await wait(selector);
    await document.fonts.ready;
    await pause(100);
  }
  for (const selector of [...job.clicks, ...(job.focus ? [job.focus] : [])]) {
    const got = await wait(selector);
    if (typeof got === 'string') faults.push('WAIT ' + got + ' ' + selector);
    else if (got.length > 1) faults.push('WAIT ' + got.length + ' matches ' + selector);
    // The capture tool brings a part into view before it clicks it.
    if (job.bounds && typeof got !== 'string') got[0].scrollIntoViewIfNeeded();
  }
  if (job.focus) {
    const el = find(job.focus)[0];
    if (el && document.activeElement !== el) faults.push('FOCUS not on ' + job.focus);
  }
  const elements = [];
  for (const item of job.instances) {
    const got = await wait(item.selector);
    const name = item.component + '/' + item.state + ' ' + item.selector;
    if (typeof got === 'string') { faults.push(got + ' ' + name); continue; }
    if (got.length > 1) faults.push(got.length + ' matches ' + name);
    const other = elements.find(([el]) => el === got[0] || el.contains(got[0]) || got[0].contains(el));
    if (other) faults.push('nested ' + name + ' and ' + other[1]);
    elements.push([got[0], name]);
    for (const { property, value } of item.overrides ?? []) {
      if (!value) continue;
      const plain = words => words.replace(/\s+/g, ' ').trim().toLowerCase();
      // A component with one text shows exactly that text. One with several texts must contain each of them.
      const whole = item.overrides.length === 1 && got[0].tagName !== 'SELECT';
      const shows = () => whole ? [got[0].innerText, got[0].value, got[0].placeholder].some(words => plain(words || '') === plain(value)) : text(got[0]).includes(plain(value));
      if (shows()) continue;
      const early = text(got[0]).trim().slice(0, 40);
      await pause(500);
      faults.push((shows() ? 'late text, first "' + early + '" ' : 'text ') + property + '="' + value + '" page="' + text(got[0]).trim().slice(0, 60) + '" ' + name);
    }
  }
  if (job.bounds) {
    const outside = [];
    job.instances.forEach((item, index) => {
      const el = find(item.selector)[0];
      if (!el) return;
      const box = el.getBoundingClientRect();
      const side = area => box.top >= area.bottom ? 'below' : box.bottom <= area.top ? 'above' : box.left >= area.right ? 'right' : box.right <= area.left ? 'left' : '';
      let where = side({ top: 0, left: 0, right: 1280, bottom: 800 });
      for (let up = el.parentElement; up && up !== document.body && !where; up = up.parentElement) {
        if (/auto|scroll|hidden|clip/.test(getComputedStyle(up).overflow) && side(up.getBoundingClientRect())) where = 'cut ' + side(up.getBoundingClientRect());
      }
      const cut = box.bottom > 800 || box.right > 1280 || box.top < 0 || box.left < 0;
      if (where || cut) outside.push([index, where || 'part inside', ...[box.left, box.top, box.width, box.height].map(Math.round)]);
    });
    store.push([job.index, job.name, job.instances.length, Math.round(scrollY), ...outside, ...faults]);
    if (job.left > 1 && job.index + 1 < total) {
      sessionStorage.setItem('check', JSON.stringify(store));
      location.replace('/?check=' + (job.index + 1) + '&count=' + (job.left - 1));
      return;
    }
    sessionStorage.removeItem('check');
    root.style.setProperty('--check', JSON.stringify(store).replace(/[{};]/g, '_'));
    document.body.replaceChildren('Checked');
    document.body.dataset.stateReady = 'true';
    return;
  }
  // The capture tool refuses a page whose component has other parts than its master, for example one more icon.
  for (const item of job.instances) {
    const el = find(item.selector)[0];
    const kind = item.component.replace('shared-', ''), state = item.state.replace(/-(field|dusk)$/, '');
    if (!el || !visible(el) || !['button', 'segmented', 'badge', 'count', 'tag', 'state-word', 'empty', 'field', 'input', 'kbd', 'tabs', 'bell', 'icon-button', 'checkbox'].includes(kind)) continue;
    const inner = [...el.querySelectorAll('*')].filter(n => !n.closest('svg') && n.tagName !== 'OPTION' && visible(n));
    const own = n => [...n.childNodes].some(c => c.nodeType === 3 && c.nodeValue.trim());
    const entry = n => n.matches('input,select,textarea') && n.type !== 'checkbox';
    const icons = [...el.querySelectorAll('svg')].filter(visible).length;
    const words = [el, ...inner].filter(n => own(n) || entry(n)).length;
    const blank = inner.filter(n => !n.children.length && !own(n) && !n.matches('input,select,textarea')).length;
    const wants = { icons: ['bell', 'icon-button'].includes(kind) || /(^|-)icon/.test(state) && kind !== 'segmented' ? 1 : 0, words: item.overrides?.length ?? 0, blank: 0 };
    const has = { icons, words, blank };
    for (const part of Object.keys(wants)) if (has[part] !== wants[part]) faults.push('parts ' + part + ' ' + has[part] + ' not ' + wants[part] + ' ' + item.component + '/' + item.state + ' ' + item.selector);
    if (kind === 'button') {
      const style = [...['primary', 'ghost', 'danger', 'warn', 'lg', 'sm', 'icon', 'block'].filter(c => el.classList.contains(c)), ...(el.disabled ? ['disabled'] : []), ...(el.getAttribute('aria-disabled') === 'true' ? ['aria-disabled'] : []), ...(el.getAttribute('aria-pressed') === 'true' ? ['pressed'] : [])].sort().join('-');
      const master = (state === 'aria-disabled' ? [state] : state.split('-').filter(c => c !== 'default')).sort().join('-');
      if (style !== master) faults.push('parts style "' + style + '" not "' + master + '" ' + item.component + '/' + item.state + ' ' + item.selector);
    }
  }
  // The capture tool refuses a page that ends at another address than the recorded route.
  const end = location.pathname + location.search + location.hash;
  if (end !== job.route) faults.push('route ' + end + ' not ' + job.route);
  store.push([job.index, job.name, job.instances.length, Math.round(performance.now()), ...faults]);
  if (job.left > 1 && job.index + 1 < total) {
    sessionStorage.setItem('check', JSON.stringify(store));
    location.replace('/?check=' + (job.index + 1) + '&count=' + (job.left - 1));
    return;
  }
  sessionStorage.removeItem('check');
  root.style.setProperty('--check', JSON.stringify(store).replace(/[{};]/g, '_'));
  // The report repeats the text of the page. The result is enough.
  document.body.replaceChildren('Checked');
  document.body.dataset.stateReady = 'true';
}
const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png' };
createServer(async (req, res) => {
  try {
    const url = new URL(req.url, 'http://preview.invalid');
    let path = decodeURIComponent(url.pathname), job;
    const index = url.searchParams.get('check');
    if (path === '/' && index !== null) {
      const states = load();
      if (url.searchParams.has('bad')) Object.assign(states[Number(index)], { instances: [...states[Number(index)].instances, { component: 'x', state: 'missing', selector: '.no-such-part' }, { component: 'x', state: 'text', selector: '.side-foot', overrides: [{ property: 'value', value: 'Wrong text' }] }] });
      job = { ...states[Number(index)], index: Number(index), left: Number(url.searchParams.get('count') ?? 1), total: states.length, first: url.searchParams.has('first'), bounds };
      path = '/' + job.page + '.html';
    }
    const file = resolve(site, '.' + path);
    if (!file.startsWith(site + sep) || !(await stat(file)).isFile()) { res.writeHead(404).end(); return; }
    res.writeHead(200, { 'Content-Type': types[extname(file)] ?? 'application/octet-stream', 'Cache-Control': 'no-store' });
    let body = await readFile(file);
    if (job) {
      const target = new URL(job.start, 'http://preview.invalid');
      // The page reads its state from the address, so set it before the page's own scripts run.
      const start = `history.replaceState(null,'',${JSON.stringify(target.pathname + target.search + target.hash)});`
        // Claim readiness before the sample's document listener in pages.js.
        + `addEventListener('DOMContentLoaded',()=>{document.body.dataset.stateReady='false'},{capture:true,once:true});`
        + `addEventListener('DOMContentLoaded',()=>(${check})(${JSON.stringify(job)},${job.total}));`;
      body = body.toString().replace(/<head[^>]*>/i, tag => tag + (bounds ? frame : '') + '<script>' + start.replaceAll('</', '<\\/') + '</script>');
    }
    if (bounds && /\.(css|html)$/.test(file)) body = resize(body.toString());
    res.end(body);
  } catch { res.writeHead(404).end(); }
}).listen(port, '127.0.0.1', () => console.log('Check listening on loopback port ' + port));
