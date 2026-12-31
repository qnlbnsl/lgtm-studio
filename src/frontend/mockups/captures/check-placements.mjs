#!/usr/bin/env node
// Serve unmodified local samples with a placement check injected into the response.
// Apply width media rules for 1280 px and publish each batch in --check.
import { createServer } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
const site = resolve(fileURLToPath(new URL('../site/', import.meta.url)));
const read = name => JSON.parse(readFileSync(new URL(name + '.json', import.meta.url), 'utf8'));
const args = process.argv.slice(2);
const port = Number(args[args.indexOf('--port') + 1]);
if (args.length !== 2 || args[0] !== '--port' || !Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Use --port <1..65535>');
function load() {
  const keys = new Map(read('project-keys').map(item => [item.page, item]));
  const { sets } = read('project-shell');
  const seen = new Set();
  return ['code', 'work', 'status', 'repo', 'actions', 'import', 'talk'].flatMap(list => read('project-' + list).map(entry => {
    if ('clicks' in entry || 'focus' in entry) throw new Error(`${entry.page}: clicks or focus are unsupported`);
    const key = keys.get(entry.page);
    if (!key?.key || !key.route) throw new Error(`${entry.page}: missing page key or route in project-keys.json`);
    if (seen.has(entry.page)) throw new Error(`${entry.page}: repeated page`);
    seen.add(entry.page);
    if (!entry.wait) throw new Error(`${entry.page}: missing wait selector`);
    const instances = (entry.sets ?? []).flatMap(name => {
      if (!sets[name]) throw new Error(`${entry.page}: unknown set ${name}`);
      return sets[name];
    }).filter(item => !(entry.without ?? []).includes(item.selector)).concat(entry.instances ?? []);
    return { page: entry.page, route: key.route, wait: entry.wait, instances };
  }));
}
// Fail before listening, including for unsupported actions and absent page keys.
load();
// Runs before the sample's own scripts. Other media features keep native answers.
function prepareWidth() {
  const nativeMatch = window.matchMedia.bind(window);
  const compare = (left, op, right) => ({ '<': left < right, '<=': left <= right, '>': left > right, '>=': left >= right, '=': left === right })[op];
  const evaluate = query => query.replace(/\([^()]*\bwidth\b[^()]*\)/gi, condition => {
    let match = condition.match(/^\(\s*(min|max)-width\s*:\s*([\d.]+)px\s*\)$/i), yes;
    if (match) yes = match[1].toLowerCase() === 'min' ? 1280 >= Number(match[2]) : 1280 <= Number(match[2]);
    else {
      match = condition.match(/^\(\s*width\s*(<=|>=|<|>|=)\s*([\d.]+)px\s*\)$/i);
      if (!match) throw new Error('Unknown width condition: ' + condition);
      yes = compare(1280, match[1], Number(match[2]));
    }
    return yes ? '(min-width: 0px)' : '(max-width: 0px)';
  });
  const errors = [];
  window.matchMedia = query => {
    try { return nativeMatch(evaluate(query)); }
    catch (error) { errors.push(error.message); return nativeMatch(query); }
  };
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1280 });
  window.__placementWidth = { evaluate, errors };
  document.documentElement.style.width = '1280px';
}
// Runs in the top document after the stylesheets have loaded.
async function check(job, total) {
  const pause = ms => new Promise(done => setTimeout(done, ms));
  const plain = value => String(value ?? '').replace(/\s+/g, ' ').trim();
  const visible = el => {
    const r = el.getBoundingClientRect(), s = getComputedStyle(el);
    return r.width > 0 && r.height > 0 && s.visibility === 'visible' && el.checkVisibility({ checkOpacity: true, checkVisibilityCSS: true });
  };
  // Text must retain a readable rectangle after clipping by its ancestors.
  const readable = el => {
    if (!visible(el)) return false;
    let rect = el.getBoundingClientRect();
    let left = rect.left, right = rect.right, top = rect.top, bottom = rect.bottom;
    for (let node = el; node; node = node.parentElement) {
      const style = getComputedStyle(node), box = node.getBoundingClientRect();
      if (style.clipPath === 'inset(50%)') return false;
      if (['hidden', 'clip'].includes(style.overflowX)) { left = Math.max(left, box.left); right = Math.min(right, box.right); }
      if (['hidden', 'clip'].includes(style.overflowY)) { top = Math.max(top, box.top); bottom = Math.min(bottom, box.bottom); }
    }
    const size = parseFloat(getComputedStyle(el).fontSize);
    return right - left >= size / 2 && bottom - top >= size / 2;
  };
  // Replace browser-unsupported text predicates, including ones inside :has().
  const find = selector => {
    let serial = 0;
    const marks = [];
    try {
      const css = selector.replace(/:(has-text|text-is)\(("(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*')\)/g, (_, mode, quoted) => {
        const wanted = plain(quoted[0] === '"' ? JSON.parse(quoted) : quoted.slice(1, -1).replace(/\\'/g, "'"));
        const attr = 'data-placement-check-' + serial++;
        for (const el of document.querySelectorAll('*')) {
          const text = plain(el.textContent);
          if (mode === 'has-text' ? text.toLowerCase().includes(wanted.toLowerCase()) : text === wanted) {
            el.setAttribute(attr, ''); marks.push([el, attr]);
          }
        }
        return '[' + attr + ']';
      });
      return [...document.querySelectorAll(css)];
    } finally { for (const [el, attr] of marks) el.removeAttribute(attr); }
  };
  const faults = [];
  const fault = (item, field, expected, found) => faults.push({ component: item.component, selector: item.selector, field, expected, found });
  document.body.style.width = '1280px';
  let changedRules = 0;
  const width = window.__placementWidth;
  const walk = rules => {
    for (const rule of rules) {
      if (rule instanceof CSSMediaRule) {
        const before = rule.media.mediaText;
        const after = width.evaluate(before);
        if (before !== after) { rule.media.mediaText = after; changedRules++; }
      }
      if (rule.cssRules) walk(rule.cssRules);
    }
  };
  for (const sheet of document.styleSheets) {
    try { walk(sheet.cssRules); }
    catch (error) { fault({ component: 'page', selector: 'stylesheet' }, 'width rules', 'evaluable rules', error.message); }
  }
  for (const error of width.errors) fault({ component: 'page', selector: 'matchMedia' }, 'width rules', 'evaluable condition', error);
  const media = matchMedia('(max-width: 1280px)').matches;
  if (innerWidth !== 1280 || !media) fault({ component: 'page', selector: ':root' }, 'width rules', '1280px and media=true', `${innerWidth}px and media=${media}`);
  try {
    const until = performance.now() + 3000;
    while (!find(job.wait).some(visible)) {
      if (performance.now() >= until) { fault({ component: 'wait', selector: job.wait }, 'wait', 'visible within 3000ms', 'timeout'); break; }
      await pause(25);
    }
  } catch (error) { fault({ component: 'wait', selector: job.wait }, 'wait', 'evaluable selector', error.message); }
  // Product master font sizes. Token values: tokens.css:63.
  const fonts = {
    'shared-tabs': 13, // base.css:8,472, inherited --text-md.
    'shared-button': 13, // base.css:61; sm is 12 at base.css:74.
    'shared-icon-button': 'no text', // base.css:81, icon only.
    'shared-status-dot': 'no text', // base.css:126, shape only.
    'shared-count': 11, // base.css:147.
    'shared-badge': 11, // base.css:139.
    'shared-tag': 11, // base.css:150.
    'shared-input': 13, // base.css:15,90, inherited --text-md.
    'shared-empty': 13, // base.css:8,208, inherited --text-md.
  };
  const items = [...job.instances];
  if (job.bad) {
    items.push({ component: 'shared-button', state: 'default-field', selector: '#placement-check-missing', overrides: [] });
    const item = items.find(item => item.overrides?.length && find(item.selector).length);
    if (item) {
      const el = find(item.selector)[0];
      el.style.setProperty('font-size', '99px', 'important');
      items[items.indexOf(item)] = { ...item, overrides: [{ ...item.overrides[0], value: 'Injected wrong text' }, ...item.overrides.slice(1)] };
    } else fault({ component: 'self-check', selector: ':root' }, 'injection', 'a text placement', 'none');
  }
  const elements = [];
  for (const item of items) {
    try {
      const got = find(item.selector);
      if (!got.length) { fault(item, 'missing', 'one visible match', 0); continue; }
      if (got.length !== 1) fault(item, 'repeated', 1, got.length);
      for (const el of got) {
        if (!visible(el)) fault(item, 'hidden', 'visible', 'hidden');
        for (const [other, placement] of elements) if (el === other || el.contains(other) || other.contains(el)) fault(item, 'nested', 'separate placement', placement.selector);
        elements.push([el, item]);
        const entry = n => n.matches('input,textarea,select') && n.type !== 'checkbox';
        const own = n => [...n.childNodes].some(c => c.nodeType === 3 && plain(c.nodeValue));
        const state = item.state.replace(/-(field|dusk)$/, '');
        let font = fonts[item.component];
        if (item.component === 'shared-button' && state.split('-').includes('sm')) font = 12;
        if (font === undefined) fault(item, 'font-size', 'master in font table', 'missing table entry');
        else if (font !== 'no text') {
          const targets = [el, ...el.querySelectorAll('*')].filter(n => !n.closest('svg') && readable(n) && (own(n) || entry(n)));
          for (const n of targets) if (getComputedStyle(n).fontSize !== (item.component === 'shared-tabs' && n.matches('.count') ? 11 : font) + 'px') fault(item, 'font-size', (item.component === 'shared-tabs' && n.matches('.count') ? 11 : font) + 'px', getComputedStyle(n).fontSize + (n === el ? '' : ' on ' + n.tagName.toLowerCase()));
        }
        const inner = [...el.querySelectorAll('*')].filter(n => !n.closest('svg') && n.tagName !== 'OPTION' && visible(n));
        const words = [el, ...inner].filter(n => readable(n) && (own(n) || entry(n)));
        if (item.component === 'shared-input') {
          const expected = state.includes('placeholder') ? 'placeholder' : 'value';
          const found = el.value ? 'value' : 'placeholder';
          if (expected !== found) fault(item, 'input state', expected, found);
        }
        const actual = entry(el) ? (el.value || el.placeholder || '') : el.innerText;
        const overrides = item.overrides ?? [];
        for (const { property, value } of overrides) {
          const texts = entry(el) ? [el.value || el.placeholder] : overrides.length === 1 ? [actual] : words.map(n => n.innerText);
          if (!texts.some(text => plain(text) === plain(value))) fault(item, 'text ' + property, value, plain(actual));
        }
        const icons = [...el.querySelectorAll('svg')].filter(visible).length;
        const wantsIcons = item.component === 'shared-icon-button' || /(^|-)icon($|-)/.test(state) ? 1 : 0;
        const wantsWords = ['shared-icon-button', 'shared-status-dot'].includes(item.component) ? 0 : overrides.length || 1;
        if (icons !== wantsIcons) fault(item, 'icons', wantsIcons, icons);
        if (words.length !== wantsWords) fault(item, 'text parts', wantsWords, words.length);
        const blank = inner.filter(n => !n.children.length && !own(n) && !entry(n)).length;
        if (blank) fault(item, 'blank parts', 0, blank);
        if (item.component === 'shared-button') {
          const style = [...['primary', 'ghost', 'danger', 'warn', 'lg', 'sm', 'icon', 'block'].filter(c => el.classList.contains(c)), ...(el.disabled ? ['disabled'] : []), ...(el.getAttribute('aria-disabled') === 'true' ? ['aria-disabled'] : []), ...(el.getAttribute('aria-pressed') === 'true' ? ['pressed'] : [])].sort().join('-');
          const expected = (state === 'aria-disabled' ? [state] : state.split('-').filter(c => c !== 'default')).sort().join('-');
          if (style !== expected) fault(item, 'button style', expected || 'default', style || 'default');
        }
      }
    } catch (error) { fault(item, 'selector/check', 'evaluable placement', error.message); }
  }
  const proof = {};
  if (document.querySelector('.tabrow.ic-nav')) {
    proof.importNavFont = getComputedStyle(document.querySelector('.tabrow.ic-nav')).fontSize;
    if (proof.importNavFont !== '12px') fault({ component: 'width proof', selector: '.tabrow.ic-nav' }, 'font-size', '12px', proof.importNavFont);
  }
  if (job.page === 'project-board') {
    const word = document.querySelector('.tab.short > span:not(.count)');
    const style = word && getComputedStyle(word);
    proof.shortWord = style ? { width: style.width, height: style.height, clipPath: style.clipPath, overflow: style.overflow } : 'missing';
    if (!style || style.width !== '1px' || style.height !== '1px' || style.clipPath !== 'inset(50%)' || style.overflow !== 'hidden') fault({ component: 'width proof', selector: '.tab.short > span:not(.count)' }, 'short word', 'clipped 1px word', proof.shortWord);
  }
  const store = job.first ? [] : JSON.parse(sessionStorage.getItem('placement-check') ?? '[]');
  store.push({ index: job.index, page: job.page, placements: job.instances.length, width: innerWidth, media, changedRules, ...proof, result: faults.length ? faults : 'no fault' });
  const began = Number(sessionStorage.getItem('placement-began'));
  if (job.left > 1 && job.index + 1 < total && performance.timeOrigin + performance.now() - began < 7000) {
    sessionStorage.setItem('placement-check', JSON.stringify(store));
    location.replace('/?check=' + (job.index + 1) + '&count=' + (job.left - 1) + '&continue=1' + (job.bad ? '&bad=1' : ''));
    return;
  }
  const report = { total, next: job.index + 1, results: store };
  sessionStorage.removeItem('placement-check');
  document.documentElement.style.setProperty('--check', JSON.stringify(report));
  document.body.textContent = JSON.stringify(report, null, 2);
  document.body.dataset.stateReady = 'true';
}
const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png' };
createServer(async (req, res) => {
  try {
    const url = new URL(req.url, 'http://preview.invalid');
    let path = decodeURIComponent(url.pathname), job;
    const jobs = load();
    if (path === '/') {
      const index = Number(url.searchParams.get('check') ?? 0);
      const count = Number(url.searchParams.get('count') ?? 4);
      if (!Number.isInteger(index) || !jobs[index] || !Number.isInteger(count) || count < 1 || count > 4) throw new Error('Use a valid check index and count from 1 to 4');
      job = { ...jobs[index], index, left: count, first: !url.searchParams.has('continue'), bad: url.searchParams.has('bad') };
      path = '/' + job.page + '.html';
    }
    const file = resolve(site, '.' + path);
    if (!file.startsWith(site + sep) || !(await stat(file)).isFile()) { res.writeHead(404).end(); return; }
    let body = await readFile(file);
    if (job) {
      const script = `(${prepareWidth})();history.replaceState(null,'',${JSON.stringify(job.route)});` +
        (job.first ? `sessionStorage.setItem('placement-began',String(performance.timeOrigin+performance.now()));` : '') +
        // Claim readiness before the sample's document listener in pages.js.
        `addEventListener('DOMContentLoaded',()=>{document.body.dataset.stateReady='false'},{capture:true,once:true});` +
        `addEventListener('DOMContentLoaded',()=>(${check})(${JSON.stringify(job)},${jobs.length}));`;
      body = body.toString().replace(/<head[^>]*>/i, tag => tag + '<script>' + script.replaceAll('</', '<\\/') + '</script>');
    }
    res.writeHead(200, { 'Content-Type': types[file.slice(file.lastIndexOf('.'))] ?? 'application/octet-stream', 'Cache-Control': 'no-store' });
    res.end(body);
  } catch (error) {
    const missing = error.code === 'ENOENT' || error.code === 'ENOTDIR';
    res.writeHead(missing ? 404 : 400, { 'Content-Type': 'text/plain' }).end(missing ? 'Not found' : 'Placement check request failed');
  }
}).listen(port, '127.0.0.1', () => console.log('Placement check ready; open /?check=0&count=4 (162 pages expected)'));
