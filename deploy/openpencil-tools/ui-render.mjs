// Draws one layer the way a browser paints an element, for the comparison with its screenshot.
// The export tool trims the picture to its ink and draws it at twice its size, so the content moves
// and the letters blur. Here the picture is the browser's: the same pixels around the same box.
import { headlessRenderer } from '@open-pencil/core/io/formats/raster';
import { hasItalic } from './ui-fonts.mjs';
import { dashOf } from './jsx.mjs';
import { roundPrimitive } from './ui-spec.mjs';
import { applyGradientFill } from '../core/dist/canvas/fills/paint.js';
import { vectorStrokePaths } from '../core/dist/canvas/strokes/dispatch.js';
import { shapeText } from '../core/dist/canvas/text/shape.js';

// The row of pixels under each line of text.
const baselines = new Map();
// How large the page shows a text of a scaled part. A size that is no step of 1/64 pixel has other distances between its letters.
const scales = new Map();
// How far inside each side the colour of a scaled box starts, under a border that is a layer of its own.
const unders = new Map();
// How large the page shows a box of a scaled part, along each axis.
const sizes = new Map();
const boxes = new Set(['FRAME', 'COMPONENT', 'INSTANCE', 'RECTANGLE']);

// A browser moves the edges of every box to whole pixels before it paints, and keeps the letters'
// baseline on one. A design tool keeps fractions and blurs the edges instead. The layers get the
// browser's positions here, in the copy that is drawn; the document and its placement check keep
// the fractions. No edge moves by more than half a pixel.
function snap(graph, renderer, node, at, painted, { fonts, scaled, part } = {}) {
  const x = at.x + node.x, y = at.y + node.y;
  if (node.type === 'TEXT') {
    // Every line gets its own pixel row, so the lines of a paragraph are placed one by one.
    const lines = node.styleRuns.length ? [node.text] : node.text.split('\n');
    const height = node.lineHeight?.unit === 'PIXELS' ? node.lineHeight.value : node.lineHeight ?? node.height / lines.length;
    const { id, ...like } = node;
    // OpenPencil trims the outer letter spacing. Chromium keeps one trailing
    // space in the line width, so alignment shifts the origin by this share.
    const spacing = node.letterSpacing?.value ?? node.letterSpacing ?? 0;
    const leading = node.textAlignHorizontal === 'RIGHT' ? spacing : node.textAlignHorizontal === 'CENTER' ? spacing / 2 : 0;
    // A browser counts places in steps of 1/64 pixel. A saved number is a little off such a step, and
    // the letter would then go to another quarter of a pixel. Only a text after a space starts between two steps. The
    // capture says so with its place in the box, and the box itself and a text that the design tool puts in a row are on a step.
    const [ox, , scale] = part?.slice(4) ?? [], step = v => Math.round(v * 64) / 64;
    const between = !scale && node.textAlignHorizontal === 'LEFT' && Math.abs(node.x - step(node.x)) > 0.001 &&
      (node.layoutPositioning === 'ABSOLUTE' || graph.getNode(node.parentId)?.layoutMode === 'NONE');
    const start = (scale ? ox + step((x - ox) / scale) * scale : between ? step(at.x) + node.x : step(x)) - painted.x - leading;
    const siblings = lines.length > 1 && graph.getNode(node.parentId).childIds.slice();
    const rows = lines.map((text, i) => {
      const layer = i ? graph.createNode('TEXT', node.parentId, { ...like, childIds: [] }) : node;
      const { top, baseline } = row(renderer, node, y + i * height, height, fonts, part);
      baselines.set(layer.id, baseline);
      if (part?.[6] && part[6] === part[7]) scales.set(layer.id, part[6]);
      graph.updateNode(layer.id, { text, x: start, y: top - painted.y, height });
      return layer.id;
    });
    // New layers are appended above every sibling, including a border that covers the text.
    // Keep all rows at the original text's place in the paint order.
    if (siblings) {
      siblings.splice(siblings.indexOf(node.id), 1, ...rows);
      graph.updateNode(node.parentId, { childIds: siblings });
    }
  } else if (boxes.has(node.type) && node.rotation) {
    // Preserve the unsnapped centre when the parent moved to a whole pixel.
    graph.updateNode(node.id, { x: x - painted.x, y: y - painted.y });
  } else if (boxes.has(node.type)) {
    // A saved edge is a little off its step of 1/64 pixel, which matters at half a pixel. No other edge moves to a
    // step, so a box in a wrong place stays wrong. In a part that the page
    // shows larger or smaller, the edges are on whole pixels before the scaling and may lie between two after it.
    // So are the edges of a layer that the capture does not name, such as the inner frame of an icon.
    const free = scaled?.find(box => [x, y, node.width, node.height].every((v, i) => Math.abs(v - box[i]) < 0.01)) ?? part;
    if (free?.length > 7) sizes.set(node.id, free.slice(6, 8));
    if (free !== part && free?.length > 8) unders.set(node.id, free.slice(8));
    const step = v => Math.abs(v - Math.round(v * 64) / 64) < 0.002 ? Math.round(v * 64) / 64 : v;
    const [ox, oy, across, down] = free?.slice(4) ?? [];
    const whole = (v, from, scale) => !free ? Math.round(step(v)) : scale ? from + Math.round(Math.round((v - from) / scale * 64) / 64) * scale : v, left = whole(x, ox, across), top = whole(y, oy, down);
    const width = whole(x + node.width, ox, across) - left, height = whole(y + node.height, oy, down) - top;
    const children = graph.getChildren(node.id), kept = children.map(n => ({ x: n.x, y: n.y }));
    graph.updateNode(node.id, { x: left - painted.x, y: top - painted.y, width: Math.max(width, node.width ? 1 : 0), height: Math.max(height, node.height ? 1 : 0) });
    children.forEach((child, i) => { child.x = kept[i].x; child.y = kept[i].y; snap(graph, renderer, child, { x, y }, { x: left, y: top }, { fonts, scaled, part: free }); });
  }
}

