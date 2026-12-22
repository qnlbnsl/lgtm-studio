// Capture run: reads the page scripts, captures components first and screens from instances second, writes out/ui-capture.fig.
import { createRequire } from 'node:module';
import { readFileSync, writeFileSync, copyFileSync, mkdirSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { boxesOf } from './lib/regions.mjs';
import { fileURLToPath } from 'node:url';
import * as op from './lib/opcli.mjs';
import { signIn } from './lib/live.mjs';
import { toJsx, componentSetJsx } from '../../deploy/openpencil-tools/jsx.mjs';
import { expectedTexts } from './lib/textcheck.mjs';
import { calibrateTexts } from './lib/calibrate.mjs';
const require = createRequire(import.meta.url);
const { chromium } = require('../../node_modules/@playwright/test');
const here = dirname(fileURLToPath(import.meta.url));
const out = resolve(here, process.env.UIC_OUT || 'out');
const BASE = process.env.UIC_BASE || 'https://127.0.0.1:4192/';
const names = {};
const t0 = Date.now();
const slug = (s) => s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');

// What a page script may call.
const comps = [], scrs = [];
const lib = {
  component: (name, o) => comps.push({ name, ...o }),
  screen: (name, o) => scrs.push({ name, ...o }),
  // Every button and text field on a screen is an instance of the component of that name.
  standardInstances: [
    { selector: 'button.btn', of: 'Button', variant: (el) => ({ Kind: el.classList.contains('primary') ? 'Primary' : 'Default', Size: el.classList.contains('lg') ? 'Large' : 'Default', State: el.disabled ? 'Disabled' : 'Enabled' }), text: (el) => ({ Label: el.textContent.trim() }) },
    { selector: 'input.input', of: 'TextField', variant: (el) => ({ Size: el.classList.contains('lg') ? 'Large' : 'Default', State: el.classList.contains('lg') ? 'Focused' : (!el.value && el.placeholder ? 'Placeholder' : 'Enabled'), Font: el.classList.contains('mono') ? 'Mono' : 'Sans' }), text: (el) => ({ Value: el.value || el.placeholder || '' }) },
  ],
};
for (const f of process.argv.slice(2)) { const m = await import(resolve(here, f)); m.components(lib); }
for (const f of process.argv.slice(2)) { const m = await import(resolve(here, f)); m.screens(lib); }

const browser = await chromium.launch();
const ctx = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1280, height: 800 }, deviceScaleFactor: 1 });
const page = await ctx.newPage();
await page.clock.install({ time: new Date(process.env.UIC_NOW || '2026-12-01T09:00:00Z') });
if (process.env.UIC_PASSWORD) await signIn(page, BASE);
else { await page.goto(BASE); await page.waitForTimeout(1500); if (!process.env.UIC_NO_SAMPLE) { await page.getByText('Use sample data').click(); await page.waitForTimeout(800); } }
await page.addScriptTag({ content: readFileSync(join(here, 'lib/capture.js'), 'utf8') });
await page.evaluate(() => window.uiCapture.freeze());
// A route is a hash, or a function that drives the page (a read-only click on a link) to the screen.
const go = async (route) => { if (typeof route === 'function') await route(page); else await page.evaluate((r) => { location.hash = r; }, route); await page.waitForTimeout(900); if (!(await page.evaluate(() => !!window.uiCapture))) { await page.addScriptTag({ content: readFileSync(join(here, "lib/capture.js"), "utf8") }); await page.evaluate(() => window.uiCapture.freeze()); } await page.mouse.move(0, 0); };
mkdirSync(join(out, 'browser'), { recursive: true });

