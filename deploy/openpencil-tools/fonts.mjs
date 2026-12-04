import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { DocumentFontUses, fontManager } from '@open-pencil/core/text';

const file = Bun.file(process.argv[2]);
fontManager.setOnlineFontProviders({});
fontManager.setWebFontFetch(async () => new Response(null, { status: 404 }));

// Inspection needs the text on every page. For Pencil files only, the reader resolves
// embedded fonts and skips external assets and icons.
const { graph } = file.name.endsWith('.fig')
  ? { graph: await readFigFile(file, { populate: 'all' }) }
  : await new IORegistry(BUILTIN_IO_FORMATS).readDocument(
    { name: file.name, data: new Uint8Array(await file.arrayBuffer()) },
    { icons: { icons: async () => new Map() } },
  );

const fonts = new DocumentFontUses(graph, graph.getPages(true).map((page) => page.id));
const checked = new Set();
for (const { family, style } of fonts.status().faces) {
  const key = JSON.stringify([family, style]);
  if (checked.has(key)) continue;
  checked.add(key);
  await fontManager.loadFont(family, style);
}
console.log(JSON.stringify([...new Set(fonts.status().issues.map(({ family }) => family))]));
