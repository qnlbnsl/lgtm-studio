#!/usr/bin/env node
// List where each working link of a sample page starts in the shared drawing.
// The page is walked with the capture tool's own code, so names and numbers equal the drawn layers.
// Usage: node list-links.mjs --port 4354 --out <file> [--all]; then open /?at=0, /?at=3 and so on until the page says "done".
// Without --all it lists the first state of each screen and the import pages with step buttons. One request lists three pages.
import { createServer } from 'node:http';
import { readFile, writeFile } from 'node:fs/promises';
import { readFileSync } from 'node:fs';
import { resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
const here = name => fileURLToPath(new URL(name, import.meta.url));
const site = resolve(here('../site/'));
const read = name => JSON.parse(readFileSync(here(name + '.json'), 'utf8'));
const args = process.argv.slice(2), value = name => args[args.indexOf(name) + 1];
const port = Number(value('--port')), out = resolve(value('--out') ?? '');
if (!args.includes('--port') || !args.includes('--out') || !Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Use --port <1..65535> --out <file>');

// The rules of the sample pages are read from their source, so this list cannot drift from them.
const source = readFileSync(here('../host/links.ts'), 'utf8');
const literal = (from, to) => source.slice(source.indexOf(from) + from.length, source.indexOf(to, source.indexOf(from)));
const rules = new Function(
  'const sampleLinks = ' + literal('export const sampleLinks: Record<string, { page: string; open?: string }> = ', '\n};') + '\n};' +
  source.slice(source.indexOf('const welcomePages'), source.indexOf('export const sampleButtons')) +
  'const sampleButtons = ' + literal('export const sampleButtons: { pages: string[]; selector: string; page: string; route: string }[] = ', '\n];') + '\n];' +
  'return { sampleLinks, sampleButtons };')();

// Mark each drawn node with its element. Nothing else of the capture code changes.
let capture = readFileSync(here('../../../../tools/ui-capture/lib/capture.js'), 'utf8');
for (const [was, now] of [
  ["t: 'frame', name: nameOf(el), ...abs(r), children: kids", "el, t: 'frame', name: nameOf(el), ...abs(r), children: kids"],
  ["return [{ t: 'instance', name: inst.of,", "return [{ el, t: 'instance', name: inst.of,"],
]) {
  if (capture.split(was).length !== 2) throw new Error('The capture code changed: ' + was);
  capture = capture.replace(was, now);
}

const keys = new Map(read('project-keys').map(item => [item.page, item]));
const { sets } = read('project-shell');
const first = new Set([...read('project-keys').reduce((map, item) => map.has(item.screen) ? map : map.set(item.screen, item.page), new Map()).values()]);
const stepped = new Set(rules.sampleButtons.flatMap(rule => rule.pages));
const jobs = ['code', 'work', 'status', 'repo', 'actions', 'import', 'talk'].flatMap(list => read('project-' + list).map(entry => ({
  page: entry.page, route: keys.get(entry.page).route, wait: entry.wait,
  instances: (entry.sets ?? []).flatMap(name => sets[name]).filter(item => !(entry.without ?? []).includes(item.selector)).concat(entry.instances ?? []),
}))).filter(job => args.includes('--all') || first.has(job.page) || stepped.has(job.page));

// Apply the width of the capture before the page's own scripts run.
function prepare() {
  const native = window.matchMedia.bind(window);
  const at = query => query.replace(/\(\s*(min|max)-width\s*:\s*([\d.]+)px\s*\)/gi, (_, side, px) =>
    (side.toLowerCase() === 'min' ? 1280 >= +px : 1280 <= +px) ? '(min-width: 0px)' : '(max-width: 0px)');
  window.matchMedia = query => native(at(query));
  Object.defineProperty(window, 'innerWidth', { configurable: true, value: 1280 });
  Object.defineProperty(window, 'innerHeight', { configurable: true, value: 800 });
  document.documentElement.style.width = '1280px';
  window.__at = at;
}

async function list(job, rules) {
  const report = { page: job.page, links: [], instances: 0, problems: [] };
  try {
    document.body.style.width = '1280px';
    document.documentElement.style.height = document.body.style.height = '800px';
    const media = rows => { for (const rule of rows) { if (rule instanceof CSSMediaRule) rule.media.mediaText = window.__at(rule.media.mediaText); if (rule.cssRules) media(rule.cssRules); } };
    for (const sheet of document.styleSheets) media(sheet.cssRules);
    const plain = text => String(text ?? '').replace(/\s+/g, ' ').trim();
    const find = selector => {
      let serial = 0; const marks = [];
      const css = selector.replace(/:(has-text|text-is)\(("(?:\\.|[^"\\])*")\)/g, (_, mode, quoted) => {
        const wanted = plain(JSON.parse(quoted)), name = 'data-link-check-' + serial++;
        for (const el of document.querySelectorAll('*')) {
          const text = plain(el.textContent);
          if (mode === 'has-text' ? text.toLowerCase().includes(wanted.toLowerCase()) : text === wanted) { el.setAttribute(name, ''); marks.push([el, name]); }
        }
        return '[' + name + ']';
      });
      try { return [...document.querySelectorAll(css)]; } finally { for (const [el, name] of marks) el.removeAttribute(name); }
    };
    const until = performance.now() + 3000;
    while (!find(job.wait).some(el => el.getClientRects().length)) {
      if (performance.now() > until) { report.problems.push('wait'); break; }
      await new Promise(done => setTimeout(done, 25));
    }
    await document.fonts.ready;
    for (const item of job.instances) {
      const got = find(item.selector);
      if (!got.length) report.problems.push('no placement ' + item.selector);
      for (const el of got) window.uiCapture.markInstance(el, item.component, {}, {}, item.selector);
    }
    // Decide the destinations first, because the walk adds marks to the page.
    const targets = [];
    for (const el of document.querySelectorAll('a[href^="#"],button')) {
      if (!el.getClientRects().length) continue;
      let to;
      if (el.tagName === 'A') {
        const route = el.getAttribute('href').slice(1), hit = rules.sampleLinks[route];
        if (hit && route !== location.hash.slice(1) && hit.page !== job.page) to = hit.page;
      } else if (!el.disabled && el.getAttribute('aria-disabled') !== 'true') to = rules.sampleButtons.find(rule => rule.pages.includes(job.page) && el.matches(rule.selector))?.page;
      if (to) targets.push({ el, to, text: plain(el.innerText || el.getAttribute('aria-label')).slice(0, 40), side: !!el.closest('[class^="side"]') });
    }
    const root = window.uiCapture.node(document.body, { viewport: true });
    const layers = [], counts = new Map(), instances = [];
    (function visit(node, x, y) {
      const left = x + node.x, top = y + node.y;
      if (node.t === 'instance') { instances.push(node.el); return; }
      const number = (counts.get(node.name) ?? 0) + 1;
      counts.set(node.name, number);
      layers.push({ node, number, left, top });
      for (const child of node.children ?? []) visit(child, left, top);
    })(root, 0, 0);
    report.instances = instances.length;
    for (const { el, to, text, side } of targets) {
      const item = { text, to, ...(side && { side }) };
      const at = instances.indexOf(el);
      if (at >= 0) { report.links.push({ ...item, instance: at }); continue; }
      let hit = layers.find(layer => layer.node.el === el);
      if (!hit) {
        // A link without a box of its own is drawn as its parts. Take the first text or box inside it.
        const r = el.getBoundingClientRect(), inside = layer => layer.left >= r.left - 1 && layer.top >= r.top - 1 && layer.left + layer.node.w <= r.right + 1 && layer.top + layer.node.h <= r.bottom + 1;
        hit = layers.find(layer => layer.node.t === 'text' && inside(layer)) ?? layers.find(layer => layer.node.t === 'frame' && inside(layer)) ?? layers.find(layer => layer.node.t === 'svg' && inside(layer));
        item.part = true;
      }
      if (!hit) { report.problems.push((el.getBoundingClientRect().top >= 800 ? 'below the page: ' : 'no layer: ') + text + ' > ' + to); continue; }
      report.links.push({ ...item, layer: hit.node.name, ...(counts.get(hit.node.name) > 1 && { number: hit.number }) });
    }
  } catch (error) { report.problems.push(String(error.message)); }
  const data = JSON.stringify(report), id = job.at, size = 1500;
  for (let part = 0; part * size < data.length; part++)
    // The sample pages answer fetch themselves, so the report leaves as an image request.
    await new Promise(done => { const image = new Image(); image.onload = image.onerror = done; image.src = '/report?at=' + id + '&part=' + part + '&of=' + Math.ceil(data.length / size) + '&data=' + encodeURIComponent(data.slice(part * size, (part + 1) * size)); });
  if ((job.at + 1) % 3 && job.at + 1 < job.total) location.replace('/?at=' + (job.at + 1));
  else {
    document.body.textContent = job.at + 1 < job.total ? 'next ' + (job.at + 1) : 'done';
    document.body.dataset.stateReady = 'true';
  }
}

const parts = new Map(), reports = new Map();
const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json', '.woff2': 'font/woff2', '.svg': 'image/svg+xml', '.png': 'image/png' };
createServer(async (req, res) => {
  try {
    const url = new URL(req.url, 'http://preview.invalid'), query = url.searchParams;
    if (url.pathname === '/report') {
      const at = Number(query.get('at')), got = parts.get(at) ?? [];
      got[Number(query.get('part'))] = query.get('data');
      parts.set(at, got);
      if (got.filter(text => text !== undefined).length === Number(query.get('of'))) {
        parts.delete(at);
        reports.set(at, JSON.parse(got.join('')));
        await writeFile(out, JSON.stringify([...reports.entries()].sort(([a], [b]) => a - b).map(([, report]) => report), null, 1) + '\n');
      }
      res.writeHead(204).end();
      return;
    }
    let path = decodeURIComponent(url.pathname), job;
    if (path === '/') {
      const at = Number(query.get('at') ?? 0);
      if (!jobs[at]) throw new Error('at');
      job = { ...jobs[at], at, total: jobs.length };
      path = '/' + job.page + '.html';
    }
    const file = resolve(site, '.' + path);
    if (!file.startsWith(site + sep)) throw new Error('path');
    let body = await readFile(file);
    if (job) {
      const script = `(${prepare})();history.replaceState(null,'',${JSON.stringify(job.route)});${capture}\n` +
        // Claim readiness before the sample's document listener in pages.js.
        `addEventListener('DOMContentLoaded',()=>{document.body.dataset.stateReady='false'},{capture:true,once:true});` +
        `addEventListener('load',()=>(${list})(${JSON.stringify(job)},${JSON.stringify(rules)}));`;
      body = body.toString().replace(/<head[^>]*>/i, tag => tag + '<script>' + script.replaceAll('</', '<\\/') + '</script>');
    }
    res.writeHead(200, { 'Content-Type': types[file.slice(file.lastIndexOf('.'))] ?? 'application/octet-stream', 'Cache-Control': 'no-store' });
    res.end(body);
  } catch { res.writeHead(404).end('Not found'); }
}).listen(port, '127.0.0.1', () => console.log('Link list ready; open /?at=0 (' + jobs.length + ' pages)'));