const fontKey = node => [node.fontFamily, node.fontWeight, node.italic ? 'italic' : 'normal', Math.round(node.fontSize * 100) / 100].join('|');
// The numbers of the font that the capture took. A text of a scaled part has its own.
function measured(fonts, node, part) {
  const key = fontKey(node), [across, down] = part?.slice(6) ?? [];
  return across && fonts?.[key + '|' + Math.round(Math.sqrt(across * down) * 100) / 100] || fonts?.[key] || fonts?.[Object.keys(fonts).find(k => k.startsWith(key + '|'))];
}

// The whole pixel at which a line of text starts, so that its baseline is on the browser's row. A
// browser takes whole numbers for the ascent and the descent of the font before it centres them in
// the line, and the capture records them. The design tool rounds the baseline inside the box.
// In a part that the page shows larger or smaller, the row is a whole one before the scaling and after it.
function row(renderer, node, top, height, fonts, part) {
  const line = renderer.buildParagraph({ ...node, text: 'x', styleRuns: [], lineHeight: null, textAutoResize: 'WIDTH_AND_HEIGHT' });
  try {
    line.layout(1e6);
    const metrics = line.getLineMetrics()[0], up = Math.abs(metrics.ascent), down = Math.abs(metrics.descent);
    const [a, d] = measured(fonts, node, part) ?? [Math.round(up), Math.round(down)];
    // The letters start on a step of 1/64 pixel. A saved number is a little off it, which matters at half a pixel.
    const [start, , scale] = part?.slice(5) ?? [], from = top + (height - a - d) / 2;
    const baseline = Math.round(scale ? start + Math.round(Math.round((from + a - start) / scale * 64) / 64) * scale : Math.round(from * 64) / 64 + a);
    return { baseline, top: baseline - Math.round((height - up - down) / 2 + up) };
  } finally { line.delete(); }
}

// Skia makes the edge pixels of letters lighter or darker for the colour of the text. How much is
// fixed when it is built: CanvasKit has the values 0.5 and sRGB, and Chromium on Linux has 0.2 and 1.2.
// The same letters therefore look bolder in one of them. These tables turn one into the other.
const drawn = { contrast: 0.5, to: v => v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4, from: v => v <= 0.0031308 ? v * 12.92 : 1.055 * v ** (1 / 2.4) - 0.055 };
const shown = { contrast: 0.2, to: v => v ** 1.2, from: v => v ** (1 / 1.2) };
const tables = new Map();

// The brightness of a colour in the eight steps that Skia uses.
const step = (r, g, b) => (r * 54 + g * 183 + b * 19) >> 13;

// Skia's own rule (SkMaskGamma): the coverage that gives a blend in linear light on a background of the opposite brightness.
function coverage({ contrast, to, from }, luminance) {
  const src = (luminance << 5 | luminance << 2 | luminance >> 1) / 255, dst = 1 - src, light = to(src), dark = to(dst);
  return a => {
    const c = a + (1 - a) * contrast * dark * a;
    return Math.abs(dst - src) < 1 / 256 ? c : (from(light * c + dark * (1 - c)) - dst) / (src - dst);
  };
}

// From a drawn value, or from the part of a pixel that a letter covers, to the browser's value.
function table(name, r, g, b) {
  const luminance = step(r, g, b), key = name + luminance;
  let values = tables.get(key);
  if (!values) {
    const before = name === 'drawn' ? coverage(drawn, luminance) : a => a, after = coverage(shown, luminance);
    values = new Uint8Array(256);
    let a = 0;
    for (let i = 0; i < 256; i++) {
      while (a < 1 && before(a) * 255 < i) a += 1 / 4096;
      values[i] = Math.round(Math.min(1, Math.max(0, after(Math.min(1, a)))) * 255);
    }
    tables.set(key, values);
  }
  return values;
}

