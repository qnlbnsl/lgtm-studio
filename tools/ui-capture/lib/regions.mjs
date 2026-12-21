// Group flagged 8 by 8 patches into regions, and name each region after the captured element that contains it.
export function groupPatches(patches, gap = 4) {
  const p = patches.map((q) => ({ ...q, g: null }));
  const near = (a, b) => a.x <= b.x + b.width + gap && b.x <= a.x + a.width + gap && a.y <= b.y + b.height + gap && b.y <= a.y + a.height + gap;
  const parent = p.map((_, i) => i);
  const find = (i) => { while (parent[i] !== i) { parent[i] = parent[parent[i]]; i = parent[i]; } return i; };
  for (let i = 0; i < p.length; i++) for (let j = i + 1; j < p.length; j++) if (near(p[i], p[j])) parent[find(j)] = find(i);
  const groups = new Map();
  p.forEach((q, i) => { const r = find(i); if (!groups.has(r)) groups.set(r, []); groups.get(r).push(q); });
  return [...groups.values()].map((g) => {
    const x0 = Math.min(...g.map((q) => q.x)), y0 = Math.min(...g.map((q) => q.y));
    const x1 = Math.max(...g.map((q) => q.x + q.width)), y1 = Math.max(...g.map((q) => q.y + q.height));
    return { x: x0, y: y0, w: x1 - x0, h: y1 - y0, patches: g.length, score: +Math.max(...g.map((q) => q.score)).toFixed(2) };
  }).sort((a, b) => b.score - a.score);
}
// boxes: [{ name, text, x, y, w, h, depth }] in the image's coordinates. The smallest box that contains the region's centre wins.
export function labelRegion(r, boxes) {
  const cx = r.x + r.w / 2, cy = r.y + r.h / 2;
  let best = null;
  for (const b of boxes) if (cx >= b.x - 1 && cx <= b.x + b.w + 1 && cy >= b.y - 1 && cy <= b.y + b.h + 1 && (!best || b.w * b.h < best.w * best.h)) best = b;
  return best ? (best.text ? `${best.name} "${String(best.text).slice(0, 24)}"` : best.name) : 'no captured element';
}
// Flatten a capture spec into boxes relative to its root. Children carry x and y relative to their parent.
export function boxesOf(spec) {
  const out = [];
  (function f(n, px, py, d) {
    const x = px + (n.x || 0), y = py + (n.y || 0);
    if (n.w != null) out.push({ name: n.name || n.t, text: n.t === 'text' ? n.text : undefined, x, y, w: n.w, h: n.h, depth: d });
    (n.children || []).forEach((c) => f(c, x, y, d + 1));
  })(spec, 0, 0, 0);
  return out;
}
