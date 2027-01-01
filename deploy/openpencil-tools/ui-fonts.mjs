import { setCanvasKitLocator } from "@open-pencil/core/canvaskit";
// Text is measured and drawn in the font files that the managed preview loaded, before any font that
// the editor bundles or a provider would serve. Nothing here reaches the network.
import { collectGraphFontKeys, fontManager, prepareGraphFonts, sfntFont, textFontFace } from '@open-pencil/core/text';
import { BundledFonts } from '../core/dist/text/font/bundled.js';
import { parseFontStyle } from '@open-pencil/scene-graph/font-style';

// An entry with `from` stands behind the font of its family: it has characters which that font lacks. With `base`,
// the page did not load the family, and the entry is the font of the machine that the browser used for it.
let fonts = [], behind = [];
const styled = (family, weight, italic) => behind.filter(f => f.family.toLowerCase() === family.toLowerCase() && Number(f.weight) === weight && (f.style === 'italic') === italic);
const based = (family, weight, italic) => styled(family, weight, italic).find(f => f.base);
const decoded = new Map();

// The file whose descriptors fit best: the slant first, then a weight range that holds the weight.
function pick(family, style) {
  const { weight, italic } = parseFontStyle(style);
  const distance = face => {
    const [min, max = min] = String(face.weight).replace('normal', '400').replace('bold', '700').split(/\s+/).map(Number);
    return (/^(italic|oblique)/.test(face.style) === italic ? 0 : 1000) + Math.max(min - weight, weight - max, 0);
  };
  return fonts.filter(face => face.family.toLowerCase() === family.toLowerCase())
    .sort((a, b) => distance(a) - distance(b));
}

const decode = face => {
  if (!decoded.has(face.data)) decoded.set(face.data, sfntFont(new Uint8Array(Buffer.from(face.data, 'base64')).buffer));
  return decoded.get(face.data);
};
async function loadFont(family, style) {
  const { weight, italic } = parseFontStyle(style), face = pick(family, style)[0] ?? based(family, weight, italic);
  if (!face) return null;
  // The browser looks for a character in the other files of the family, then in the next font. The tool does so
  // too for the files that an earlier file of the same style is replaced by, in this order.
  const like = faces => faces.filter(f => f.weight === faces[0]?.weight && f.style === faces[0].style), others = styled(family, weight, italic);
  const more = [...like(pick(family, style)), ...others.flatMap(f => f.data ? [f] : like(pick(f.from, style)))].filter(f => f.data !== face.data);
  for (const data of new Set(await Promise.all(more.map(decode)))) fontManager.registerAndCache(family, style, data, 'fallback');
  return decode(face);
}

/** Whether this process has drawn or measured text. The fonts stay, so it must not draw for another capture. */
export let fontsUsed = false;

export async function useFonts(faces) {
  if (fontsUsed) return;
  fontsUsed = true;
  fonts = (faces || []).filter(face => !face.from);
  behind = (faces || []).filter(face => face.from);
  fontManager.setOnlineFontProviders({});
  fontManager.setWebFontFetch(async () => new Response(null, { status: 404 }));
  fontManager.setHostFontLoader(loadFont);
  // A family that the page did not load is drawn in another font, which lacks these characters too.
  for (const [i, face] of behind.entries()) if (face.data && !based(face.family, Number(face.weight), face.style === 'italic') && !fonts.some(f => f.family.toLowerCase() === face.family.toLowerCase())) {
    const name = `${face.from} behind ${face.family} ${i}`;
    fontManager.registerAndCache(name, 'Regular', await decode(face), 'fallback');
    fontManager.setCJKFallbackFamily(name);
  }
}

/** Whether the page has its own italic letters for a family. A family that it did not load is left to the editor. */
export const hasItalic = family => {
  const faces = fonts.filter(face => face.family.toLowerCase() === family.toLowerCase());
  return !faces.length || faces.some(face => /^(italic|oblique)/.test(face.style));
};

// The editor opens the file without the preview's fonts. Its own copy of the same
// family can be wider. Register that copy separately so the picture still uses the page's font.
const bundled = new BundledFonts(), files = new Map();
const editorFamily = family => 'OpenPencil layout ' + family;

export async function prepareTextMetrics(graph, ids, renderer) {
  await prepareGraphFonts(graph, ids);
  for (const [family, style] of collectGraphFontKeys(graph, ids)) {
    const path = bundled.file(family, style);
    if (!path || fontManager.isStyleLoaded(editorFamily(family), style)) continue;
    if (!files.has(path)) files.set(path, await bundled.fetch(path));
    fontManager.registerAndCache(editorFamily(family), style, files.get(path), 'bundled');
  }

  function measure(node) {
    const paragraph = renderer.buildParagraph(node, undefined, { halfLeading: true });
    try {
      const lines = paragraph.getLineMetrics().length;
      // Measure the longest explicit line without any extra breaks at the box edge.
      paragraph.layout(1e6);
      return { lines, width: paragraph.getLongestLine() };
    } finally { paragraph.delete(); }
  }

  return node => {
    const page = measure(node);
    const { family, style } = textFontFace(node);
    const editor = bundled.file(family, style) ? measure({ ...node, fontFamily: editorFamily(family) }) : page;
    return { width: Math.ceil(Math.max(editor.width, page.width)), pageWidth: page.width, lines: editor.lines, pageLines: page.lines };
  };
}

// The runner archive carries its own fonts and WebAssembly binaries.
if (typeof STUDIO_BUNDLED_WORKER !== 'undefined' && STUDIO_BUNDLED_WORKER) {
  setCanvasKitLocator(file => new URL(file, import.meta.url).href);
  fontManager.setBundledFontLocator(file => new URL('./assets/' + file, import.meta.url).href);
}