// 1. Components.
const tracking = [];
const sets = new Map();
for (const c of comps) {
  await go(c.route);
  const loc = page.locator(c.selector).nth(c.nth || 0);
  // States are forced before the shot and the capture, as a user would cause them.
  if (c.force === 'hover') await loc.hover({ force: true, timeout: 5000 }); else if (c.force === 'focus') await loc.focus();
  const id = `component/${slug(c.name)}/${slug(Object.values(c.variant).join('-'))}`;
  const shot = `browser/c-${slug(c.name)}-${slug(Object.values(c.variant).join('-'))}.png`;
  await loc.screenshot({ path: join(out, shot) });
  const handle = await loc.elementHandle();
  const comp = await page.evaluate(([el, name, variant, texts]) => window.uiCapture.component(el, name, variant, texts), [handle, c.name, c.variant, c.texts || {}]);
  if (!sets.has(c.name)) sets.set(c.name, []);
  sets.get(c.name).push({ ...comp, id, shot });
  tracking.push({ id, kind: 'component', name: c.name, variant: c.variant, source: { route: String(c.route).slice(0, 60), selector: c.selector }, status: 'not drawn', nodes: comp.nodes, browser: shot, boxes: boxesOf(comp.spec), texts: expectedTexts(comp.spec) });
}
let jsx = '', y = 0;
const fixups = [];
for (const [name, vs] of sets) {
  // A component property has one default for the whole set; each variant's own text is set on its layer afterwards.
  const textsOf = (v) => { const a = []; (function f(n) { if (n.t === 'text') a.push(n); (n.children || []).forEach(f); })(v.spec); return a.filter((t) => t.prop); };
  vs.sort((a, b) => textsOf(b).length - textsOf(a).length); // the variant with most text layers defines the set's text properties
  const first = textsOf(vs[0]);
  for (const v of vs) v.props = Object.fromEntries(textsOf(v).map((t) => [t.prop, t.text]));
  for (const v of vs) textsOf(v).forEach((t, i) => {
    if (t.text !== first[i].text) fixups.push({ set: name, variant: Object.entries(v.variant).map(([k, x]) => `${k}=${x}`).join(', '), index: i, text: t.text });
    t.text = first[i].text;
  });
  jsx += componentSetJsx(name, vs, 0, y) + '\n';
  y += Math.max(...vs.map((v) => v.spec.h)) + 60;
}
const doc = 'ui-capture.fig';
copyFileSync(join(out, 'seed.fig'), join(out, doc));
const seedTree = op.tool('get_page_tree', {}, doc);
const tCapComp = Date.now();
// Clear the seed content, then draw components in a page-level wrapper-less render.
op.tool('eval', { code: 'for (const n of [...figma.currentPage.children]) n.remove(); return figma.currentPage.children.length;' }, doc, { write: true });
const r1 = op.render(doc, jsx);
// Each variant is checked through an instance that overrides the text, because a component property has one default for the whole set.
let cj = '', cy = y + 40;
for (const [name, vs] of sets) for (const v of vs) {
  const ov = Object.entries(v.props).map(([k, t]) => `${k}={${JSON.stringify(t)}}`).join(' ');
  const vp = Object.entries(v.variant).map(([k, x]) => `${k}=${JSON.stringify(x)}`).join(' ');
  cj += `<Instance of=${JSON.stringify(name)} name=${JSON.stringify('check ' + v.id)} ${vp} ${ov} x={0} y={${cy}} w={${v.spec.w}} h={${v.spec.h}} />\n`;
  cy += v.spec.h + 40;
  tracking.find((t) => t.id === v.id).checkName = 'check ' + v.id;
}
op.render(doc, cj);
for (const t of tracking) if (t.checkName) console.log('calibrate', t.id, JSON.stringify(calibrateTexts(doc, t.checkName, t.texts, false)));
writeFileSync(join(out, 'render-components.jsx'), jsx);

