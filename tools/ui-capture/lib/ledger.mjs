// The region ledger: one row for every flagged region (all four comparators, or a disagreement), with the verdict a reviewer gave it.
// An item passes only when every one of its rows has an accepted verdict. There is no item-wide or class-wide way around that.
import { readFileSync, writeFileSync, existsSync } from 'node:fs';
import { createHash } from 'node:crypto';
import { join } from 'node:path';

export const VERDICTS = ['defect', 'rounding', 'font_rendering', 'live_data', 'unsure'];
export const ACCEPTED = ['rounding', 'font_rendering', 'live_data'];

export const rowId = (item, r) => createHash('sha1').update(`${item}|${r.x},${r.y},${r.w},${r.h}|${r.evidence}`).digest('hex').slice(0, 10);
/** Identical-looking repeated instances share a decision: same element name and same perceptual hash of both crops. */
export const reuseKey = (r) => `${r.element}|${r.evidence}`;

export function loadLedger(out) {
  const f = join(out, 'ledger.json');
  return existsSync(f) ? JSON.parse(readFileSync(f, 'utf8')) : { rows: [] };
}
export function saveLedger(out, ledger) { writeFileSync(join(out, 'ledger.json'), JSON.stringify(ledger, null, 1)); }

/**
 * Carry decisions from the previous ledger into the new rows (same id means same place and same pixels), then give every repeated
 * instance its own row that points at the row whose decision it reuses.
 */
export function settle(rows, previous) {
  const old = new Map((previous.rows || []).map((r) => [r.id, r]));
  for (const r of rows) {
    const o = old.get(r.id);
    if (o && !o.reuses) { for (const k of ['verdict', 'reason', 'decidedBy', 'models', 'escalated', 'batch']) if (o[k] !== undefined) r[k] = o[k]; }
  }
  const groups = new Map();
  for (const r of rows) { const k = r.reuseKey; if (!groups.has(k)) groups.set(k, []); groups.get(k).push(r); }
  for (const g of groups.values()) {
    const source = g.find((r) => r.verdict) || g[0];
    for (const r of g) {
      if (r === source) continue;
      r.reuses = source.id; r.verdict = source.verdict || null; r.reason = source.reason ? `Same as row ${source.id}: ${source.reason}` : null; r.decidedBy = source.verdict ? `reuse of ${source.id}` : null;
      delete r.models; delete r.escalated;
    }
  }
  return rows;
}
/** After a reviewer has decided primary rows, copy those decisions to the rows that reuse them. */
export function propagate(rows) {
  const by = new Map(rows.map((r) => [r.id, r]));
  for (const r of rows) if (r.reuses) { const s = by.get(r.reuses); r.verdict = s.verdict || null; r.reason = s.verdict ? `Same as row ${s.id}: ${s.reason}` : null; r.decidedBy = s.verdict ? `reuse of ${s.id}` : null; }
  return rows;
}
export const isDecided = (r) => !!r.verdict && r.verdict !== 'unsure';
/** The status of an item's visual side, from its rows alone. */
export function visualStatus(rows, rounds = 0) {
  if (rows.some((r) => r.verdict === 'defect')) return rounds >= 3 ? 'fail' : 'not passed';
  if (rows.some((r) => !isDecided(r))) return 'review pending';
  return 'pass';
}
export const countBy = (rows, f) => rows.reduce((a, r) => { const k = f(r); a[k] = (a[k] || 0) + 1; return a; }, {});
