// Check run: renders each component variant and screen with export_image, compares with the browser screenshot, updates tracking.json.
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as op from './lib/opcli.mjs';
import { decode, encode } from './lib/png.mjs';
import { compareAll, clusterRegions, evidenceHash, reviewImage, discrepancyKey, NAMES } from './lib/compare-all.mjs';
import { existsSync } from 'node:fs';
const out = resolve(dirname(fileURLToPath(import.meta.url)), process.env.UIC_OUT || 'out');
const t0 = Date.now();
const tr = JSON.parse(readFileSync(join(out, 'tracking.json'), 'utf8'));
const tree = op.tool('get_page_tree', {}, tr.doc);
const all = []; (function f(n) { all.push(n); (n.children || []).forEach(f); })({ children: tree.children });
const variantName = (v) => Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', ');
mkdirSync(join(out, 'op'), { recursive: true }); mkdirSync(join(out, 'diff'), { recursive: true });
const fixlogFile = join(out, 'fixlog.json');
const decisionsFile = join(out, 'decisions.json');
const decisions = existsSync(decisionsFile) ? JSON.parse(readFileSync(decisionsFile, 'utf8')) : {};
const reviewMap = new Map();
mkdirSync(join(out, 'review'), { recursive: true });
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
    const ia = cropTo(A, mw, mh), ib = cropTo(B, mw, mh);
    // Four comparators on the same normalised pair (cropped to the common box, captured without focus unless the variant is Focused).
    const res = compareAll(ia, ib, { kind: it.kind, align: it.kind === 'component', matte: [ia.data[0], ia.data[1], ia.data[2]] });
    const clusters = clusterRegions(res, it.boxes || []);
    const dfile = `diff/${it.id.replace(/\//g, '-')}.png`;
    writeFileSync(join(out, dfile), encode(res.tolerant.diff));
    // Each region is judged alone, never by vote: all comparators pass (no region), all flag (fix rule), or they disagree (review entry).
    for (const r of clusters) {
      r.key = discrepancyKey(r); r.evidence = evidenceHash(ia, ib, r);
      if (r.flags.length === NAMES.length) r.state = 'fix';
      else {
        const d = decisions[r.key];
        r.state = !d ? 'pending' : d.evidence !== r.evidence && !d.reuse ? 'pending' : d.decision === 'false-positive' ? 'false-positive' : d.decision === 'defect' ? 'defect' : 'pending';
        if (d && d.evidence !== r.evidence && !d.reuse) r.changedEvidence = true;
        if (r.state === 'pending') { const e = (reviewMap.get(r.key) || { key: r.key, element: r.element, flags: r.flags, scores: r.scores, instances: [], evidence: r.evidence }); e.instances.push({ item: it.id, x: r.x, y: r.y, w: r.w, h: r.h });
          if (e.instances.length === 1) { const f = `review/${reviewMap.size + 1}.png`; e.image = f; e.location = { item: it.id, x: r.x, y: r.y, w: r.w, h: r.h }; writeFileSync(join(out, f), reviewImage(ia, ib, res.tolerant.diff, r)); }
          reviewMap.set(r.key, e); }
      }
    }
    const cmp = Object.fromEntries(NAMES.map((n) => [n, { count: res[n].count, ratio: +res[n].ratio.toFixed(5), regions: res[n].regions.length }]));
    it.comparators = cmp; it.regions = clusters.map(({ x, y, w, h, scores, flags, element, key, state, evidence }) => ({ x, y, w, h, scores, flags, element, key, state, evidence }));
    Object.assign(it, { tolerantItemPass: res.tolerantItemPass, diffRatio: +res.tolerant.ratio.toFixed(5), inkRatio: +res.tolerant.inkRatio.toFixed(4), worstTile: +res.tolerant.worstTile.toFixed(3), shift: res.tolerant.shift, sizes: [A.w, A.h, B.w, B.h], opImage: file, diffImage: dfile });
    const log = fixlog[it.id] || { rounds: [] };
    const metrics = (log.metrics = log.metrics || []); metrics.push(it.diffRatio); (log.regions = log.regions || []).push(clusters.length); fixlog[it.id] = log;
    it.rounds = log.rounds; it.firstRatio = metrics[0]; it.runs = metrics.length;
    const bad = clusters.filter((r) => r.state === 'fix' || r.state === 'defect').length, pend = clusters.filter((r) => r.state === 'pending').length;
    it.status = bad ? (log.rounds.length >= 3 && log.override ? 'override' : (log.rounds.length >= 3 ? 'fail' : 'not passed')) : pend ? 'review pending' : 'pass';
    if (log.override) it.override = log.override;
    // Structural checks stay apart from the visual ones: the item has a saved node, and a screen has as many instances as the capture marked.
    const sub = []; (function f(n) { sub.push(n); (n.children || []).forEach(f); })(node);
    it.structural = { saved: true, ...(it.kind === 'screen' ? { instancesExpected: it.instances, instancesFound: sub.filter((n) => n.type === 'INSTANCE').length } : {}) };
    it.structural.ok = it.structural.saved && (it.kind !== 'screen' || it.structural.instancesExpected === it.structural.instancesFound);
  } catch (e) { it.status = 'failed'; it.error = String(e.message).slice(0, 200); }
  const c = it.comparators || {}, st = (k) => (c[k] ? `${c[k].regions}r/${c[k].count}` : '-');
  console.log(it.id.padEnd(36), it.status.padEnd(14), 'tol', it.diffRatio, 'tile', it.worstTile, 'ink', it.inkRatio, '| regions tol', st('tolerant'), 'pm', st('pixelmatch'), 'ssim', st('ssim'), 'local', st('local'), '| clusters', (it.regions || []).length, 'all4', (it.regions || []).filter((r) => r.state === 'fix').length, 'pending', (it.regions || []).filter((r) => r.state === 'pending').length, '| struct', it.structural && it.structural.ok, it.error || '');
}
tr.checkMs = Date.now() - t0;
writeFileSync(join(out, 'tracking.json'), JSON.stringify(tr, null, 2));
writeFileSync(fixlogFile, JSON.stringify(fixlog, null, 2));
writeFileSync(join(out, 'review.json'), JSON.stringify([...reviewMap.values()], null, 2));
console.log('review entries pending', reviewMap.size, 'structural ok', tr.items.every((i) => i.structural && i.structural.ok), 'check ms', tr.checkMs);
