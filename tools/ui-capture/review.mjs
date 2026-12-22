// One-shot reviewers for the region ledger.
// Every undecided ledger row goes in a batch of about ten, with two planted canaries (one real-looking defect, one harmless change) made from the
// captured screenshots. A fresh `claude -p` process, with the Read tool only and the batch folder as its working folder, answers each entry with
// one verdict. Haiku decides; Sonnet is asked the same batches independently, decides what Haiku is unsure about or what a failed canary discards.
// Usage: UIC_OUT=out-live/rN node review.mjs [--batch 10] [--models claude-haiku-5-5,claude-sonnet-5-5] [--parallel 4] [--reference path/to/decisions.json]
//        UIC_OUT=out-live/rN node review.mjs --stats [--reference path/to/decisions.json]
import { readFileSync, writeFileSync, mkdirSync, existsSync, appendFileSync, rmSync, copyFileSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { spawn } from 'node:child_process';
import { decode, encode } from './lib/png.mjs';
import { compareAll, clusterRegions, entryImage, regionOffset, NAMES } from './lib/compare-all.mjs';
import { loadLedger, saveLedger, propagate, VERDICTS, isDecided, countBy } from './lib/ledger.mjs';

const out = resolve(dirname(fileURLToPath(import.meta.url)), process.env.UIC_OUT || 'out');
const arg = (n, d) => { const i = process.argv.indexOf('--' + n); return i < 0 ? d : (process.argv[i + 1] && !process.argv[i + 1].startsWith('--') ? process.argv[i + 1] : true); };
const HAIKU = 'claude-haiku-5-5', SONNET = 'claude-sonnet-5-5';
const models = String(arg('models', `${HAIKU},${SONNET}`)).split(',');
const BATCH = +arg('batch', 10), PAR = +arg('parallel', 4);
const root = join(out, 'review');
mkdirSync(join(root, 'batches'), { recursive: true });
const runsFile = join(root, 'runs.jsonl');

const SCHEMA = { type: 'object', additionalProperties: false, required: ['answers'], properties: { answers: { type: 'array', items: { type: 'object', additionalProperties: false, required: ['entry', 'verdict', 'reason'], properties: { entry: { type: 'integer' }, verdict: { type: 'string', enum: VERDICTS }, reason: { type: 'string' } } } } } };
const PROMPT = (n, lines) => `You review regions where a design file differs from a screenshot of the website it was copied from. This folder holds ${n} entries, the images e1.png to e${n}.png. Read every image with the Read tool.
Each image has three panels side by side, separated by blue lines: left is the browser (the reference), middle is the design, right is the difference map, where red marks pixels that differ. The region to judge is outlined in magenta. The images are enlarged.
Answer each entry with exactly one verdict:
- defect: the design is missing something the browser shows, shows something else, has other text, colour or size, or is displaced by about 2 px or more.
- rounding: the same content, only a sub-pixel position or size differs.
- font_rendering: the same glyphs in the same place, only the rasterisation (anti-aliasing) differs.
- live_data: the content is a clock, a list, random or changing data.
- unsure: you cannot tell.
Give one sentence of reason for each entry. Comparator report:
${lines.join('\n')}`;

// ---- random numbers and images --------------------------------------------------------------
const rng = (seed) => () => { seed |= 0; seed = (seed + 0x6D2B79F5) | 0; let t = Math.imul(seed ^ (seed >>> 15), 1 | seed); t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t; return ((t ^ (t >>> 14)) >>> 0) / 4294967296; };
const cropImg = (I, x, y, w, h) => { const d = Buffer.alloc(w * h * 4, 255); for (let j = 0; j < h; j++) for (let i = 0; i < w; i++) { const sx = x + i, sy = y + j; if (sx >= 0 && sy >= 0 && sx < I.w && sy < I.h) I.data.copy(d, (j * w + i) * 4, (sy * I.w + sx) * 4, (sy * I.w + sx) * 4 + 4); } return { w, h, data: d }; };
const copyImg = (I) => ({ w: I.w, h: I.h, data: Buffer.from(I.data) });
const lum = (I, x, y) => { const o = (y * I.w + x) * 4; return (I.data[o] + I.data[o + 1] + I.data[o + 2]) / 3; };
const mode = (I, r) => { const m = new Map(); for (let y = r.y; y < r.y + r.h; y++) for (let x = r.x; x < r.x + r.w; x++) { const o = (y * I.w + x) * 4, k = (I.data[o] << 16) | (I.data[o + 1] << 8) | I.data[o + 2]; m.set(k, (m.get(k) || 0) + 1); } let b = 0, bn = -1; for (const [k, n] of m) if (n > bn) { b = k; bn = n; } return [(b >> 16) & 255, (b >> 8) & 255, b & 255]; };
const fillBox = (I, r, c) => { for (let y = r.y; y < r.y + r.h; y++) for (let x = r.x; x < r.x + r.w; x++) { const o = (y * I.w + x) * 4; I.data[o] = c[0]; I.data[o + 1] = c[1]; I.data[o + 2] = c[2]; I.data[o + 3] = 255; } };
const variance = (I, r) => { let s = 0, s2 = 0, n = 0; for (let y = r.y; y < r.y + r.h; y++) for (let x = r.x; x < r.x + r.w; x++) { const l = lum(I, x, y); s += l; s2 += l * l; n++; } return s2 / n - (s / n) ** 2; };

/** A planted change on a copy of the browser crop. `kind`: erase, shift, fill (defects) or aa (harmless). */
function plant(A, win, kind, rand) {
  const B = copyImg(A), bg = mode(A, win);
  if (kind === 'erase') { const k = { x: win.x + Math.floor(win.w * 0.2), y: win.y + Math.floor(win.h * 0.15), w: Math.ceil(win.w * 0.6), h: Math.ceil(win.h * 0.7) }; fillBox(B, k, bg); }
  else if (kind === 'shift') { fillBox(B, win, bg); const dx = 3; for (let y = win.y; y < win.y + win.h; y++) for (let x = win.x + dx; x < win.x + win.w; x++) A.data.copy(B.data, (y * B.w + x) * 4, (y * A.w + x - dx) * 4, (y * A.w + x - dx) * 4 + 4); }
  else if (kind === 'fill') { const to = [Math.min(255, bg[0] + 70), Math.max(0, bg[1] - 40), Math.max(0, bg[2] - 60)]; for (let y = win.y; y < win.y + win.h; y++) for (let x = win.x; x < win.x + win.w; x++) { const o = (y * B.w + x) * 4; if (Math.abs(B.data[o] - bg[0]) + Math.abs(B.data[o + 1] - bg[1]) + Math.abs(B.data[o + 2] - bg[2]) < 24) { B.data[o] = to[0]; B.data[o + 1] = to[1]; B.data[o + 2] = to[2]; } } }
  else { // aa: edge pixels change by 12 to 30 levels, nothing moves
    let n = 0;
    for (let y = win.y + 1; y < win.y + win.h - 1; y++) for (let x = win.x + 1; x < win.x + win.w - 1; x++) {
      const g = Math.abs(lum(A, x, y) - lum(A, x + 1, y)) + Math.abs(lum(A, x, y) - lum(A, x, y + 1));
      if (g > 40) { const d = (rand() < 0.5 ? -1 : 1) * Math.round(12 + rand() * 18), o = (y * B.w + x) * 4; for (let c = 0; c < 3; c++) B.data[o + c] = Math.max(0, Math.min(255, B.data[o + c] + d)); n++; }
    }
    if (!n) { const o = ((win.y + 1) * B.w + win.x + 1) * 4; B.data[o] = Math.min(255, B.data[o] + 20); }
  }
  return B;
}

/** One canary entry: a window of a real screenshot with a planted change. Returns its image, comparator report and the expected answers. */
function makeCanary(rows, items, rand, kind) {
  for (let tries = 0; tries < 50; tries++) {
    const row = rows[Math.floor(rand() * rows.length)], it = items.get(row.item);
    if (!it || it.kind !== 'screen') continue;
    const shot = decode(readFileSync(join(out, it.browser)));
    const cands = []; // windows inside the row's box (or around it when the box is small), 56 x 30 at most
    const ww = Math.min(Math.max(row.w, 24), 56), wh = Math.min(Math.max(row.h, 16), 30);
    for (let y = row.y; y + wh <= Math.min(shot.h, row.y + Math.max(row.h, wh)); y += 6) for (let x = row.x; x + ww <= Math.min(shot.w, row.x + Math.max(row.w, ww)); x += 6) cands.push({ x, y, w: ww, h: wh });
    if (!cands.length) continue;
    cands.sort((a, b) => variance(shot, b) - variance(shot, a));
    const w0 = cands[0]; if (variance(shot, w0) < 200) continue;
    // Work in a crop with 12 px around the window so the comparators see context.
    const pad = 12, cx = Math.max(0, w0.x - pad), cy = Math.max(0, w0.y - pad), cw = Math.min(shot.w - cx, w0.w + 2 * pad), ch = Math.min(shot.h - cy, w0.h + 2 * pad);
    const A = cropImg(shot, cx, cy, cw, ch), win = { x: w0.x - cx, y: w0.y - cy, w: w0.w, h: w0.h };
    const B = plant(A, win, kind, rand);
    const res = compareAll(A, B, { kind: 'screen', matte: [A.data[0], A.data[1], A.data[2]] });
    let cl = clusterRegions(res, []).filter((c) => c.x < win.x + win.w + 6 && c.x + c.w > win.x - 6 && c.y < win.y + win.h + 6 && c.y + c.h > win.y - 6);
    if (kind !== 'aa' && !cl.length) continue;
    const r = cl[0] || { ...win, scores: Object.fromEntries(NAMES.map((n) => [n, 0])), flags: [] };
    const pic = entryImage(A, B, res.tolerant.diff, r);
    return { png: pic.png, scale: pic.scale, element: row.element, flags: r.flags, scores: r.scores, offset: regionOffset(A, B, r), kind, expect: kind === 'aa' ? ['font_rendering', 'rounding'] : ['defect'] };
  }
  throw new Error('no canary window found for ' + kind);
}

const reportLine = (k, e) => `Entry ${k} (e${k}.png, enlarged ${e.scale}x): element ${e.element}. Flagged by ${e.flags.length ? e.flags.join(', ') : 'none'}. Scores (share of the box flagged) ${NAMES.map((n) => `${n} ${e.scores[n]}`).join(', ')}. Best alignment of the design: ${e.offset.dx} px right, ${e.offset.dy} px down of the browser; mean difference ${e.offset.meanDiffAtZero} before and ${e.offset.meanDiffAtBest} after.`;

// ---- running one reviewer -------------------------------------------------------------------
function runClaude(model, dir, prompt) {
  return new Promise((res) => {
    const t0 = Date.now();
    const p = spawn('claude', ['-p', '--model', model, '--output-format', 'json', '--json-schema', JSON.stringify(SCHEMA), '--tools', 'Read', '--allowedTools', 'Read', '--permission-mode', 'dontAsk',
      '--no-session-persistence', '--disable-slash-commands', '--strict-mcp-config', prompt], { cwd: dir, env: { ...process.env, CLAUDE_CODE_DISABLE_CLAUDE_MDS: '1' }, stdio: ['ignore', 'pipe', 'pipe'] });
    let so = '', se = ''; p.stdout.on('data', (d) => (so += d)); p.stderr.on('data', (d) => (se += d));
    const timer = setTimeout(() => p.kill('SIGKILL'), 600000);
    p.on('close', (code) => { clearTimeout(timer); res({ code, so, se, ms: Date.now() - t0 }); });
  });
}
function parseAnswers(so, n) {
  let j; try { j = JSON.parse(so); } catch { return { ok: false, why: 'output is not JSON' }; }
  const meta = { cost: j.total_cost_usd ?? null, ms: j.duration_ms ?? null, turns: j.num_turns ?? null };
  if (j.is_error) return { ok: false, why: 'error result: ' + String(j.result).slice(0, 120), meta };
  const a = j.structured_output && j.structured_output.answers;
  if (!Array.isArray(a)) return { ok: false, why: 'no structured answers', meta };
  const seen = new Set();
  for (const x of a) { if (!x || !Number.isInteger(x.entry) || x.entry < 1 || x.entry > n || seen.has(x.entry) || !VERDICTS.includes(x.verdict) || typeof x.reason !== 'string' || !x.reason.trim()) return { ok: false, why: 'answer fails the schema: ' + JSON.stringify(x).slice(0, 100), meta }; seen.add(x.entry); }
  if (seen.size !== n) return { ok: false, why: `${seen.size} of ${n} entries answered`, meta };
  return { ok: true, answers: a, meta };
}
async function review(model, batch) {
  const prompt = PROMPT(batch.n, batch.lines), attempts = [];
  for (let k = 0; k < 2; k++) {
    const r = await runClaude(model, batch.dir, prompt);
    const p = parseAnswers(r.so, batch.n);
    attempts.push({ ms: r.ms, cost: p.meta ? p.meta.cost : null, ok: p.ok, why: p.why });
    if (p.ok) return { model, batch: batch.id, ok: true, answers: p.answers, attempts };
  }
  return { model, batch: batch.id, ok: false, answers: batch.entries.map((_, i) => ({ entry: i + 1, verdict: 'unsure', reason: 'The reviewer gave no valid answer twice.' })), attempts };
}
const canaryOk = (batch, answers) => batch.entries.every((e, i) => !e.canary || e.canary.expect.includes(answers.find((a) => a.entry === i + 1).verdict));

// ---- stats ----------------------------------------------------------------------------------
function stats() {
  const runs = existsSync(runsFile) ? readFileSync(runsFile, 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l)) : [];
  const ledger = loadLedger(out), rowsById = new Map(ledger.rows.map((r) => [r.id, r]));
  const refFile = arg('reference', null), ref = refFile ? JSON.parse(readFileSync(resolve(refFile), 'utf8')) : {};
  const refOf = (r) => { const d = ref[r.key]; return d ? (d.decision === 'defect' ? 'defect' : 'ok') : null; };
  const rep = {};
  for (const m of models) {
    const mine = runs.filter((r) => r.model === m);
    const can = mine.flatMap((r) => r.canaryResults), real = mine.flatMap((r) => r.real);
    const refd = real.filter((x) => rowsById.get(x.row) && refOf(rowsById.get(x.row)));
    const agree = refd.filter((x) => (x.verdict === 'defect') === (refOf(rowsById.get(x.row)) === 'defect'));
    const refDefects = refd.filter((x) => refOf(rowsById.get(x.row)) === 'defect');
    rep[m] = { batches: mine.length, validRuns: mine.filter((r) => r.ok).length, canaryAnswers: can.length, canaryCorrect: can.filter((c) => c.correct).length, batchesCanaryClean: mine.filter((r) => r.canaryResults.every((c) => c.correct)).length,
      defectCanary: `${can.filter((c) => c.kind !== 'aa' && c.correct).length}/${can.filter((c) => c.kind !== 'aa').length}`, harmlessCanary: `${can.filter((c) => c.kind === 'aa' && c.correct).length}/${can.filter((c) => c.kind === 'aa').length}`,
      entries: real.length, verdicts: countBy(real, (x) => x.verdict), unsureRate: real.length ? +(real.filter((x) => x.verdict === 'unsure').length / real.length).toFixed(3) : null,
      referenceRows: refd.length, referenceAgree: agree.length, referenceDefects: refDefects.length, referenceDefectsFound: refDefects.filter((x) => x.verdict === 'defect').length,
      secondsPerBatch: mine.length ? +(mine.reduce((a, r) => a + r.attempts.reduce((s, t) => s + t.ms, 0), 0) / mine.length / 1000).toFixed(1) : null, costUsd: +mine.reduce((a, r) => a + r.attempts.reduce((s, t) => s + (t.cost || 0), 0), 0).toFixed(4), attemptsRetried: mine.filter((r) => r.attempts.length > 1).length };
  }
  if (models.length === 2) {
    const [a, b] = models, ra = runs.filter((r) => r.model === a).flatMap((r) => r.real), rb = new Map(runs.filter((r) => r.model === b).flatMap((r) => r.real).map((x) => [x.row, x]));
    const both = ra.filter((x) => rb.has(x.row) && x.verdict !== 'unsure' && rb.get(x.row).verdict !== 'unsure');
    rep.betweenModels = { entriesBoth: both.length, sameVerdict: both.filter((x) => x.verdict === rb.get(x.row).verdict).length, sameDefectOrNot: both.filter((x) => (x.verdict === 'defect') === (rb.get(x.row).verdict === 'defect')).length };
    rep.disagreeOnDefect = both.filter((x) => (x.verdict === 'defect') !== (rb.get(x.row).verdict === 'defect')).map((x) => ({ row: x.row, [a]: x.verdict, [b]: rb.get(x.row).verdict }));
  }
  rep.ledger = { rows: ledger.rows.length, byVerdict: countBy(ledger.rows, (r) => r.verdict || 'undecided'), decidedBy: countBy(ledger.rows, (r) => (r.decidedBy || 'none').replace(/ [0-9a-f]{10}$/, '')) };
  writeFileSync(join(root, 'stats.json'), JSON.stringify(rep, null, 1));
  console.log(JSON.stringify(rep, null, 1));
}
if (process.argv.includes('--stats')) { stats(); process.exit(0); }