// A picture of its own for the letters, whose edges then get the browser's weight.
function layer(ck, canvas, { left, top, width, height }, draw, value) {
  const info = { width, height, alphaType: ck.AlphaType.Unpremul, colorType: ck.ColorType.RGBA_8888, colorSpace: ck.ColorSpace.SRGB };
  const surface = ck.MakeSurface(width, height), own = surface.getCanvas();
  own.clear(ck.TRANSPARENT);
  own.translate(-left, -top);
  draw(own);
  const data = own.readPixels(0, 0, info);
  for (let o = 0; o < data.length; o += 4) if (data[o + 3]) data[o + 3] = value(data, o);
  const image = ck.MakeImage(info, data, width * 4);
  canvas.save();
  canvas.concat(ck.Matrix.invert(canvas.getTotalMatrix()));
  canvas.drawImage(image, left, top);
  canvas.restore();
  image.delete();
  surface.delete();
}

// Text of an older capture, and text without outlines such as an emoji, is drawn by the paragraph.
function paragraphs(ck, canvas) {
  canvas.drawParagraph = (paragraph, x, y) => {
    const m = canvas.getTotalMatrix(), pad = 8;
    const right = x + paragraph.getMaxIntrinsicWidth(), bottom = y + paragraph.getHeight();
    const at = [[x, y], [right, y], [x, bottom], [right, bottom]].map(([u, v]) => [m[0] * u + m[1] * v + m[2], m[3] * u + m[4] * v + m[5]]);
    const left = Math.floor(Math.min(...at.map(p => p[0]))) - pad, top = Math.floor(Math.min(...at.map(p => p[1]))) - pad;
    const width = Math.min(8192, Math.ceil(Math.max(...at.map(p => p[0]))) + pad - left), height = Math.min(8192, Math.ceil(Math.max(...at.map(p => p[1]))) + pad - top);
    layer(ck, canvas, { left, top, width, height }, own => {
      own.concat(m);
      Object.getPrototypeOf(canvas).drawParagraph.call(own, paragraph, x, y);
    }, (data, o) => table('drawn', data[o], data[o + 1], data[o + 2])[data[o + 3]]);
  };
}

// The letters of a scaled text have the places of the natural size, as in the browser.
function letters(ck, renderer, node) {
  const scale = scales.get(node.id), natural = v => Math.round(v / scale * 1e4) / 1e4;
  if (!scale) return shapeText(ck, renderer.fontProvider, node);
  const spacing = node.letterSpacing?.value != null ? { ...node.letterSpacing, value: natural(node.letterSpacing.value) } : node.letterSpacing && natural(node.letterSpacing);
  const line = node.lineHeight?.value != null ? { ...node.lineHeight, value: natural(node.lineHeight.value) } : node.lineHeight && natural(node.lineHeight);
  const text = shapeText(ck, renderer.fontProvider, { ...node, fontSize: natural(node.fontSize), width: node.width / scale, height: node.height / scale, letterSpacing: spacing, lineHeight: line });
  const shown = c => Object.fromEntries(Object.entries(c).map(([k, v]) => [k, typeof v === 'number' ? v * scale : v]));
  return text && { ...text, glyphs: text.glyphs.map(g => ({ ...g, x: g.x * scale, y: g.y * scale, fontSize: g.fontSize * scale, commands: g.commands?.map(shown) })) };
}

