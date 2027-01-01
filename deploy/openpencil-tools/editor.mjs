import { ALL_TOOLS, toolJSONSchema } from '@open-pencil/core/tools';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { SceneGraph } from '@open-pencil/scene-graph';
import { createToolDescriptors } from './dist/tools.mjs';
import { makePencilHandler, maxDocument, maxImport, runFontInspection, runPinnedTool } from './adapter.mjs';
import { keepDrawings } from './drawings.mjs';

const core = new Map(ALL_TOOLS.map((tool) => [tool.name, tool]));
const definitions = createToolDescriptors(false).flatMap((descriptor) => {
  const tool = core.get(descriptor.name);
  if (!tool || tool.execution.mutation === 'view') return [];
  return [{ ...descriptor, inputSchema: toolJSONSchema(tool.input, { errorMode: 'ignore' }) }];
});
const drawings = keepDrawings();
const fetch = makePencilHandler(definitions, runPinnedTool, runFontInspection, drawings.run);

if (process.argv.includes('--verify')) {
  const { verifyImport } = await import('./ui-verify.mjs');
  async function verifyRequest(input, document) {
    const request = new FormData();
    request.set('request', JSON.stringify(input));
    if (document) request.set('document', document, 'document.fig');
    const response = await fetch(new Request('http://127.0.0.1/tool', { method: 'POST', body: request }));
    if (!response.ok) throw new Error(await response.text());
    return response.formData();
  }
  const tools = JSON.parse((await verifyRequest({ operation: 'list' })).get('result'));
  if (!tools.some(({ name, effect }) => name === 'list_pages' && effect === 'read') ||
      !tools.some(({ name, effect }) => name === 'create_page' && effect === 'write') ||
      tools.some(({ name }) => ['eval', 'open_file', 'save_file'].includes(name))) process.exit(1);
  const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig', new SceneGraph());
  const edit = await verifyRequest({
    operation: 'call', tool: 'create_page', arguments: { name: 'Verified page' }, canSave: true,
  }, new Blob([data]));
  const edited = edit.get('document');
  if (!(edited instanceof File)) process.exit(1);
  const read = await verifyRequest({ operation: 'call', tool: 'list_pages', arguments: {} }, edited);
  const result = JSON.parse(read.get('result'));
  if (!result.pages?.some(({ name }) => name === 'Verified page')) process.exit(1);
  const graph = new SceneGraph();
  const page = graph.getPages()[0];
  graph.createNode('TEXT', page.id, { text: 'Bundled face', fontFamily: 'Inter' });
  graph.createNode('TEXT', page.id, { text: 'Missing face', fontFamily: 'Example Missing Sans' });
  graph.createNode('TEXT', graph.addPage('Other page').id, { text: 'Other face', fontFamily: 'Example Missing Serif' });
  const withFonts = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig', graph, { renderThumbnail: false });
  const fonts = JSON.parse((await verifyRequest({ operation: 'inspect_fonts' }, new Blob([withFonts.data]))).get('result'));
  if (JSON.stringify(fonts) !== JSON.stringify(['Example Missing Sans', 'Example Missing Serif'])) {
    throw new Error(`The font inspection reported ${JSON.stringify(fonts)}.`);
  }
  await verifyImport(verifyRequest);
  const { verifyOpenDrawing } = await import('./ui-open-verify.mjs');
  await verifyOpenDrawing(verifyRequest, drawings.close);
  drawings.close();
  const { verifyDrawingReader } = await import('./ui-read-verify.mjs');
  await verifyDrawingReader();
  console.log('The pinned OpenPencil document tools edited and reopened a design.');
} else {
  const server = Bun.serve({
    port: 8081, idleTimeout: 60, maxRequestBodySize: maxDocument + maxImport + 128 * 1024,
    fetch: (request, server) => new URL(request.url).pathname === '/health' && request.method === 'GET'
      ? new Response(null, { status: 204 }) : fetch(request, server),
  });
  const editor = Bun.spawn(['/usr/bin/caddy', 'run', '--config', '/etc/caddy/editor.json'], {
    stdout: 'inherit', stderr: 'inherit',
  });
  process.on('SIGTERM', () => editor.kill('SIGTERM'));
  process.on('SIGINT', () => editor.kill('SIGINT'));
  const status = await editor.exited;
  server.stop(true);
  process.exit(status);
}
