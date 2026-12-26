// Draws one layer the way a browser paints an element, for the comparison with its screenshot.
// The export tool trims the picture to its ink and draws it at twice its size, so the content moves
// and the letters blur. Here the picture is the browser's: the same pixels around the same box.
import { headlessRenderer, initCanvasKit } from '@open-pencil/core/io/formats/raster';
import { shapeText } from '../core/dist/canvas/text/shape.js';

const boxes = new Set(['FRAME', 'COMPONENT', 'INSTANCE', 'RECTANGLE']);

// A browser moves the edges of every box to whole pixels before it paints, and keeps the letters'
// baseline on one. A design tool keeps fractions and blurs the edges instead. The layers get the
// browser's positions here, in the copy that is drawn; the document and its placement check keep
// the fractions. No edge moves by more than half a pixel.
function snap(graph, renderer, node, at, painted, fonts) {
  const x = at.x + node.x, y = at.y + node.y;
  if (node.type === 'TEXT') {
    // Every line gets its own pixel row, so the lines of a paragraph are placed one by one.
    const lines = node.styleRuns.length ? [node.text] : node.text.split('\n');
    const height = node.lineHeight?.unit === 'PIXELS' ? node.lineHeight.value : node.lineHeight ?? node.height / lines.length;
    const { id, ...like } = node;
    // The design tool puts half of the letter spacing before the first letter, and the browser none.
    const start = x - painted.x - (node.letterSpacing?.value ?? node.letterSpacing ?? 0) / 2;
    lines.forEach((text, i) => {
      const layer = i ? graph.createNode('TEXT', node.parentId, { ...like, childIds: [] }) : node;
      graph.updateNode(layer.id, { text, x: start, y: row(renderer, node, y + i * height, height, fonts) - painted.y, height });
    });
  } else if (boxes.has(node.type) && !node.rotation) {
    const left = Math.round(x), top = Math.round(y);
    const width = Math.round(x + node.width) - left, height = Math.round(y + node.height) - top;
    const children = graph.getChildren(node.id), kept = children.map(n => ({ x: n.x, y: n.y }));
    graph.updateNode(node.id, { x: left - painted.x, y: top - painted.y, width: Math.max(width, node.width ? 1 : 0), height: Math.max(height, node.height ? 1 : 0) });
    children.forEach((child, i) => { child.x = kept[i].x; child.y = kept[i].y; snap(graph, renderer, child, { x, y }, { x: left, y: top }, fonts); });
  }
}

const fontKey = node => [node.fontFamily, node.fontWeight, node.italic ? 'italic' : 'normal', node.fontSize].join('|');