// The capture asks the browser for letters with their own shapes, not fitted to the pixels. Chromium
// then paints the outline of each letter, at a quarter of a pixel and on a whole row. The
// paragraph always fits its letters, so the outlines are painted here in the same way.
function outlines(ck, canvas, renderer, fonts) {
  const own = renderer.renderText;
  renderer.renderText = function (target, node, fill) {
    const m = target.getTotalMatrix(), solid = !fill || fill.type === 'SOLID';
    const turned = Math.abs(m[0]) < 1e-6 && Math.abs(m[4]) < 1e-6 && Math.abs(m[1]) === 1 && m[1] === -m[3] && (!node.textDecoration || node.textDecoration === 'NONE');
    const text = target === canvas && solid && (turned || m[0] === 1 && m[4] === 1 && !m[1] && !m[3]) && !node.styleRuns.length
      ? letters(ck, renderer, node) : null;
    if (!text?.glyphs.length || text.glyphs.some(g => !g.commands || g.emojiCodePoints)) return own.call(this, target, node, fill);
    const paint = renderer.fillPaint.copy(), [r, g, b, alpha] = paint.getColor();
    paint.setColor(ck.Color4f(r, g, b, 1));
    paint.setAntiAlias(true);
    // A browser leans the upright letters of a font that has no italic ones.
    const slant = node.italic && !hasItalic(node.fontFamily) ? 0.25 : 0;
    const unit = v => Math.round(v * 64) / 64;
    // The browser makes the width of a line a whole number of steps before it aligns the line to the
    // right or to the centre, so the line starts on a step as well.
    const first = text.glyphs[0].x + m[2], aside = node.textAlignHorizontal === 'LEFT' ? 0 : Math.floor(first * 64 + 0.01) / 64 - first;
    // For a quarter turn the local baseline runs vertically. Align it to a whole
    // column and keep the quarter-pixel steps along that column.
    const baseline = turned ? row(renderer, node, node.y, node.lineHeight?.value ?? node.lineHeight ?? node.height, fonts).baseline - Math.round(node.y)
      : baselines.get(node.id) ?? Math.round(text.glyphs[0].y + m[5]);
    const placed = text.glyphs.map(glyph => {
      const line = baseline + Math.round(glyph.y - text.glyphs[0].y);
      return turned ? { ...glyph, x: Math.round(m[2] + m[1] * line), y: Math.round((m[5] + m[3] * glyph.x) * 4) / 4 }
        : { ...glyph, x: Math.round((glyph.x + m[2] + aside) * 4) / 4, y: line };
    });
    const size = Math.max(...placed.map(p => p.fontSize)), xs = placed.map(p => p.x), ys = placed.map(p => p.y);
    const left = Math.floor(Math.min(...xs) - size), top = Math.floor(Math.min(...ys) - 2 * size);
    const width = Math.min(8192, Math.ceil(Math.max(...xs) + 2 * size) - left), height = Math.min(8192, Math.ceil(Math.max(...ys) + size) - top);
    const values = table('covered', Math.round(r * 255), Math.round(g * 255), Math.round(b * 255));
    layer(ck, target, { left, top, width, height }, sheet => {
      const none = new ck.Path();
      for (const { x, y, commands } of placed) {
        const path = new ck.PathBuilder();
        const at = (px, py) => {
          const v = unit(py), u = unit(px) - slant * v;
          return turned ? [x + m[1] * v, y + m[3] * u] : [x + u, y + v];
        };
        for (const c of commands) {
          if (c.type === 'M') path.moveTo(...at(c.x, c.y));
          else if (c.type === 'L') path.lineTo(...at(c.x, c.y));
          else if (c.type === 'Q') path.quadTo(...at(c.x1, c.y1), ...at(c.x, c.y));
          else if (c.type === 'C') path.cubicTo(...at(c.x1, c.y1), ...at(c.x2, c.y2), ...at(c.x, c.y));
          else path.close();
        }
        // The parts of a letter overlap in a variable font, and the browser joins them first.
        const parts = path.detachAndDelete(), shape = ck.Path.MakeFromOp(parts, none, ck.PathOp.Union) ?? parts.copy();
        sheet.drawPath(shape, paint);
        shape.delete();
        parts.delete();
      }
      none.delete();
    }, (data, o) => Math.round(values[data[o + 3]] * alpha));
    paint.delete();
    if (node.textDecoration && node.textDecoration !== 'NONE') {
      // Everything of the text but its letters. The browser draws the line on whole rows.
      const { drawParagraph, drawRect, drawPoints } = canvas, down = m[5];
      canvas.drawParagraph = () => {};
      canvas.drawRect = ([l, t, r, b], paint) => {
        const height = Math.max(1, Math.round(b - t));
        let top = Math.round(t + down);
        if (node.textDecoration === 'STRIKETHROUGH') {
          // The browser puts this line a third of the ascent above the baseline. The design has no value
          // for its place, so it moves by a pixel at most.
          const up = placed[0].y - Math.round((measured(fonts, node, scales.has(node.id) ? [...Array(6), scales.get(node.id), scales.get(node.id)] : null)?.[0] ?? node.fontSize) / 3 + height / 2);
          if (Math.abs(up - top) <= 1) top = up;
        }
        drawRect.call(canvas, ck.LTRBRect(l, top - down, r, top - down + height), paint);
      };
      // The dots of a browser are square and start on a whole pixel (Chromium's DecorationLinePainter).
      canvas.drawPoints = (mode, points, paint) => {
        const settle = placed[0].y - text.glyphs[0].y - m[5];
        const height = paint.getStrokeWidth(), dot = Math.max(1, Math.round(height)), left = Math.round(points[0] - height / 2 + m[2]) - m[2];
        const right = points.at(-2) + height / 2, middle = Math.floor(points[1] - height / 2 + down + settle + Math.max(height / 2, 0.5)) + (Math.floor(height) % 2 ? 0.5 : 0) - down;
        paint.setStyle(ck.PaintStyle.Fill);
        for (let x = left; x < right; x += 2 * dot) drawRect.call(canvas, ck.LTRBRect(x, middle - height / 2, x + dot, middle + height / 2), paint);
      };
      try { own.call(this, target, node, fill); } finally { Object.assign(canvas, { drawParagraph, drawRect, drawPoints }); }
    }
  };
  return () => { renderer.renderText = own; };
}

