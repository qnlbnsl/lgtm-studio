// One runner process owns a single .fig graph. Each call has a private view.
// The runner keeps the last accepted snapshot and discards a failed worker.
import { setCanvasKitLocator } from '@open-pencil/core/canvaskit';
import { fontManager } from '@open-pencil/core/text';
import { createInterface } from 'node:readline';
import { FigmaAPI, flushPendingLayout } from '@open-pencil/core/figma-api';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { ALL_TOOLS, parseToolArgs } from '@open-pencil/core/tools';

// Saving a drawing containing text can initialize the renderer even for
// a page-only edit. Load its binaries and typefaces from this release.
fontManager.setOnlineFontProviders({});
process.env.OPENPENCIL_FONT_DIRS = '';
if (typeof STUDIO_BUNDLED_WORKER !== 'undefined' && STUDIO_BUNDLED_WORKER) {
  setCanvasKitLocator(file => new URL(file, import.meta.url).href);
  fontManager.setBundledFontLocator(file => new URL('./assets/' + file, import.meta.url).href);
}

const maxDocument = 64 * 1024 * 1024;
const maxEncoded = 4 * Math.ceil(maxDocument / 3);
const maxResult = 48 * 1024;
const maxRequest = maxResult + 1024;
const io = new IORegistry(BUILTIN_IO_FORMATS);

// A document capability alone is insufficient. Only these operations have been
// reviewed for running without scripts, external assets, font loading or a host.
const allowed = {
  none: ['list_pages', 'get_current_page', 'get_page_tree', 'get_node', 'get_bounds', 'get_selection'],
  document: ['create_page', 'create_shape', 'delete_nodes'],
  properties: ['update_node', 'set_fill', 'set_stroke', 'set_radius'],
};
const tools = new Map();
for (const [mutation, names] of Object.entries(allowed)) {
  const write = mutation === 'document' || mutation === 'properties';
  for (const name of names) {
    const tool = ALL_TOOLS.find(t => t.name === name);
    if (tool?.availability === 'default' && tool.execution.mutation === mutation &&
        tool.capabilities.length === 1 && tool.capabilities[0] === (write ? 'document:write' : 'document:read')) {
      tools.set(name, { tool, write });
    }
  }
}

let graph;
let pending;
const isObject = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const invalid = { error: 'Invalid OpenPencil request.' };

async function open(document) {
  if (graph || pending || typeof document !== 'string' || !document.length || document.length > maxEncoded) return invalid;
  const bytes = Buffer.from(document, 'base64');
  if (bytes.length > maxDocument || bytes.toString('base64') !== document) return invalid;
  // Inspect the requested tool before decoding a large document. The service
  // may need to hand this call to the existing adapter instead.
  pending = bytes;
  return { result: { opened: true } };
}

function needsFonts(name, args) {
  return (name === 'create_shape' && args.type === 'TEXT') ||
    (name === 'update_node' && ['text', 'text_direction', 'font_size', 'font_weight'].some(k => k in args));
}

async function call({ actor, tool: name, arguments: args, canSave }) {
  const entry = tools.get(name);
  if (!entry) return { error: 'unsupported' };
  if ((!graph && !pending) || typeof actor !== 'string' || !actor.trim() || !isObject(args) || typeof canSave !== 'boolean') return invalid;
  const { tool, write } = entry;
  if (write && !canSave) return { error: 'OpenPencil edit permission required.' };
  if (needsFonts(name, args)) return { error: 'unsupported' };
  // Validate even before looking up a layer. Upstream also validates on execute.
  const parsed = parseToolArgs(name, tool.input, args);
  if (pending) {
    const bytes = pending;
    pending = undefined;
    graph = await readFigFile(new Blob([bytes]), { populate: 'all' });
  }
  if (name === 'create_shape' && parsed.parent_id && !graph.getNode(parsed.parent_id)) {
    return { error: 'Parent layer not found.' };
  }
  if (name === 'delete_nodes' && parsed.ids.some(id => id === graph.rootId || graph.getNode(id)?.type === 'CANVAS')) {
    return { error: 'A session cannot delete a page.' };
  }
  // The server excludes view mutations. A fresh facade keeps each call's
  // selection and proxy cache private without accumulating inactive actors.
  const active = graph;
  const figma = new FigmaAPI(active, { fetch() { throw Error('Network access disabled.'); } });
  // A tool can throw after a partial edit. Only a complete export makes this
  // graph available for another call, even if the runner has queued one.
  if (write) graph = undefined;
  const result = await tool.execute(figma, args);
  if (typeof result?.error === 'string') return { error: result.error.slice(0, 512) };
  if (result === undefined || Buffer.byteLength(JSON.stringify(result)) > maxResult) {
    return { error: 'OpenPencil tool result too large.' };
  }
  if (!write) return { result };

  flushPendingLayout(active); // Sync changed components before computing layout.
  const { data } = await io.writeDocument('fig', active, { renderThumbnail: false });
  if (data.byteLength > maxDocument) return { error: 'OpenPencil document too large.' };
  const document = Buffer.from(data).toString('base64');
  graph = active;
  return { result, document };
}

async function handle(line) {
  try {
    const size = Buffer.byteLength(line);
    if (size > maxEncoded + 1024) return invalid;
    const request = JSON.parse(line);
    if (request?.op === 'open') return await open(request.document);
    if (request?.op !== 'call' || size > maxRequest) return invalid;
    return await call(request);
  } catch {
    return { error: 'OpenPencil could not process this request.' };
  }
}

// Complete the export and drain the response before starting the next edit.
for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
  const response = JSON.stringify(await handle(line)) + '\n';
  await new Promise((resolve, reject) => process.stdout.write(response, err => err ? reject(err) : resolve()));
}
