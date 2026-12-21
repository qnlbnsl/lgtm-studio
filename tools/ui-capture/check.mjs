// Check run: renders each component variant and screen with export_image, compares with the browser screenshot, updates tracking.json.
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as op from './lib/opcli.mjs';
import { decode, encode, compareTolerant } from './lib/png.mjs';
import { compareLocal } from './lib/compare-local.mjs';
import { groupPatches, labelRegion } from './lib/regions.mjs';
import { existsSync } from 'node:fs';
const out = resolve(dirname(fileURLToPath(import.meta.url)), process.env.UIC_OUT || 'out');
const t0 = Date.now();
const tr = JSON.parse(readFileSync(join(out, 'tracking.json'), 'utf8'));
const tree = op.tool('get_page_tree', {}, tr.doc);
const all = []; (function f(n) { all.push(n); (n.children || []).forEach(f); })({ children: tree.children });
const variantName = (v) => Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', ');
mkdirSync(join(out, 'op'), { recursive: true }); mkdirSync(join(out, 'diff'), { recursive: true });
const LIMIT = { component: 0.01, screen: 0.005 }; // the owner's rule: clearly different share, at most 1 percent of a component and 0.5 percent of a screen
const fixlogFile = join(out, 'fixlog.json');
const fixlog = existsSync(fixlogFile) ? JSON.parse(readFileSync(fixlogFile, 'utf8')) : {};
for (const it of tr.items) {
  try {
    let node;
    if (it.kind === 'component') {
      const set = all.find((n) => n.type === 'COMPONENT_SET' && n.name === it.name);
      node = all.find((n) => n.name === it.checkName);
    } else node = all.find((n) => n.type === 'FRAME' && n.name === it.name && (n.w === 1280));
    it.nodeId = node.id;
    const png = op.exportPng(tr.doc, node.id, 1);
    const file = `op/${it.id.replace(/\//g, '-')}.png`;
    writeFileSync(join(out, file), png);
    const A = decode(readFileSync(join(out, it.browser)));
    let B = decode(png);
    // A shadow or focus ring makes the export larger than the element: crop it back to the element's box, centred.
    if (it.kind === 'component' && (B.w > A.w || B.h > A.h)) {
      const dx = Math.floor((B.w - A.w) / 2), dy = Math.floor((B.h - A.h) / 2), data = Buffer.alloc(A.w * A.h * 4);
      for (let y = 0; y < A.h; y++) B.data.copy(data, y * A.w * 4, ((y + dy) * B.w + dx) * 4, ((y + dy) * B.w + dx + A.w) * 4);
      B = { w: A.w, h: A.h, data }; it.cropped = true;
    }
    // The browser crops a fractionally placed element to whole pixels; compare only the area both images cover.
    const cropTo = (I, w, h) => { if (I.w === w && I.h === h) return I; const d = Buffer.alloc(w * h * 4); for (let y = 0; y < h; y++) I.data.copy(d, y * w * 4, y * I.w * 4, (y * I.w + w) * 4); return { w, h, data: d }; };
    const mw = Math.min(A.w, B.w), mh = Math.min(A.h, B.h);
    const res = compareTolerant(cropTo(A, mw, mh), cropTo(B, mw, mh), { align: it.kind === 'component' });
    // Diagnostic second comparison: both images are already cropped to the common box and captured without focus (unless the variant forces it).
    // Its flags are grouped into regions and named after the captured element; they never change the status.
    const ia = cropTo(A, mw, mh), ib = cropTo(B, mw, mh), patches = [];
    const matte = [ia.data[0], ia.data[1], ia.data[2]];
    const loc = compareLocal(ia, ib, { matte, onRegion: (r) => patches.push(r) });
    it.local = { patches: patches.length, regions: groupPatches(patches).map((r) => ({ ...r, element: labelRegion(r, it.boxes || []) })) };
    const dfile = `diff/${it.id.replace(/\//g, '-')}.png`;
    writeFileSync(join(out, dfile), encode(res.diff));
    Object.assign(it, { diffRatio: +res.ratio.toFixed(5), inkRatio: +res.inkRatio.toFixed(4), worstTile: +res.worstTile.toFixed(3), shift: res.shift, sizes: res.size, opImage: file, diffImage: dfile });
    // The fix log is written by hand between runs: { "<id>": { rounds: [{ found, fixed }], override: "reason" } }.
    const log = fixlog[it.id] || { rounds: [] };
    const metrics = (log.metrics = log.metrics || []); metrics.push(it.diffRatio); (log.localRegions = log.localRegions || []).push(it.local.regions.length); fixlog[it.id] = log;
    it.rounds = log.rounds; it.firstRatio = metrics[0]; it.runs = metrics.length;
    it.status = res.ratio <= LIMIT[it.kind] ? 'pass' : (log.rounds.length >= 3 && log.override ? 'override' : (log.rounds.length >= 3 ? 'fail' : 'not passed'));
    if (log.override) it.override = log.override;
  } catch (e) { it.status = 'failed'; it.error = String(e.message).slice(0, 200); }
  console.log(it.id.padEnd(40), it.status.padEnd(10), 'clear', it.diffRatio, 'ink', it.inkRatio, 'tile', it.worstTile, 'shift', JSON.stringify(it.shift), 'sizes', JSON.stringify(it.sizes), 'local', it.local.regions.length, 'nodes', it.nodes, it.error || '');
}
tr.checkMs = Date.now() - t0;
writeFileSync(join(out, 'tracking.json'), JSON.stringify(tr, null, 2));
writeFileSync(fixlogFile, JSON.stringify(fixlog, null, 2));
console.log('check ms', tr.checkMs);
