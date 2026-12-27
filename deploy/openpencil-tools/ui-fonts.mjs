// Text is measured and drawn in the font files that the managed preview loaded, before any font that
// the editor bundles or a provider would serve. Nothing here reaches the network.
import { fontManager, sfntFont } from '@open-pencil/core/text';
import { parseFontStyle } from '@open-pencil/scene-graph/font-style';

const input = await Bun.file('arguments.json').json();
const { Capture } = input.Jobs?.[0] ?? input;
const fonts = Capture?.fonts || [];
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
fontManager.setHostFontLoader(async (family, style) => {
  const face = pick(family, style)[0];
  if (!face) return null;
  if (!decoded.has(face.data)) decoded.set(face.data, sfntFont(new Uint8Array(Buffer.from(face.data, 'base64')).buffer));
  return decoded.get(face.data);
});

/** Whether the page has its own italic letters for a family. A family that it did not load is left to the editor. */
export const hasItalic = family => {
  const faces = fonts.filter(face => face.family.toLowerCase() === family.toLowerCase());
  return !faces.length || faces.some(face => /^(italic|oblique)/.test(face.style));
};