// The design tool turns the lines of an icon into areas and fills them. A browser draws them as
// lines, and a line thinner than a pixel then gets other edges.
function lines(ck, renderer) {
  const own = renderer.renderShapeUncached;
  renderer.renderShapeUncached = function (canvas, node, graph) {
    const plain = node.type === 'VECTOR' && node.cornerRadius === 0 && node.strokes.every(s =>
      s.align === 'CENTER' && !s.dashPattern?.length && (!s.type || /^(SOLID|GRADIENT_(LINEAR|RADIAL))$/.test(s.type)) && ['NONE', 'ROUND', 'SQUARE'].includes(s.cap ?? node.strokeCap));
    const paths = plain && node.strokes.length ? vectorStrokePaths(this, node) : null;
    if (!paths) return own.call(this, canvas, node, graph);
    own.call(this, canvas, { ...node, strokes: [], strokeGeometry: [] }, graph);
    const paint = new ck.Paint();
    paint.setAntiAlias(true);
    // At less than a pixel, Skia gives a cubic curve different edges from a native oval or corner.
    const primitive = paths.length === 1 && node.strokes.every(s => s.weight < 1) && roundPrimitive(node.vectorNetwork);
    paint.setStyle(ck.PaintStyle.Stroke);
    for (const s of node.strokes) if (s.visible) {
      paint.setColor(ck.Color4f(s.color.r, s.color.g, s.color.b, s.opacity));
      paint.setShader(null);
      if (s.type?.startsWith('GRADIENT') && !applyGradientFill(this, s, node, graph, paint)) continue;
      paint.setStrokeWidth(s.weight);
      paint.setStrokeMiter(node.strokeMiterLimit);
      paint.setStrokeCap(ck.StrokeCap[{ ROUND: 'Round', SQUARE: 'Square' }[s.cap ?? node.strokeCap] ?? 'Butt']);
      paint.setStrokeJoin(ck.StrokeJoin[{ ROUND: 'Round', BEVEL: 'Bevel' }[s.join ?? node.strokeJoin] ?? 'Miter']);
      if (primitive?.oval) canvas.drawOval(paths[0].getBounds(), paint);
      else if (primitive) canvas.drawRRect(ck.RRectXY(paths[0].getBounds(), primitive.rx, primitive.ry), paint);
      else for (const path of paths) canvas.drawPath(path, paint);
    }
    paint.delete();
  };
  return () => { renderer.renderShapeUncached = own; };
}

