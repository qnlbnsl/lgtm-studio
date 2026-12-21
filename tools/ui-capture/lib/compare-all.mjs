// Several visual comparators on one pair of equally sized images, and the region-by-region judgement that combines them.
// The method is the section "How several visual comparators are combined" of the import design.
// Comparators: the tolerant clear-pixel count (lib/png.mjs), Pixelmatch at 0.1 and the SSIM with CIE94 colour difference, both through
// Playwright's own comparator (utils.getComparator, exposed by playwright-core), and the local patch comparison (lib/compare-local.mjs).
import { createRequire } from 'node:module';
import { createHash } from 'node:crypto';
import { decode, encode, compareTolerant } from './png.mjs';
import { compareLocal } from './compare-local.mjs';
import { groupPatches, labelRegion } from './regions.mjs';
const require = createRequire(import.meta.url);
const pwCore = require.resolve('playwright-core/package.json', { paths: [require.resolve('@playwright/test')] });
const { getComparator } = require(pwCore.replace('package.json', 'lib/coreBundle')).utils;
export const NAMES = ['tolerant', 'pixelmatch', 'ssim', 'local'];
// The tolerant comparator also has item-level limits: share of clear pixels, share in the worst 32 px tile, and share of ink.
export const LIMITS = { component: { clear: 0.01, tile: 1, ink: 1 }, screen: { clear: 0.005, tile: 0.10, ink: 0.02 } };

const BLOCK = 8, MIN_PIXELS = 6;
// Flagged pixels (a mask) into regions: 8 by 8 blocks holding at least MIN_PIXELS flagged pixels, joined when they touch.
function maskRegions(mask, w, h) {
  const patches = [];
  for (let by = 0; by < h; by += BLOCK) for (let bx = 0; bx < w; bx += BLOCK) {
    let n = 0;
    for (let y = by; y < Math.min(h, by + BLOCK); y++) for (let x = bx; x < Math.min(w, bx + BLOCK); x++) n += mask[y * w + x];
    if (n >= MIN_PIXELS) patches.push({ x: bx, y: by, width: BLOCK, height: BLOCK, score: n });
  }
  return groupPatches(patches, 1);
}
function redMask(pngBuf) {
  const D = decode(pngBuf), m = new Uint8Array(D.w * D.h);
  for (let i = 0; i < D.w * D.h; i++) m[i] = D.data[i * 4] === 255 && D.data[i * 4 + 1] === 0 && D.data[i * 4 + 2] === 0 ? 1 : 0;
  return { mask: m, w: D.w, h: D.h };
}

/** A and B are decoded RGBA images of the same size. Returns each comparator's count and regions. */
export function compareAll(A, B, { kind = 'screen', align = false, matte } = {}) {
  const w = A.w, h = A.h, res = {};
  const tol = compareTolerant(A, B, { align });
  res.tolerant = { count: tol.changed, ratio: tol.ratio, worstTile: tol.worstTile, inkRatio: tol.inkRatio, shift: tol.shift, regions: maskRegions(tol.mask || new Uint8Array(w * h), w, h), diff: tol.diff };
  const pa = encode(A), pb = encode(B), cmp = getComparator('image/png');
  for (const [key, opts] of [['pixelmatch', { comparator: 'pixelmatch', threshold: 0.1 }], ['ssim', { comparator: 'ssim-cie94' }]]) {
    const r = cmp(pb, pa, opts);
    if (!r) { res[key] = { count: 0, ratio: 0, regions: [] }; continue; }
    const m = redMask(r.diff), count = m.mask.reduce((a, b) => a + b, 0);
    res[key] = { count, ratio: count / (w * h), regions: maskRegions(m.mask, m.w, m.h) };
  }
  const patches = [];
  compareLocal(A, B, { matte: matte || [A.data[0], A.data[1], A.data[2]], onRegion: (r) => patches.push(r) });
  res.local = { count: patches.length, ratio: patches.length / Math.max(1, (w * h) / 16), regions: groupPatches(patches) };
  const lim = LIMITS[kind];
  res.tolerantItemPass = res.tolerant.ratio <= lim.clear && res.tolerant.worstTile <= lim.tile && res.tolerant.inkRatio <= lim.ink;
  return res;
}

