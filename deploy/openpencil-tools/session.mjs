// One runner process owns a single .fig graph. Each call has a private view.
// The runner keeps the last accepted snapshot and discards a failed worker.
import { createInterface } from 'node:readline';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { measureTextHeadlessly } from '@open-pencil/core/io/formats/raster';
import { runTool } from './tools.mjs';

globalThis.fetch = async () => { throw Error('Network access disabled.'); };

const maxDocument = 64 * 1024 * 1024;
const maxEncoded = 4 * Math.ceil(maxDocument / 3);
const maxResult = 48 * 1024;
const maxRequest = maxResult + 1024;
const io = new IORegistry(BUILTIN_IO_FORMATS);

let graph;
let pending;
const isObject = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const invalid = { error: 'Invalid OpenPencil request.' };

async function open(document) {
  if (graph || pending || typeof document !== 'string' || !document.length || document.length > maxEncoded) return invalid;
  const bytes = Buffer.from(document, 'base64');
  if (bytes.length > maxDocument || bytes.toString('base64') !== document) return invalid;
  pending = bytes;
  return { result: { opened: true } };
}

async function call(request) {
  if ((!graph && !pending) || typeof request.actor !== 'string' || !request.actor.trim() ||
      !isObject(request.arguments) || typeof request.canSave !== 'boolean') return invalid;
  if (pending) {
    const bytes = pending;
    pending = undefined;
    await measureTextHeadlessly();
    graph = await readFigFile(new Blob([bytes]), { populate: 'all' });
  }
  const active = graph;
  graph = undefined;
  const { result, error, changed, layer } = await runTool(active, request);
  if (!changed) graph = active;
  if (error === 'unsupported') return { error };
  if (error) return { error, unchanged: !changed };
  if (!changed) return { result };

  const { data } = await io.writeDocument('fig', active, { renderThumbnail: false });
  if (data.byteLength > maxDocument) return { error: 'OpenPencil document too large.' };
  const document = Buffer.from(data).toString('base64');
  graph = active;
  return { result, document, layer };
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
if (process.argv[2] === '--room') {
  const { serveRoom } = await import('./room.mjs');
  await serveRoom(runTool);
} else for await (const line of createInterface({ input: process.stdin, crlfDelay: Infinity })) {
  const response = JSON.stringify(await handle(line)) + '\n';
  await new Promise((resolve, reject) => process.stdout.write(response, err => err ? reject(err) : resolve()));
}
