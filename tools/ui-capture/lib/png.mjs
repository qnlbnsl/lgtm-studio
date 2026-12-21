// Minimal PNG reader and writer, and a pixel comparison like pixelmatch's (YIQ colour distance, no anti-alias pass).
import { inflateSync, deflateSync } from 'node:zlib';

export function decode(buf) {
  let p = 8, w, h, depth, type; const idat = []; let plte = null, trns = null;
  while (p < buf.length) {
    const len = buf.readUInt32BE(p), kind = buf.toString('ascii', p + 4, p + 8), data = buf.subarray(p + 8, p + 8 + len);
    if (kind === 'IHDR') { w = data.readUInt32BE(0); h = data.readUInt32BE(4); depth = data[8]; type = data[9]; }
    else if (kind === 'IDAT') idat.push(data); else if (kind === 'PLTE') plte = data; else if (kind === 'tRNS') trns = data;
    p += 12 + len;
  }
  if (depth !== 8) throw new Error('only 8-bit PNG');
  const ch = { 0: 1, 2: 3, 3: 1, 4: 2, 6: 4 }[type];
  const raw = inflateSync(Buffer.concat(idat)); const stride = w * ch; const px = Buffer.alloc(h * stride);
  for (let y = 0; y < h; y++) {
    const f = raw[y * (stride + 1)]; const row = raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1)); const o = y * stride;
    for (let x = 0; x < stride; x++) {
      const a = x >= ch ? px[o + x - ch] : 0, b = y ? px[o - stride + x] : 0, c = x >= ch && y ? px[o - stride + x - ch] : 0;
      let v = row[x];
      if (f === 1) v += a; else if (f === 2) v += b; else if (f === 3) v += (a + b) >> 1;
      else if (f === 4) { const pp = a + b - c, pa = Math.abs(pp - a), pb = Math.abs(pp - b), pc = Math.abs(pp - c); v += pa <= pb && pa <= pc ? a : pb <= pc ? b : c; }
      px[o + x] = v & 255;
    }
  }
  const rgba = Buffer.alloc(w * h * 4);
  for (let i = 0; i < w * h; i++) {
    let r, g, b, a = 255;
    if (type === 6) { r = px[i * 4]; g = px[i * 4 + 1]; b = px[i * 4 + 2]; a = px[i * 4 + 3]; }
    else if (type === 2) { r = px[i * 3]; g = px[i * 3 + 1]; b = px[i * 3 + 2]; }
    else if (type === 0) { r = g = b = px[i]; } else if (type === 4) { r = g = b = px[i * 2]; a = px[i * 2 + 1]; }
    else { const k = px[i]; r = plte[k * 3]; g = plte[k * 3 + 1]; b = plte[k * 3 + 2]; if (trns) a = trns[k] ?? 255; }
    rgba[i * 4] = r; rgba[i * 4 + 1] = g; rgba[i * 4 + 2] = b; rgba[i * 4 + 3] = a;
  }
  return { w, h, data: rgba };
}

const crcTable = Array.from({ length: 256 }, (_, n) => { let c = n; for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1; return c >>> 0; });
const crc = (b) => { let c = 0xffffffff; for (const x of b) c = crcTable[(c ^ x) & 255] ^ (c >>> 8); return (c ^ 0xffffffff) >>> 0; };
export function encode({ w, h, data }) {
  const chunk = (k, d) => { const b = Buffer.alloc(12 + d.length); b.writeUInt32BE(d.length, 0); b.write(k, 4, 'ascii'); d.copy(b, 8); b.writeUInt32BE(crc(b.subarray(4, 8 + d.length)), 8 + d.length); return b; };
  const ihdr = Buffer.alloc(13); ihdr.writeUInt32BE(w, 0); ihdr.writeUInt32BE(h, 4); ihdr[8] = 8; ihdr[9] = 6;
  const raw = Buffer.alloc(h * (w * 4 + 1));
  for (let y = 0; y < h; y++) data.copy(raw, y * (w * 4 + 1) + 1, y * w * 4, (y + 1) * w * 4);
  return Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), chunk('IHDR', ihdr), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0))]);
}

/** Compare two images on white, over the area both cover. Returns the ratio of changed pixels and a diff image. */
export function compare(A, B, threshold = 0.1) {
  const w = Math.max(A.w, B.w), h = Math.max(A.h, B.h);
  const maxDelta = 35215 * threshold * threshold;
  const diff = Buffer.alloc(w * h * 4); let changed = 0; let loud = 0;
  const get = (I, x, y) => {
    if (x >= I.w || y >= I.h) return null;
    const i = (y * I.w + x) * 4, a = I.data[i + 3] / 255;
    return [255 + (I.data[i] - 255) * a, 255 + (I.data[i + 1] - 255) * a, 255 + (I.data[i + 2] - 255) * a];
  };
  for (let y = 0; y < h; y++) for (let x = 0; x < w; x++) {
    const a = get(A, x, y), b = get(B, x, y), o = (y * w + x) * 4;
    let bad;
    if (!a || !b) bad = true;
    else {
      const dy = (0.29889531 * (a[0] - b[0]) + 0.58662247 * (a[1] - b[1]) + 0.11448223 * (a[2] - b[2]));
      const di = (0.59597799 * (a[0] - b[0]) - 0.2741761 * (a[1] - b[1]) - 0.32180189 * (a[2] - b[2]));
      const dq = (0.21147017 * (a[0] - b[0]) - 0.52261711 * (a[1] - b[1]) + 0.31114694 * (a[2] - b[2]));
      const d = 0.5053 * dy * dy + 0.299 * di * di + 0.1957 * dq * dq;
      bad = d > maxDelta; if (d > maxDelta * 16) loud++;
    }
    if (bad) { changed++; diff[o] = 255; diff[o + 1] = 0; diff[o + 2] = 60; diff[o + 3] = 255; }
    else if (a) { const g = 255 - (255 - (a[0] + a[1] + a[2]) / 3) * 0.25; diff[o] = diff[o + 1] = diff[o + 2] = g; diff[o + 3] = 255; }
    else { diff[o] = diff[o + 1] = diff[o + 2] = 255; diff[o + 3] = 255; }
  }
  return { ratio: changed / (w * h), loudRatio: loud / (w * h), changed, total: w * h, size: [A.w, A.h, B.w, B.h], diff: { w, h, data: diff } };
}