// The design tool fills a rounded box to its edge and draws the border over it as a line of twice its
// width, cut at the box, so the fill shows through at the outer edge of the corners. A browser
// (Chromium's BoxPainterBase and GraphicsContext::FillDRRect) lets the fill end in the middle of an
// opaque border and draws the border as a line of its own width. Below a border that lets the fill
// through it paints both square and cuts the corners from them once.
function corners(ck, renderer) {
  const own = renderer.renderShapeUncached;
  renderer.renderShapeUncached = function (canvas, node, graph) {
    const [s, more] = node.strokes.filter(v => v.visible), radii = ['topLeftRadius', 'topRightRadius', 'bottomRightRadius', 'bottomLeftRadius'];
    const round = node.independentCorners ? radii.some(k => node[k]) : node.cornerRadius > 0, fills = node.fills.filter(v => v.visible);
    const [t, r, b, l] = unders.get(node.id) ?? [];
    if (r && round && !s && fills.length && fills.every(v => v.type === 'SOLID')) {
      const corner = (k, by) => Math.max(0, (node.independentCorners ? node[k] : node.cornerRadius) - by);
      canvas.save();
      canvas.translate(l, t);
      own.call(this, canvas, { ...node, width: Math.max(0, node.width - l - r), height: Math.max(0, node.height - t - b), independentCorners: true,
        topLeftRadius: corner('topLeftRadius', Math.min(t, l)), topRightRadius: corner('topRightRadius', Math.min(t, r)), bottomRightRadius: corner('bottomRightRadius', Math.min(b, r)), bottomLeftRadius: corner('bottomLeftRadius', Math.min(b, l)) }, graph);
      canvas.restore();
      return;
    }
    if (!boxes.has(node.type) || !round || !s || more || s.align !== 'INSIDE' || s.dashPattern?.length || node.independentStrokeWeights ||
        (s.type && s.type !== 'SOLID') || fills.some(v => !/^(SOLID|IMAGE)$/.test(v.type))) return own.call(this, canvas, node, graph);
    // The box without its border, whose edge lies `inset` pixels further in.
    const box = inset => ({ ...node, strokes: [], strokeGeometry: [], width: Math.max(0, node.width - 2 * inset), height: Math.max(0, node.height - 2 * inset),
      ...Object.fromEntries(['cornerRadius', ...radii].map(k => [k, Math.max(0, node[k] - inset)])) });
    const paint = new ck.Paint(), alpha = s.opacity;
    paint.setAntiAlias(true);
    paint.setColor(ck.Color4f(s.color.r, s.color.g, s.color.b, alpha));
    canvas.save();
    if (alpha === 1 || !fills.length) {
      if (fills.some(v => v.type === 'IMAGE')) {
        // A picture keeps its size, so it is cut there instead.
        canvas.save();
        canvas.clipRRect(this.makeRRectWithSpread(node, -s.weight / 2), ck.ClipOp.Intersect, true);
        own.call(this, canvas, { ...box(0), independentCorners: false, cornerRadius: 0 }, graph);
        canvas.restore();
      } else {
        canvas.translate(s.weight / 2, s.weight / 2);
        own.call(this, canvas, box(s.weight / 2), graph);
        canvas.translate(-s.weight / 2, -s.weight / 2);
      }
      paint.setStyle(ck.PaintStyle.Stroke);
      paint.setStrokeWidth(s.weight);
      canvas.drawRRect(this.makeRRectWithSpread(node, -s.weight / 2), paint);
    } else {
      const ring = new ck.PathBuilder();
      ring.addRect(ck.LTRBRect(-1, -1, node.width + 1, node.height + 1));
      ring.addRRect(this.makeRRectWithSpread(node, -s.weight));
      ring.setFillType(ck.FillType.EvenOdd);
      const path = ring.detachAndDelete();
      canvas.clipRRect(this.makeRRect(node), ck.ClipOp.Intersect, true);
      canvas.saveLayer();
      own.call(this, canvas, { ...box(0), independentCorners: false, cornerRadius: 0 }, graph);
      canvas.drawPath(path, paint);
      canvas.restore();
      path.delete();
    }
    canvas.restore();
    paint.delete();
  };
  return () => { renderer.renderShapeUncached = own; };
}

// Small dots on a straight side stay on whole pixels, so the first and the last space or dot take what is left over:
// for each width and each rest of the length, how much the first and the last space and dot grow.
const leftOver = { 1: [[0, 0, 1, 0], [0, 0, 0, 0]], 2: [[-1, -1, 0, 0], [-1, 0, 0, 0], [0, 0, 0, 0], [1, 0, 0, 0]],
  3: [[0, 1, 1, 1], [-1, -1, 0, 0], [-1, 0, 0, 0], [0, 0, 0, 0], [1, 0, 0, 0], [1, 1, 0, 0]] };
function smallDots(length, wide) {
  const [first, last, start, end] = leftOver[wide][length % (2 * wide)], count = Math.round((length - first - last - start - end + wide) / (2 * wide));
  if (count < 2) return [[0, length]];
  return [[0, wide + start], ...Array.from({ length: count - 2 }, (_, i) => start + first + 2 * wide * (i + 1)).map(at => [at, at + wide]), [length - wide - end, length]];
}

