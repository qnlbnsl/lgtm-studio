// Structural text check: every captured text node is compared with the text node the design file holds for it, on string, font family,
// size, weight, line height and box (within 1 px). It is a separate check from the pictures, like the saved-node and instance checks.
import * as op from './opcli.mjs';

/** The text nodes of a captured spec, with boxes in the root's coordinates. Instances hold their own text and are not walked. */
export function expectedTexts(spec) {
  const out = [];
  (function f(n, px, py, root) {
    const x = root ? 0 : px + (n.x || 0), y = root ? 0 : py + (n.y || 0);
    if (n.t === 'text' && n.text !== '') out.push({ text: n.text, font: n.font, size: n.size, weight: n.weight, lh: n.lh, x, y, w: n.w, h: n.h, trunc: !!n.trunc });
    else if (n.t !== 'instance') (n.children || []).forEach((c) => f(c, x, y, false));
  })(spec, 0, 0, true);
  return out;
}

/** The text nodes the design file holds under a node, with boxes relative to that node. */
export function actualTexts(doc, nodeId) {
  const code = `const root=figma.getNodeById(${JSON.stringify(nodeId)});const rb=root.absoluteBoundingBox;const out=[];
const inInst=(n)=>{for(let p=n.parent;p&&p!==root;p=p.parent){if(p.type==='INSTANCE')return true;}return false;};
root.findAll(n=>n.type==='TEXT').forEach(n=>{const b=n.absoluteBoundingBox;out.push({text:n.characters,family:n.fontName&&n.fontName.family,size:n.fontSize,weight:n.fontWeight,lh:n.lineHeight&&n.lineHeight.value,x:b.x-rb.x,y:b.y-rb.y,auto:n.textAutoResize,w:b.width,h:b.height,inInstance:inInst(n)});});return out;`;
  return op.tool('eval', { code }, doc);
}

const near = (a, b, t) => Math.abs(a - b) <= t;
export function compareTexts(expected, actual) {
  const failures = [], used = new Set();
  const dist = (e, a) => Math.abs(e.x - a.x) + Math.abs(e.y - a.y);
  for (const e of expected) {
    let best = -1, bd = 1e9;
    actual.forEach((a, i) => { if (!used.has(i) && a.text === e.text) { const d = dist(e, a); if (d < bd) { bd = d; best = i; } } });
    if (best < 0) { failures.push({ text: e.text, what: 'string', detail: 'no text node with this string in the design file' }); continue; }
    used.add(best); const a = actual[best], bad = [];
    if (a.family !== e.font) bad.push(`font ${e.font} vs ${a.family}`);
    if (!near(a.size, e.size, 0.01)) bad.push(`size ${e.size} vs ${a.size}`);
    if (a.weight !== e.weight) bad.push(`weight ${e.weight} vs ${a.weight}`);
    if (!near(a.lh, e.lh, 0.5)) bad.push(`line height ${e.lh} vs ${a.lh}`);
    // The browser puts a text line on a whole pixel row, so the top is compared after rounding. A text node of fixed width wraps in a box the
    // layout gave it, so its width is only required to be no narrower than the text the browser drew; any other text node must match the width.
    const want = { x: e.x, y: Math.round(e.y), w: e.w, h: e.h };
    for (const [k, l] of [['x', 'left'], ['y', 'top'], ['w', 'width'], ['h', 'height']]) {
      if (k === 'w' && a.auto && a.auto !== 'WIDTH_AND_HEIGHT') { if (a.w < e.w - 1) bad.push(`width ${+e.w.toFixed(1)} vs ${+a.w.toFixed(1)} (fixed width, narrower than the text)`); continue; }
      if (!near(a[k], want[k], 1)) bad.push(`${l} ${+want[k].toFixed(1)} vs ${+a[k].toFixed(1)}`);
    }
    if (bad.length) failures.push({ text: e.text, what: 'attribute', detail: bad.join('; ') });
  }
  actual.forEach((a, i) => { if (!used.has(i) && !a.inInstance && a.text !== '') failures.push({ text: a.text, what: 'extra', detail: 'a text node the capture did not record' }); });
  return { expected: expected.length, actual: actual.length, failures, ok: failures.length === 0 };
}