/** Join every comparator's regions into clusters that overlap, and record which comparators flagged each cluster. */
export function clusterRegions(res, boxes, gap = 4) {
  const all = [];
  for (const n of NAMES) for (const r of res[n].regions) all.push({ ...r, by: n });
  const near = (a, b) => a.x <= b.x + b.w + gap && b.x <= a.x + a.w + gap && a.y <= b.y + b.h + gap && b.y <= a.y + a.h + gap;
  const p = all.map((_, i) => i), find = (i) => { while (p[i] !== i) { p[i] = p[p[i]]; i = p[i]; } return i; };
  for (let i = 0; i < all.length; i++) for (let j = i + 1; j < all.length; j++) if (near(all[i], all[j])) p[find(j)] = find(i);
  const g = new Map(); all.forEach((r, i) => { const k = find(i); if (!g.has(k)) g.set(k, []); g.get(k).push(r); });
  return [...g.values()].map((rs) => {
    const x = Math.min(...rs.map((r) => r.x)), y = Math.min(...rs.map((r) => r.y));
    const x1 = Math.max(...rs.map((r) => r.x + r.w)), y1 = Math.max(...rs.map((r) => r.y + r.h));
    const scores = {}; for (const n of NAMES) { const m = rs.filter((r) => r.by === n); scores[n] = m.length ? +Math.max(...m.map((r) => r.score)).toFixed(2) : 0; }
    const flags = NAMES.filter((n) => scores[n] > 0);
    const reg = { x, y, w: x1 - x, h: y1 - y, scores, flags };
    reg.element = labelRegion(reg, boxes);
    return reg;
  }).sort((a, b) => b.flags.length - a.flags.length || b.w * b.h - a.w * a.h);
}

const crop = (I, x, y, w, h) => { const d = Buffer.alloc(w * h * 4, 255); for (let j = 0; j < h; j++) for (let i = 0; i < w; i++) { const sx = x + i, sy = y + j; if (sx >= 0 && sy >= 0 && sx < I.w && sy < I.h) I.data.copy(d, (j * w + i) * 4, (sy * I.w + sx) * 4, (sy * I.w + sx) * 4 + 4); } return { w, h, data: d }; };
/** Evidence of a region: a hash of both crops, so a decision is reused until the pixels under it change. */
export function evidenceHash(A, B, r) {
  // A perceptual signature, so identical-looking repeated instances share one entry: each crop is reduced to a 10 x 4 grid of mean
  // brightness, quantised to 8 levels. Anti-aliasing noise and a position change do not alter it.
  const x = Math.max(0, r.x - 4), y = Math.max(0, r.y - 4), w = Math.min(A.w - x, r.w + 8), h = Math.min(A.h - y, r.h + 8);
  const sig = (I) => {
    const c = crop(I, x, y, w, h), gx = 10, gy = 4, out = [];
    for (let j = 0; j < gy; j++) for (let i = 0; i < gx; i++) {
      let sum = 0, n = 0;
      for (let yy = Math.floor((j * h) / gy); yy < Math.max(Math.floor((j * h) / gy) + 1, Math.floor(((j + 1) * h) / gy)); yy++)
        for (let xx = Math.floor((i * w) / gx); xx < Math.max(Math.floor((i * w) / gx) + 1, Math.floor(((i + 1) * w) / gx)); xx++) { const o = (yy * w + xx) * 4; sum += (c.data[o] + c.data[o + 1] + c.data[o + 2]) / 3; n++; }
      out.push(Math.round((sum / n) / 32));
    }
    return out.join('');
  };
  return createHash('sha1').update(sig(A)).update('|').update(sig(B)).digest('hex').slice(0, 12);
}
/** A review entry's picture: the browser crop, the design crop and the tolerant diff side by side, enlarged to be readable. */
export function reviewImage(A, B, diff, r, pad = 6, maxW = 460) {
  const x = Math.max(0, r.x - pad), y = Math.max(0, r.y - pad), w = Math.min(A.w - x, r.w + 2 * pad), h = Math.min(A.h - y, r.h + 2 * pad);
  const s = Math.max(1, Math.min(4, Math.floor(maxW / w))), parts = [crop(A, x, y, w, h), crop(B, x, y, w, h), crop(diff, x, y, w, h)];
  const W = (w * 3 + 2) * s, H = h * s, d = Buffer.alloc(W * H * 4);
  for (let i = 0; i < d.length; i += 4) { d[i] = 120; d[i + 1] = 120; d[i + 2] = 255; d[i + 3] = 255; }
  parts.forEach((P, k) => { for (let j = 0; j < H; j++) for (let i = 0; i < w * s; i++) { P.data.copy(d, (j * W + k * (w + 1) * s + i) * 4, (((j / s) | 0) * w + ((i / s) | 0)) * 4, (((j / s) | 0) * w + ((i / s) | 0)) * 4 + 4); } });
  return encode({ w: W, h: H, data: d });
}
/** Unique discrepancy key: the same element, text and comparator set is one decision. */
export const discrepancyKey = (r) => `${r.element}|${r.flags.join('+')}`;

