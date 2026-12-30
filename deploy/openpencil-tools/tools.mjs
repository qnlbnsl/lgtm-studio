// The caller owns the graph, serializes calls and handles persistence or rollback.
import { getCanvasKit, setCanvasKitLocator } from '@open-pencil/core/canvaskit';
import { FigmaAPI, flushPendingLayout } from '@open-pencil/core/figma-api';
import { createCanvasKitRasterCodec, headlessRenderNodes, measureDocumentText,
  measureTextHeadlessly } from '@open-pencil/core/io/formats/raster';
import { sizeAutoResizingText } from '@open-pencil/core/layout';
import { fontManager, prepareGraphFonts } from '@open-pencil/core/text';
import { ALL_TOOLS, isToolExposed, parseToolArgs, toolChangesDocument } from '@open-pencil/core/tools';
import { buildComponent } from '@open-pencil/design-jsx';
import { collectSceneMutation } from '@open-pencil/scene-graph/mutation-impact';

const offline = async () => { throw Error('Network access disabled.'); };
fontManager.setOnlineFontProviders({});
fontManager.setWebFontFetch(offline);
if (typeof STUDIO_BUNDLED_WORKER !== 'undefined' && STUDIO_BUNDLED_WORKER) {
  setCanvasKitLocator(file => new URL(file, import.meta.url).href);
  fontManager.setBundledFontLocator(file => new URL('./assets/' + file, import.meta.url).href);
}

// Match the adapter's default document-only Model Context Protocol tools.
const tools = new Map(ALL_TOOLS.filter(t => isToolExposed(t, 'mcp') &&
  t.availability === 'default' && t.execution.mutation !== 'view' && t.capabilities.length &&
  t.capabilities.every(c => c === 'document:read' || c === 'document:write'))
  .map(t => [t.name, t]));
const measured = new WeakSet();
const refuse = error => ({ error, changed: false });

async function facade(graph) {
  if (!measured.has(graph)) {
    await measureDocumentText(graph);
    measured.add(graph);
  }
  const renderer = await measureTextHeadlessly();
  renderer.nodePaths.clear();
  renderer.invalidateAllPictures();
  const figma = new FigmaAPI(graph, { fetch: offline });
  figma.icons = { icons: async () => new Map() };
  figma.setRenderer(renderer);
  figma.rasterCodec = createCanvasKitRasterCodec(await getCanvasKit());
  figma.exportImage = (ids, options) =>
    headlessRenderNodes(graph, options.pageId ?? figma.currentPageId, ids, options);
  return figma;
}

// On an error after write dispatch, changed means a partial edit is possible.
export async function runTool(graph, { tool: name, arguments: args, canSave }) {
  const tool = tools.get(name);
  if (!tool) return refuse('unsupported');
  const changed = toolChangesDocument(tool);
  if (changed && canSave !== true) return refuse('OpenPencil edit permission required.');
  if (!args || typeof args !== 'object' || Array.isArray(args) || Object.hasOwn(args, 'path') && name.startsWith('export_')) {
    return refuse('Invalid OpenPencil arguments.');
  }
  if (!buildComponent.declarative && ['render', 'replace_node', 'apply_patch', 'preview_patch'].includes(name)) {
    return refuse('The drawing renderer is unavailable.');
  }
  let parsed;
  try { parsed = parseToolArgs(name, tool.input, args); }
  catch { return refuse('Invalid arguments for ' + name + '.'); }
  if (name === 'create_shape' && parsed.parent_id && !graph.getNode(parsed.parent_id)) {
    return refuse('Parent layer not found.');
  }
  if (name === 'delete_nodes' && parsed.ids.some(id => id === graph.rootId || graph.getNode(id)?.type === 'CANVAS')) {
    return refuse('A session cannot delete a page.');
  }

  try {
    const figma = await facade(graph);
    await tool.loadFonts(figma, args);
    const { result, impact } = await collectSceneMutation(graph, async () => {
      const value = await tool.execute(figma, args);
      if (changed) flushPendingLayout(graph);
      return value;
    });
    if (typeof result?.error === 'string') {
      return { error: [...result.error].slice(0, 256).join('') || 'OpenPencil refused the operation.', changed };
    }
    if (result === undefined || Buffer.byteLength(JSON.stringify(result)) > 48 * 1024) {
      return { error: 'OpenPencil tool result too large.', changed };
    }
    if (changed) {
      const text = [...impact.changedNodeIds].filter(id => graph.getNode(id)?.type === 'TEXT');
      if (text.length) {
        const resized = await collectSceneMutation(graph, async () => {
          await prepareGraphFonts(graph, text);
          for (const id of text) sizeAutoResizingText(graph, id);
          flushPendingLayout(graph);
        });
        for (const id of resized.impact.changedNodeIds) impact.changedNodeIds.add(id);
      }
    }
    // Only an isolated property edit can be followed by a stale peer edit.
    // Layout or component changes to another layer disqualify this snapshot.
    const layer = tool.execution.mutation === 'properties' && parsed.id &&
      impact.changedNodeIds.size === 1 && impact.changedNodeIds.has(parsed.id) ? parsed.id : undefined;
    return { result, changed, layer };
  } catch {
    return { error: 'OpenPencil could not run ' + name + '.', changed };
  }
}