// ---- main -----------------------------------------------------------------------------------
const tr = JSON.parse(readFileSync(join(out, 'tracking.json'), 'utf8')), items = new Map(tr.items.map((i) => [i.id, i]));
const ledger = loadLedger(out);
const todo = ledger.rows.filter((r) => !r.reuses && (!r.verdict || r.verdict === 'unsure'));
const screenRows = ledger.rows.filter((r) => items.get(r.item) && items.get(r.item).kind === 'screen' && r.w >= 8 && r.h >= 8);
console.log('undecided own rows', todo.length, 'models', models.join(', '));
const stamp = Date.now().toString(36), rand = rng(Number.parseInt(stamp.slice(-5), 36));
const nb = Math.ceil(todo.length / BATCH), batches = [];
// Order rows so that each batch mixes items; spread evenly.
for (let b = 0; b < nb; b++) {
  const mine = todo.filter((_, i) => i % nb === b);
  const entries = mine.map((r) => ({ row: r }));
  const kinds = ['erase', 'shift', 'fill'];
  entries.push({ canary: makeCanary(screenRows, items, rand, kinds[b % 3]) }, { canary: makeCanary(screenRows, items, rand, 'aa') });
  for (let i = entries.length - 1; i > 0; i--) { const j = Math.floor(rand() * (i + 1)); [entries[i], entries[j]] = [entries[j], entries[i]]; }
  const id = `${stamp}-${b + 1}`, dir = join(root, 'batches', id);
  mkdirSync(dir, { recursive: true });
  const lines = entries.map((e, i) => { const k = i + 1; if (e.canary) { writeFileSync(join(dir, `e${k}.png`), e.canary.png); return reportLine(k, e.canary); } copyFileSync(join(out, e.row.crops.entry), join(dir, `e${k}.png`)); return reportLine(k, e.row); });
  // The map from entry number to row and to planted change stays outside the folder the reviewer can read.
  writeFileSync(join(root, 'batches', id + '.map.json'), JSON.stringify(entries.map((e, i) => (e.canary ? { entry: i + 1, canary: e.canary.kind, expect: e.canary.expect } : { entry: i + 1, row: e.row.id })), null, 1));
  batches.push({ id, dir, n: entries.length, entries, lines });
}
const jobs = []; for (const b of batches) for (const m of models) jobs.push({ b, m });
const results = new Map(); let next = 0, done = 0; const t0 = Date.now();
await Promise.all(Array.from({ length: PAR }, async () => { while (next < jobs.length) { const { b, m } = jobs[next++]; const r = await review(m, b); results.set(b.id + '|' + m, r); done++;
  const canaryResults = b.entries.map((e, i) => e.canary ? { kind: e.canary.kind, answer: r.answers.find((a) => a.entry === i + 1).verdict, correct: e.canary.expect.includes(r.answers.find((a) => a.entry === i + 1).verdict) } : null).filter(Boolean);
  const real = b.entries.map((e, i) => e.row ? { row: e.row.id, verdict: r.answers.find((a) => a.entry === i + 1).verdict, reason: r.answers.find((a) => a.entry === i + 1).reason } : null).filter(Boolean);
  appendFileSync(runsFile, JSON.stringify({ at: new Date().toISOString(), batch: b.id, model: m, ok: r.ok, attempts: r.attempts, canaryResults, real }) + '\n');
  console.log(`[${done}/${jobs.length}] batch ${b.id} ${m} ok=${r.ok} canaries ${canaryResults.map((c) => (c.correct ? 'ok' : 'WRONG(' + c.kind + '->' + c.answer + ')')).join(' ')} ${(r.attempts.reduce((a, t) => a + t.ms, 0) / 1000).toFixed(0)}s`); } }));
