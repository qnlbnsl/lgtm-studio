// Text is measured and drawn in the font files that the managed preview loaded, before any font that
// the editor bundles or a provider would serve. Nothing here reaches the network.
import { fontManager, sfntFont } from '@open-pencil/core/text';
import { parseFontStyle } from '@open-pencil/scene-graph/font-style';

const input = await Bun.file('arguments.json').json();
const { Capture } = input.Jobs?.[0] ?? input;
// An entry with `from` stands behind the font of its family: it has characters which that font lacks. With `base`,
// the page did not load the family, and the entry is the font of the machine that the browser used for it.
const fonts = (Capture?.fonts || []).filter(face => !face.from), behind = (Capture?.fonts || []).filter(face => face.from);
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

fontManager.setOnlineFontProviders({});
fontManager.setWebFontFetch(async () => new Response(null, { status: 404 }));
const decode = face => {
  if (!decoded.has(face.data)) decoded.set(face.data, sfntFont(new Uint8Array(Buffer.from(face.data, 'base64')).buffer));
  return decoded.get(face.data);
};
fontManager.setHostFontLoader(async (family, style) => {
  const { weight, italic } = parseFontStyle(style), face = pick(family, style)[0] ?? based(family, weight, italic);
  if (!face) return null;
  // The browser looks for a character in the other files of the family, then in the next font. The tool does so
  // too for the files that an earlier file of the same style is replaced by, in this order.
  const like = faces => faces.filter(f => f.weight === faces[0]?.weight && f.style === faces[0].style), others = styled(family, weight, italic);
  const more = [...like(pick(family, style)), ...others.flatMap(f => f.data ? [f] : like(pick(f.from, style)))].filter(f => f.data !== face.data);
  for (const data of new Set(await Promise.all(more.map(decode)))) fontManager.registerAndCache(family, style, data, 'fallback');
  return decode(face);
});
// A family that the page did not load is drawn in another font, which lacks these characters too.
for (const [i, face] of behind.entries()) if (face.data && !based(face.family, Number(face.weight), face.style === 'italic') && !fonts.some(f => f.family.toLowerCase() === face.family.toLowerCase())) {
  const name = `${face.from} behind ${face.family} ${i}`;
  fontManager.registerAndCache(name, 'Regular', await decode(face), 'fallback');
  fontManager.setCJKFallbackFamily(name);
}

/** Whether the page has its own italic letters for a family. A family that it did not load is left to the editor. */
export const hasItalic = family => {
  const faces = fonts.filter(face => face.family.toLowerCase() === family.toLowerCase());
  return !faces.length || faces.some(face => /^(italic|oblique)/.test(face.style));
};
