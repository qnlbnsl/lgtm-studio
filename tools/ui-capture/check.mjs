// Check run: renders each component variant and screen with export_image, compares with the browser screenshot, updates tracking.json.
import { readFileSync, writeFileSync, mkdirSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import * as op from './lib/opcli.mjs';
import { decode, encode } from './lib/png.mjs';
import { compareAll, clusterRegions, evidenceHash, entryImage, regionOffset, discrepancyKey, NAMES } from './lib/compare-all.mjs';
import { existsSync } from 'node:fs';
import { loadLedger, saveLedger, settle, propagate, rowId, reuseKey, visualStatus, countBy, isDecided } from './lib/ledger.mjs';
import { actualTexts, compareTexts } from './lib/textcheck.mjs';
const out = resolve(dirname(fileURLToPath(import.meta.url)), process.env.UIC_OUT || 'out');
const t0 = Date.now();
const tr = JSON.parse(readFileSync(join(out, 'tracking.json'), 'utf8'));
const tree = op.tool('get_page_tree', {}, tr.doc);
const all = []; (function f(n) { all.push(n); (n.children || []).forEach(f); })({ children: tree.children });
const variantName = (v) => Object.entries(v).map(([k, x]) => `${k}=${x}`).join(', ');
mkdirSync(join(out, 'op'), { recursive: true }); mkdirSync(join(out, 'diff'), { recursive: true });
const fixlogFile = join(out, 'fixlog.json');
const ledgerPrevious = loadLedger(out);
const ledgerRows = [];
mkdirSync(join(out, 'ledger'), { recursive: true });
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
    // Every flagged region (all four comparators, or a disagreement) becomes a ledger row that a reviewer decides. Nothing is passed by count.
    for (const r of clusters) {
      r.key = discrepancyKey(r); r.evidence = evidenceHash(ia, ib, r);
      const id = rowId(it.id, r), dir = join(out, 'ledger', id);
      mkdirSync(dir, { recursive: true });
      const pic = entryImage(ia, ib, res.tolerant.diff, r);
      writeFileSync(join(dir, 'entry.png'), pic.png); writeFileSync(join(dir, 'browser.png'), pic.crops.browser); writeFileSync(join(dir, 'design.png'), pic.crops.design); writeFileSync(join(dir, 'diff.png'), pic.crops.diff);
      const row = { id, item: it.id, element: r.element, key: r.key, x: r.x, y: r.y, w: r.w, h: r.h, scores: r.scores, flags: r.flags, allFour: r.flags.length === NAMES.length, offset: regionOffset(ia, ib, r),
        evidence: r.evidence, reuseKey: reuseKey(r), crops: { entry: `ledger/${id}/entry.png`, browser: `ledger/${id}/browser.png`, design: `ledger/${id}/design.png`, diff: `ledger/${id}/diff.png` }, scale: pic.scale, verdict: null, reason: null, decidedBy: null };
      r.rowId = id; ledgerRows.push(row);
    }
    const cmp = Object.fromEntries(NAMES.map((n) => [n, { count: res[n].count, ratio: +res[n].ratio.toFixed(5), regions: res[n].regions.length }]));
    it.comparators = cmp;
    Object.assign(it, { tolerantItemPass: res.tolerantItemPass, diffRatio: +res.tolerant.ratio.toFixed(5), inkRatio: +res.tolerant.inkRatio.toFixed(4), worstTile: +res.tolerant.worstTile.toFixed(3), shift: res.tolerant.shift, sizes: [A.w, A.h, B.w, B.h], opImage: file, diffImage: dfile });
    const log = fixlog[it.id] || { rounds: [] };
    const metrics = (log.metrics = log.metrics || []); metrics.push(it.diffRatio); (log.regions = log.regions || []).push(clusters.length); fixlog[it.id] = log;
    it.rounds = log.rounds; it.firstRatio = metrics[0]; it.runs = metrics.length;
    // Structural checks stay apart from the visual ones: the item has a saved node, a screen has as many instances as the capture marked,
    // and every captured text node has a matching text node in the design file.
    const sub = []; (function f(n) { sub.push(n); (n.children || []).forEach(f); })(node);
    it.structural = { saved: true, ...(it.kind === 'screen' ? { instancesExpected: it.instances, instancesFound: sub.filter((n) => n.type === 'INSTANCE').length } : {}) };
    it.structural.instancesOk = it.kind !== 'screen' || it.structural.instancesExpected === it.structural.instancesFound;
    if (it.texts) { it.structural.text = compareTexts(it.texts, actualTexts(tr.doc, node.id)); }
    it.structural.ok = it.structural.saved && it.structural.instancesOk && (!it.structural.text || it.structural.text.ok);
  } catch (e) { it.status = 'failed'; it.error = String(e.message).slice(0, 200); }
}
// Decisions of earlier runs carry over where the pixels are the same; repeated instances point at the decision they reuse.
settle(ledgerRows, ledgerPrevious); propagate(ledgerRows);
for (const it of tr.items) {
  if (it.error) { console.log(it.id.padEnd(36), 'failed', it.error); continue; }
  const rows = ledgerRows.filter((r) => r.item === it.id), log = fixlog[it.id];
  const vis = visualStatus(rows, log.rounds.length);
  it.status = it.structural.ok ? vis : (vis === 'pass' ? 'structure fails' : vis);
  it.ledger = { rows: rows.length, byVerdict: countBy(rows, (r) => r.verdict || 'undecided'), reused: rows.filter((r) => r.reuses).length, allFour: rows.filter((r) => r.allFour).length };
  if (it.status === 'not passed' || it.status === 'structure fails') log.rounds.push({ run: log.metrics.length, defects: rows.filter((r) => r.verdict === 'defect').length, structural: it.structural.ok });
  const c = it.comparators || {}, st = (k) => (c[k] ? `${c[k].regions}r` : '-');
  console.log(it.id.padEnd(34), it.status.padEnd(15), 'regions tol', st('tolerant'), 'pm', st('pixelmatch'), 'ssim', st('ssim'), 'local', st('local'), '| rows', rows.length, 'all4', it.ledger.allFour, 'reused', it.ledger.reused, JSON.stringify(it.ledger.byVerdict), '| struct', it.structural.ok, 'text fails', it.structural.text ? it.structural.text.failures.length : '-');
}
saveLedger(out, { checkedAt: new Date().toISOString(), rows: ledgerRows });
tr.checkMs = Date.now() - t0;
writeFileSync(join(out, 'tracking.json'), JSON.stringify(tr, null, 2));
writeFileSync(fixlogFile, JSON.stringify(fixlog, null, 2));
const primary = ledgerRows.filter((r) => !r.reuses);
console.log('ledger rows', ledgerRows.length, 'own rows', primary.length, 'undecided own rows', primary.filter((r) => !isDecided(r)).length, 'by verdict', JSON.stringify(countBy(ledgerRows, (r) => r.verdict || 'undecided')), 'structural ok', tr.items.every((i) => i.structural && i.structural.ok), 'check ms', tr.checkMs);