// The ledger takes Haiku's answers, and Sonnet's where Haiku is unsure or its canaries failed. A batch no reviewer can vouch for stays undecided.
const byId = new Map(ledger.rows.map((r) => [r.id, r]));
let decided = 0, left = 0;
for (const b of batches) {
  const get = (m) => { const r = results.get(b.id + '|' + m); return r && r.ok && canaryOk(b, r.answers) ? r : null; };
  const raw = (m) => results.get(b.id + '|' + m);
  const first = get(models[0]), second = models[1] ? get(models[1]) : null;
  b.entries.forEach((e, i) => {
    if (!e.row) return;
    const row = byId.get(e.row.id), pick = (r) => r.answers.find((a) => a.entry === i + 1);
    row.models = {}; for (const m of models) { const r = raw(m); if (r) { const a = pick(r); row.models[m] = { verdict: a.verdict, reason: a.reason, canariesOk: !!get(m) }; } }
    row.batch = b.id;
    const h = first && pick(first), s = second && pick(second);
    if (h && h.verdict !== 'unsure') { row.verdict = h.verdict; row.reason = h.reason; row.decidedBy = models[0]; }
    else if (s && s.verdict !== 'unsure') { row.verdict = s.verdict; row.reason = s.reason; row.decidedBy = `${models[1]} (escalated: ${first ? 'first reviewer unsure' : 'first reviewer failed a canary'})`; row.escalated = true; }
    else { row.verdict = 'unsure'; row.reason = 'No reviewer could decide this entry.'; row.decidedBy = 'none'; }
    if (row.verdict === 'unsure') left++; else decided++;
  });
}
propagate(ledger.rows); saveLedger(out, ledger);
console.log('decided', decided, 'still unsure', left, 'wall seconds', ((Date.now() - t0) / 1000).toFixed(0));
