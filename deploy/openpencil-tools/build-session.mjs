import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { build } from 'esbuild';

// Replace the one dynamic compiler shared by render, replace_node and patch
// operations in the worker only. Leave the pinned editor build untouched.
const markup = {
  name: 'drawing-markup',
  setup(builder) {
    // The native reader has the page's dependency closure before it builds
    // any layers. Only the room has a shared-state budget. Ordinary file
    // tools and the visual editor must still be able to open a larger page.
    builder.onLoad({ filter: /\/fig\/dist\/index\.js$/ }, ({ path }) => {
      const source = readFileSync(path, 'utf8');
      const point = 'const { contentIds, ancestorIds } = reader.dependencyClosure;';
      if (source.split(point).length !== 2) throw Error('Unexpected drawing page reader.');
      return { contents: source.replace(point, point + `
        if (process.argv.includes('--room') && contentIds.size > 131072)
          throw Object.assign(Error('Drawing too large.'), { code: 'ROOM_TOO_LARGE' });
      `) };
    });
    builder.onLoad({ filter: /\/design-jsx\/dist\/chunks\/fields\.js$/ }, ({ path }) => {
      const source = readFileSync(path, 'utf8');
      const component = /function buildComponent\(jsxString, warnings = \[\]\) \{[\s\S]*?\n\}/;
      if (!component.exec(source)?.[0].includes('new Function(')) throw Error('Unexpected design markup compiler.');
      return { contents: source.replace(component, `
        import { drawingElement } from '../../../mcp/markup.mjs';
        function buildComponent(source, warnings = []) {
          const body = transformDesignJSXExpression(stripHTMLComments(source).trim());
          const program = parse(body, { ecmaVersion: 'latest', allowReturnOutsideFunction: true });
          return () => drawingElement(program, warnings);
        }
        buildComponent.declarative = true;
      `) };
    });
  },
};

const [, , entry, outfile] = process.argv;
// The CommonJS entry includes css-tree's tables statically. Its ESM entry
// looks for them relative to import.meta.url, which changes when bundled.
const css = createRequire(import.meta.url).resolve('css-tree', { paths: ['./packages/dom-css'] });
await build({
  entryPoints: ['packages/mcp/' + entry + '.mjs'], outfile,
  loader: { '.kiwi':'text' }, bundle: true, platform: 'node', format: 'esm', target: 'node22', minify: true,
  define: { STUDIO_BUNDLED_WORKER: 'true' }, alias: { 'css-tree': css },
  logOverride: { 'ignored-bare-import': 'silent' },
  banner: { js: '#!/usr/bin/env node\nimport { createRequire as nodeRequire } from "node:module"; const require = nodeRequire(import.meta.url);' },
  plugins: entry === 'ui-organize' ? [] : [markup],
});