// The design tool gives every side and every corner a whole number of dashes. A browser (Chromium's BoxBorderPainter and
// StyledStrokeData) draws a straight side as a line of its own, which begins and ends with a whole dash. At round
// corners it draws one line around the whole box, from the end of the first corner, and cuts it to the border.
function dashes(ck, renderer) {
  const own = renderer.renderShapeUncached;
  renderer.renderShapeUncached = function (canvas, node, graph) {
    const [s, more] = node.strokes.filter(v => v.visible);
    if (!boxes.has(node.type) || !s?.dashPattern?.length || more || s.align !== 'INSIDE' || s.type && s.type !== 'SOLID') return own.call(this, canvas, node, graph);
    const shown = node.independentStrokeWeights ? [node.borderTopWeight, node.borderRightWeight, node.borderBottomWeight, node.borderLeftWeight] : Array(4).fill(s.weight);
    // Only the dashes of a browser are drawn as it draws them. Any others are wrong, and the picture has to show them.
    const wanted = ['dashed', 'dotted'].map(kind => dashOf(kind, Math.max(...shown))).find(v => v.every((n, i) => Math.abs(n - s.dashPattern[i]) < 0.01));
    if (!wanted || s.dashPattern.length !== 2 || !wanted[0] && (s.cap ?? node.strokeCap) !== 'ROUND') return own.call(this, canvas, node, graph);
    own.call(this, canvas, { ...node, strokes: [], strokeGeometry: [] }, graph);
    // The browser lays the dashes out at the page's own size, and makes a part of the page larger or smaller after that.
    // The width of a border is a whole number of pixels there, and the saved one is a rounded part of it.
    const [across, down] = sizes.get(node.id) ?? [1, 1], natural = v => Math.round(v * 1e4) / 1e4, w = shown.map((v, i) => sizes.has(node.id) ? Math.round(v / (i % 2 ? across : down)) : v);
    const W = natural(node.width / across), H = natural(node.height / down), box = this.makeRRect(node).map((v, i) => natural(v / (i % 2 ? down : across))), set = [4, 6, 8, 10].map(i => box[i]),
      // Two round corners never take more than the side between them, which can have lost half a pixel.
      fit = Math.min(1, ...[W, H, W, H].map((side, i) => side / (set[i] + set[(i + 1) % 4] || 1))), q = set.map(v => v * fit), dots = wanted[0] === wanted[1], discs = !wanted[0];
    const paint = new ck.Paint();
    paint.setAntiAlias(true);
    paint.setStyle(ck.PaintStyle.Stroke);
    paint.setColor(ck.Color4f(s.color.r, s.color.g, s.color.b, 1));
    // The dashes of a line of this length, with the space between them that is nearest to the wanted one.
    const cut = (length, wide, closed) => {
      let dash = dots || discs ? wide : wide >= 3 ? 2 * wide : 3 * wide, space = dots || discs || wide >= 3 ? wide : 2 * wide;
      if (length <= 2 * dash) return discs ? [0, 2 * wide] : null;
      if (!discs && length <= 2 * dash + space) { const k = length / (2 * dash + space); return [dash * k, space * k]; }
      if (!dots) {
        const few = Math.floor((closed ? length : length + space) / (dash + space)), [a, b] = [few, few + 1].map(n => (length - n * dash) / (closed ? n : n - 1));
        space = b <= 0 || Math.abs(a - space) < Math.abs(b - space) ? a : b;
      }
      return discs ? [0, space + wide - 0.01] : [dash, space];
    };
    const draw = (line, length, wide, closed) => {
      const parts = cut(length, wide, closed), effect = parts && ck.PathEffect.MakeDash(parts, 0);
      paint.setStrokeCap(discs ? ck.StrokeCap.Round : ck.StrokeCap.Butt);
      paint.setPathEffect(effect);
      line();
      paint.setPathEffect(null);
      effect?.delete();
    };
    canvas.save();
    canvas.scale(across, down);
    if (s.opacity < 1) { const layer = new ck.Paint(); layer.setAlphaf(s.opacity); canvas.saveLayer(layer); layer.delete(); }
    const inner = Float32Array.from([w[3], w[0], W - w[1], H - w[2], ...q.flatMap((r, i) => [Math.max(0, r - w[i % 3 ? 1 : 3]), Math.max(0, r - w[i < 2 ? 0 : 2])])]);
    const curved = [0, 1, 2, 3].map(i => [i, (i + 1) % 4].some(c => inner[4 + 2 * c] > 0 && inner[5 + 2 * c] > 0)), even = w.every(v => v === w[0]);
    // At a round box, a pixel that an edge covers in part only counts when its middle is inside.
    if (q.some(r => r)) { canvas.clipRect(ck.LTRBRect(0, 0, W, H), ck.ClipOp.Intersect, false); canvas.clipRRect(box, ck.ClipOp.Intersect, true); canvas.clipRRect(inner, ck.ClipOp.Difference, true); }
    let around = false;
    for (const i of [0, 2, 3, 1]) if (w[i]) {
      const wide = w[i], flat = i % 2 === 0, length = Math.round(flat ? W : H);
      if (!curved[i]) {
        // How far in the line lies, and where it is on this side.
        const deep = [0, W, H, 0][i] + (i % 3 ? -wide / 2 : wide / 2), rect = (from, to) => flat ? ck.LTRBRect(from, deep - wide / 2, to, deep + wide / 2) : ck.LTRBRect(deep - wide / 2, from, deep + wide / 2, to);
        paint.setStrokeWidth(wide);
        if (dots && leftOver[wide]) {
          paint.setStyle(ck.PaintStyle.Fill);
          for (const [from, to] of smallDots(length, wide)) canvas.drawRect(rect(from, to), paint);
          paint.setStyle(ck.PaintStyle.Stroke);
        } else {
          const end = discs ? wide / 2 : 0;
          draw(() => flat ? canvas.drawLine(end, deep, W - end, deep, paint) : canvas.drawLine(deep, end, deep, H - end, paint), length, wide, false);
        }
        continue;
      }
      if (even && around) continue;
      around = true;
      const [t, r, b, l] = w.map(v => Math.floor(v / 2)), x = [q[0], W - q[1], W - q[2], q[3]], y = [q[0], q[1], H - q[2], H - q[3]], line = new ck.PathBuilder();
      line.moveTo(x[0], t);
      line.lineTo(x[1], t); line.conicTo(W - r, t, W - r, y[1], Math.SQRT1_2);
      line.lineTo(W - r, y[2]); line.conicTo(W - r, H - b, x[2], H - b, Math.SQRT1_2);
      line.lineTo(x[3], H - b); line.conicTo(l, H - b, l, y[3], Math.SQRT1_2);
      line.lineTo(l, y[0]); line.conicTo(l, t, x[0], t, Math.SQRT1_2);
      line.close();
      const path = line.detachAndDelete(), measure = new ck.ContourMeasureIter(path, true, 1), contour = measure.next(), all = Math.floor(contour.length());
      contour.delete();
      measure.delete();
      canvas.save();
      if (!even) {
        // Each side gets its own part of the box. Two sides meet on the line from the outer corner to the inner one.
        const far = Math.min(W / (w[1] && w[3] ? w[1] + w[3] : 2 * Math.max(w[1], w[3])), H / (w[0] && w[2] ? w[0] + w[2] : 2 * Math.max(w[0], w[2]))), part = new ck.PathBuilder(), corner = [[0, 0], [W, 0], [W, H], [0, H]], deep = [[w[3], w[0]], [-w[1], w[0]], [-w[1], -w[2]], [w[3], -w[2]]], n = (i + 1) % 4;
        part.addPolygon([...corner[i], ...corner[n], corner[n][0] + far * deep[n][0], corner[n][1] + far * deep[n][1], corner[i][0] + far * deep[i][0], corner[i][1] + far * deep[i][1]], true);
        const shape = part.detachAndDelete();
        canvas.clipPath(shape, ck.ClipOp.Intersect, true);
        shape.delete();
      }
      paint.setStrokeWidth(discs ? wide : 2.2 * Math.max(...w));
      draw(() => canvas.drawPath(path, paint), all, wide, true);
      canvas.restore();
      path.delete();
    }
    if (s.opacity < 1) canvas.restore();
    canvas.restore();
    paint.delete();
  };
  return () => { renderer.renderShapeUncached = own; };
}