// The whole pixel at which a line of text starts, so that its baseline is on the browser's row. A
// browser takes whole numbers for the ascent and the descent of the font before it centres them in
// the line, and the capture records them. The design tool rounds the baseline inside the box.
function row(renderer, node, top, height, fonts) {
  const line = renderer.buildParagraph({ ...node, text: 'x', styleRuns: [], lineHeight: null, textAutoResize: 'WIDTH_AND_HEIGHT' });
  try {
    line.layout(1e6);
    const metrics = line.getLineMetrics()[0], up = Math.abs(metrics.ascent), down = Math.abs(metrics.descent);
    const [a, d] = fonts?.[fontKey(node)] ?? [Math.round(up), Math.round(down)];
    return Math.round(top + (height - a - d) / 2 + a) - Math.round((height - up - down) / 2 + up);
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

// The capture asks the browser for letters with their own shapes, not fitted to the pixels. Chromium
// then paints the outline of each letter, at a quarter of a pixel and on a whole row. The
// paragraph always fits its letters, so the outlines are painted here in the same way.
function outlines(ck, canvas, renderer) {
  const own = renderer.renderText;
  renderer.renderText = function (target, node, fill) {
    const m = target.getTotalMatrix(), solid = !fill || fill.type === 'SOLID';
    const text = target === canvas && solid && m[0] === 1 && m[4] === 1 && !m[1] && !m[3] && !node.styleRuns.length
      ? shapeText(ck, renderer.fontProvider, node) : null;
    if (!text?.glyphs.length || text.glyphs.some(g => !g.commands || g.emojiCodePoints)) return own.call(this, target, node, fill);
    const paint = renderer.fillPaint.copy(), [r, g, b, alpha] = paint.getColor();
    paint.setColor(ck.Color4f(r, g, b, 1));
    paint.setAntiAlias(true);
    const unit = v => Math.round(v * 64) / 64;
    const placed = text.glyphs.map(glyph => ({ ...glyph, x: Math.floor((glyph.x + m[2]) * 4 + 0.5) / 4, y: Math.round(glyph.y + m[5]) }));
    const size = Math.max(...placed.map(p => p.fontSize)), xs = placed.map(p => p.x), ys = placed.map(p => p.y);
    const left = Math.floor(Math.min(...xs) - size), top = Math.floor(Math.min(...ys) - 2 * size);
    const width = Math.min(8192, Math.ceil(Math.max(...xs) + 2 * size) - left), height = Math.min(8192, Math.ceil(Math.max(...ys) + size) - top);
    const values = table('covered', Math.round(r * 255), Math.round(g * 255), Math.round(b * 255));
    layer(ck, target, { left, top, width, height }, sheet => {
      for (const { x, y, commands } of placed) {
        const path = new ck.PathBuilder();
        for (const c of commands) {
          if (c.type === 'M') path.moveTo(x + unit(c.x), y + unit(c.y));
          else if (c.type === 'L') path.lineTo(x + unit(c.x), y + unit(c.y));
          else if (c.type === 'Q') path.quadTo(x + unit(c.x1), y + unit(c.y1), x + unit(c.x), y + unit(c.y));
          else if (c.type === 'C') path.cubicTo(x + unit(c.x1), y + unit(c.y1), x + unit(c.x2), y + unit(c.y2), x + unit(c.x), y + unit(c.y));
          else path.close();
        }
        const shape = path.detachAndDelete();
        sheet.drawPath(shape, paint);
        shape.delete();
      }
    }, (data, o) => Math.round(values[data[o + 3]] * alpha));
    paint.delete();
    if (node.textDecoration && node.textDecoration !== 'NONE') {
      // Everything of the text but its letters. The browser draws the line on whole rows.
      const { drawParagraph, drawRect } = canvas, down = m[5];
      canvas.drawParagraph = () => {};
      canvas.drawRect = ([l, t, r, b], paint) => {
        const top = Math.round(t + down) - down;
        drawRect.call(canvas, ck.LTRBRect(l, top, r, top + Math.max(1, Math.round(b - t))), paint);
      };
      try { own.call(this, target, node, fill); } finally { Object.assign(canvas, { drawParagraph, drawRect }); }
    }
  };
  return () => { renderer.renderText = own; };
}

/**
 * A transparent PNG of `root`. `picture` says where the box of the captured element starts in the
 * browser's screenshot, and how large the screenshot is; without it the box fills the picture.
 */
export async function renderLayer(graph, root, picture) {
  const ck = await initCanvasKit(), renderer = await headlessRenderer();
  renderer.nodePaths.clear();
  renderer.invalidateAllPictures();
  const page = root.parentId;
  await renderer.prepareForExport(graph, page, [root.id]);
  const { x = 0, y = 0 } = picture ?? {};
  const width = picture?.w ?? Math.max(1, Math.ceil(root.width - 0.001)), height = picture?.h ?? Math.max(1, Math.ceil(root.height - 0.001));
  graph.updateNode(page, { childIds: [root.id] });
  graph.updateNode(root.id, { x, y });
  snap(graph, renderer, root, { x: 0, y: 0 }, { x: 0, y: 0 }, picture?.fonts);
  const pixels = ck.Malloc(Uint8Array, width * height * 4);
  const surface = ck.MakeRasterDirectSurface({ width, height, alphaType: ck.AlphaType.Premul,
    colorType: ck.ColorType.RGBA_8888, colorSpace: ck.ColorSpace.SRGB }, pixels, width * 4);
  try {
    const canvas = surface.getCanvas();
    canvas.clear(ck.TRANSPARENT);
    paragraphs(ck, canvas);
    const restore = picture ? outlines(ck, canvas, renderer) : () => {};
    try { renderer.renderSceneToCanvas(canvas, graph, page); } finally { restore(); }
    surface.flush();
    const image = surface.makeImageSnapshot();
    try { return Buffer.from(image.encodeToBytes()).toString('base64'); } finally { image.delete(); }
  } finally {
    surface.delete();
    ck.Free(pixels);
  }
}