/** The review picture of a region: browser crop, design crop and difference map side by side, enlarged, with the region outlined 2 px outside its box. */
export function entryImage(A, B, diff, r, pad = 8, maxW = 520) {
  const x = Math.max(0, r.x - pad), y = Math.max(0, r.y - pad), w = Math.min(A.w - x, r.w + 2 * pad), h = Math.min(A.h - y, r.h + 2 * pad);
  const s = Math.max(1, Math.min(6, Math.floor(maxW / w))), parts = [crop(A, x, y, w, h), crop(B, x, y, w, h), crop(diff, x, y, w, h)];
  const W = (w * 3 + 2) * s, H = h * s, d = Buffer.alloc(W * H * 4);
  for (let i = 0; i < d.length; i += 4) { d[i] = 120; d[i + 1] = 120; d[i + 2] = 255; d[i + 3] = 255; }
  parts.forEach((P, k) => { for (let j = 0; j < H; j++) for (let i = 0; i < w * s; i++) { const o = (((j / s) | 0) * w + ((i / s) | 0)) * 4; P.data.copy(d, (j * W + k * (w + 1) * s + i) * 4, o, o + 4); } });
  // Outline: a one-pixel magenta rectangle (in the enlarged image) 2 source pixels outside the region, in each of the three panels.
  const rx0 = (r.x - x - 2) * s, ry0 = (r.y - y - 2) * s, rx1 = (r.x - x + r.w + 2) * s, ry1 = (r.y - y + r.h + 2) * s;
  const dot = (px, py) => { if (px < 0 || py < 0 || py >= H) return; const o = (py * W + px) * 4; d[o] = 255; d[o + 1] = 0; d[o + 2] = 255; d[o + 3] = 255; };
  for (let k = 0; k < 3; k++) {
    const ox = k * (w + 1) * s;
    for (let i = rx0; i <= rx1; i++) { if (i < 0 || i >= w * s) continue; dot(ox + i, ry0); dot(ox + i, ry1); }
    for (let j = ry0; j <= ry1; j++) { if (rx0 >= 0 && rx0 < w * s) dot(ox + rx0, j); if (rx1 >= 0 && rx1 < w * s) dot(ox + rx1, j); }
  }
  return { png: encode({ w: W, h: H, data: d }), scale: s, crops: { browser: encode(parts[0]), design: encode(parts[1]), diff: encode(parts[2]) } };
}

/** Best small shift of the design crop against the browser crop (search of +-3 px), and how much of the difference it removes. */
export function regionOffset(A, B, r, pad = 4, range = 3) {
  const x0 = Math.max(range, r.x - pad), y0 = Math.max(range, r.y - pad), x1 = Math.min(A.w - range, r.x + r.w + pad), y1 = Math.min(A.h - range, r.y + r.h + pad);
  const lum = (I, x, y) => { const o = (y * I.w + x) * 4; return (I.data[o] + I.data[o + 1] + I.data[o + 2]) / 3; };
  const score = (dx, dy) => { let s = 0, n = 0; for (let y = y0; y < y1; y++) for (let x = x0; x < x1; x++) { s += Math.abs(lum(A, x, y) - lum(B, x + dx, y + dy)); n++; } return n ? s / n : 0; };
  const base = score(0, 0); let best = { dx: 0, dy: 0, s: base };
  for (let dy = -range; dy <= range; dy++) for (let dx = -range; dx <= range; dx++) { const s = score(dx, dy); if (s < best.s - 1e-6) best = { dx, dy, s }; }
  return { dx: best.dx, dy: best.dy, meanDiffAtZero: +base.toFixed(2), meanDiffAtBest: +best.s.toFixed(2) };
}