/**
 * A PNG of `root`. `picture` says where the box of the captured element starts in the browser's
 * screenshot, how large the screenshot is, and what the page shows behind the element. Without it
 * the box fills the picture, on a transparent ground.
 */
export async function renderLayer(graph, root, picture) {
  const renderer = await headlessRenderer(), { ck } = renderer;
  renderer.nodePaths.clear();
  baselines.clear(); scales.clear(); unders.clear(); sizes.clear();
  renderer.invalidateAllPictures();
  const page = root.parentId;
  await renderer.prepareForExport(graph, page, [root.id]);
  const { x = 0, y = 0 } = picture ?? {};
  const width = picture?.w ?? Math.max(1, Math.ceil(root.width - 0.001)), height = picture?.h ?? Math.max(1, Math.ceil(root.height - 0.001));
  graph.updateNode(page, { childIds: [root.id] });
  graph.updateNode(root.id, { x, y });
  snap(graph, renderer, root, { x: 0, y: 0 }, { x: 0, y: 0 }, picture);
  const pixels = ck.Malloc(Uint8Array, width * height * 4);
  const surface = ck.MakeRasterDirectSurface({ width, height, alphaType: ck.AlphaType.Premul,
    colorType: ck.ColorType.RGBA_8888, colorSpace: ck.ColorSpace.SRGB }, pixels, width * 4);
  try {
    const canvas = surface.getCanvas();
    canvas.clear(ck.TRANSPARENT);
    // Shadows are mixed with what lies under them in whole steps of colour, so they are drawn on
    // the same ground as in the browser: its picture of the page without the element.
    const ground = picture?.backdrop && ck.MakeImageFromEncoded(Buffer.from(picture.backdrop, 'base64'));
    if (ground) { canvas.drawImage(ground, 0, 0); ground.delete(); }
    paragraphs(ck, canvas);
    const restore = picture ? outlines(ck, canvas, renderer, picture.fonts) : () => {};
    const plain = lines(ck, renderer), back = corners(ck, renderer), even = dashes(ck, renderer);
    try { renderer.renderSceneToCanvas(canvas, graph, page); } finally { even(); back(); plain(); restore(); }
    surface.flush();
    const image = surface.makeImageSnapshot();
    try { return Buffer.from(image.encodeToBytes()).toString('base64'); } finally { image.delete(); }
  } finally {
    surface.delete();
    ck.Free(pixels);
  }
}
