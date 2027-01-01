// Runs inside the editor image. It draws and exports each captured state through the
// production import adapter, a few at a time, and answers with one JSON line per state.
import { createInterface } from 'node:readline';
import { keepDrawings } from './drawings.mjs';

const drawings = keepDrawings();

const width = Number(process.argv[2]) || 4;
const signal = new AbortController().signal;
const key = name => new Bun.CryptoHasher('sha256').update(name).digest('hex');
const queue = [];
let wake = () => {}, closed = false;

// `spec` is a drawing with a fault, for a test of the comparison. The check still knows the true one.
// `masters` holds the captures of the components whose instances the state shows, by their keys.
async function draw({ id, component, state, capture, spec, masters = {}, group, inspectText, narrowText, redraw }) {
  if (group) {
    const Jobs = group.map(({ component, state, capture }) => ({
      Kind:'component', Key:key(component + state), Name:component + ' ' + state, Masters:{}, Links:{}, Action:'capture', Capture:capture,
    }));
    const { result } = await drawings.run({ Action:'capture', Check:true, Jobs }, null, true, signal);
    return { id, ...result };
  }
  let start = null;
  const nodes = {}, masterCounts = {};
  for (const [of, master] of Object.entries(masters)) {
    const { result, document } = await drawings.run({ Kind: 'component', Key: key(of), Name: of, Masters: { ...nodes }, Links: {}, Action: 'capture', Capture: master }, start, true, signal);
    if (result.error) return { id, error: result.error };
    start = new File([document], 'document.fig');
    nodes[of] = result.node;
    masterCounts[of] = result.composition;
  }
  const job = { Kind: capture.script.selector ? 'component' : 'screen', Key: key(component + state), Name: `${component} ${state}`, Masters: nodes, Links: {}, Capture: capture };
  const drawn = await drawings.run({ ...job, Action: 'capture', Capture: { ...capture, spec: spec ?? capture.spec } }, start, true, signal);
  if (drawn.result.error) return { id, error: drawn.result.error };
  let file = new File([drawn.document], 'document.fig'), lines;
  if (redraw) {
    const { before, after, next, edited } = redraw, original = drawn.result;
    const Redraw = before ? { Layer:original.layers[before.name][0], Before:before.text, Text:after.text, Name:after.name, Width:after.w, Room:after.room } : {};
    const repeat = { ...job, Action:'capture', Capture:next, Node:original.node, Snapshot:edited ? 'stale' : original.snapshot, Redraw };
    const { result, document } = await drawings.run({ Action:'capture', Check:true, Jobs:[repeat] }, file, true, signal);
    return { id, original, drawing:result.drawings?.[0], check:result.checks?.[0], saved:!!document, error:result.nextError };
  }
  // Open the saved file with the editor's own fonts, outside the capture process.
  if (inspectText || narrowText) {
    const { readFigFile } = await import('@open-pencil/core/io/formats/fig');
    const { headlessRenderer } = await import('@open-pencil/core/io/formats/raster');
    const { prepareGraphFonts } = await import('@open-pencil/core/text');
    const graph = await readFigFile(file, { populate: 'all' });
    const root = graph.getNode(drawn.result.node);
    const texts = n => n.type === 'TEXT' ? [n] : graph.getChildren(n.id).flatMap(texts);
    const labels = texts(root);
    const renderer = await headlessRenderer();
    await prepareGraphFonts(graph, [root.id]);
    lines = inspectText?.map(text => {
      const paragraph = renderer.buildParagraph(labels.find(n => n.text === text), undefined, { halfLeading: true });
      try { return paragraph.getLineMetrics().length; } finally { paragraph.delete(); }
    });
    if (narrowText) {
      const { BUILTIN_IO_FORMATS, IORegistry } = await import('@open-pencil/core/io');
      const { setLayerOverride } = await import('@open-pencil/scene-graph/instances');
      const label = labels.find(n => n.text === narrowText), parent = graph.getNode(label.parentId);
      graph.updateNode(label.id, { width: label.width - 1 });
      if (parent.type === 'INSTANCE') setLayerOverride(graph, label, 'width', label.width);
      const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig', graph, { renderThumbnail: false });
      file = new File([data], 'document.fig');
    }
  }
  const { result } = await drawings.run({ ...job, Action: 'check', Node: drawn.result.node, Snapshot: drawn.result.snapshot }, file, false, signal);
  return { id, ...result, lines, masterCounts, savedCounts:drawn.result.composition, document: Buffer.from(await file.arrayBuffer()).toString('base64') };
}

async function worker() {
  for (;;) {
    const job = queue.shift();
    if (job) {
      const answer = await draw(job).catch(err => ({ id: job.id, error: String(err) }));
      process.stdout.write(JSON.stringify(answer) + '\n');
    } else if (closed) return;
    else await new Promise(done => { const prior = wake; wake = () => { prior(); done(); }; });
  }
}
const workers = Array.from({ length: width }, worker);
for await (const line of createInterface({ input: process.stdin })) {
  queue.push(JSON.parse(line));
  wake(); wake = () => {};
}
closed = true;
wake();
try { await Promise.all(workers); } finally { drawings.close(); }