// 2. Screens, from instances.
const screenSpecs = [];
const links = [];
let sx = 600;
for (const s of scrs) {
  await go(s.route);
  let link = null;
  if (s.via) {
    // Follow the link the way a user does (a read-only click) and record its source element and destination.
    const el = page.locator(s.via.selector, { hasText: new RegExp('^\\s*' + s.via.text + '\\b') }).first();
    link = { from: s.via.from, element: `${s.via.selector} "${s.via.text}"`, href: await el.getAttribute('href'), to: s.name };
    await el.click(); await page.waitForTimeout(1200);
    link.landed = await page.evaluate(() => location.hash);
    links.push(link);
  }
  await page.evaluate(() => window.uiCapture.clearInstances());
  for (const inst of s.instances) {
    await page.evaluate(([sel, of, vfn, tfn]) => {
      const v = eval('(' + vfn + ')'), t = eval('(' + tfn + ')');
      document.querySelectorAll(sel).forEach((el) => { const r = el.getBoundingClientRect(); if (r.width && r.height) window.uiCapture.markInstance(el, of, v(el), t(el)); });
    }, [inst.selector, inst.of, inst.variant.toString(), inst.text.toString()]);
  }
  for (const [sel, nm] of Object.entries(s.names || {})) await page.evaluate(([a, b]) => document.querySelectorAll(a).forEach((e) => e.setAttribute('data-name', b)), [sel, nm]);
  const id = `screen/${slug(s.name)}`;
  const shot = `browser/s-${slug(s.name)}.png`;
  await page.evaluate(() => window.scrollTo(0, 0));
  await page.screenshot({ path: join(out, shot), fullPage: true });
  const spec = await page.evaluate((name) => window.uiCapture.node(document.body, { viewport: true, name }), s.name);
  // Gradient backgrounds: raster the element alone.
  const rasters = [];
  const walkR = (n) => { if (n.raster) rasters.push(n); (n.children || []).forEach(walkR); };
  walkR(spec);
  for (const n of rasters) {
    await page.evaluate((u) => { document.querySelectorAll('[data-uic="' + u + '"] > *').forEach((e) => { e.dataset.uicV = e.style.visibility; e.style.visibility = 'hidden'; }); const h = document.querySelector('[data-uic="' + u + '"]'); h.dataset.uicC = h.style.color; if (!h.hasAttribute('data-uic-icon')) h.style.color = 'transparent'; }, n.raster);
    const file = `browser/r-${slug(id)}-${n.raster}.png`;
    await page.locator(`[data-uic="${n.raster}"]`).screenshot({ path: join(out, file) });
    await page.evaluate((u) => { document.querySelectorAll('[data-uic="' + u + '"] > *').forEach((e) => { e.style.visibility = e.dataset.uicV; }); const h = document.querySelector('[data-uic="' + u + '"]'); h.style.color = h.dataset.uicC; }, n.raster);
    n.rasterFile = file; n.name = n.name + " " + slug(id) + "-" + n.raster;
  }
  screenSpecs.push({ id, spec, boxes: boxesOf(spec), rasters, shot, route: 'x', name: s.name, x: sx });
  sx += 1280 + 80;
}
await page.evaluate(() => 0);
let sj = '';
const strip = (n) => { delete n.prop; (n.children || []).forEach(strip); };
screenSpecs.forEach((s) => strip(s.spec));
for (const s of screenSpecs) {
  s.spec.x = s.x; s.spec.y = 0;
  sj += toJsx({ ...s.spec, absolute: true, name: s.name }, false).replace(/x=\{\d+(\.\d+)?\} y=\{\d+(\.\d+)?\}/, `x={${s.x}} y={0}`) + '\n';
}
writeFileSync(join(out, 'render-screens.jsx'), sj);
const r2 = op.render(doc, sj);
// Raster fills.
for (const s of screenSpecs) for (const n of s.rasters) {
  const b64 = readFileSync(join(out, n.rasterFile)).toString('base64');
  const code = `const B=${JSON.stringify(b64)};const f=figma.currentPage.findOne(n=>n.name===${JSON.stringify(n.name)});if(!f)return 'missing';const img=figma.createImage(Uint8Array.from(atob(B),c=>c.charCodeAt(0)));f.fills=[{type:'IMAGE',scaleMode:'FILL',imageHash:img.hash}];return 'ok';`;
  console.log('raster', n.name, op.tool('eval', { code }, doc, { write: true }));
}
for (const s of screenSpecs) console.log('calibrate', s.name, JSON.stringify(calibrateTexts(doc, s.name, expectedTexts(s.spec))));
await browser.close();

// 3. Map names to node ids and write the tracking file.
const tree = op.tool('get_page_tree', {}, doc);
writeFileSync(join(out, 'page-tree.json'), JSON.stringify(tree));
for (const s of screenSpecs) tracking.push({ id: s.id, kind: 'screen', name: s.name, source: { route: String(s.route).slice(0, 60), selector: 'body' }, status: 'not drawn', nodes: lib_count(s.spec), instances: lib_inst(s.spec), browser: s.shot, boxes: s.boxes, texts: expectedTexts(s.spec) });
function lib_inst(n) { return (n.t === 'instance' ? 1 : 0) + (n.children || []).reduce((a, c) => a + lib_inst(c), 0); }
function lib_count(n) { return 1 + (n.children || []).reduce((a, c) => a + lib_count(c), 0); }
const t1 = Date.now();
const ids = Object.fromEntries(tracking.map((t) => [t.id, t]));
writeFileSync(join(out, 'tracking.json'), JSON.stringify({ doc, captureMs: t1 - t0, links, items: tracking }, null, 2));
console.log('capture+draw ms', t1 - t0, 'items', tracking.length);
