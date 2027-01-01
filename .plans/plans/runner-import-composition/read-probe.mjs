// Read-only experiment for trusted snapshots. Run in the packaged editor as described in memory.md.
// The reduced archive stays in memory. It must never replace the original drawing.
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync } from 'node:fs';
import { inflateRawSync } from 'node:zlib';
import { readFigFile } from '@open-pencil/core/io/formats/fig';
import { listPrototypeLinks } from '@open-pencil/scene-graph';
import { ByteBuffer, compileSchema, decodeBinarySchema } from '../kiwi/src/schema-runtime/index.ts';
import { readFigArchiveParts, writeFigArchive } from '../fig/src/archive/index.ts';
import { loadReaderVariants } from '../core/dist/kiwi/fig/session/document-state.js';
import { importKey } from './ui-layout.mjs';
import { openPages } from './ui-pages.mjs';
import { readRecords } from './ui-records.mjs';
import { snapshot, checkProofs } from './ui-spec.mjs';

// Choose a frame with instances of median stored size on the busiest screen canvas.
// Keep this search outside each timed process.
function choose(bytes) {
  const records = readRecords(bytes);
  const counts = new Map();
  for (const id of records.all.keys()) {
    const page = records.pageOf(id);
    counts.set(page, (counts.get(page) ?? 0) + 1);
  }
  const frames = [...records.roots.values()].filter(r => r.type === 'FRAME' && importKey(r));
  frames.sort((a,b) => counts.get(b.page) - counts.get(a.page));
  const options = [];
  for (const root of frames) {
    if (root.page !== frames[0].page) break;
    const seen = new Set(), pending = [root];
    let instance = false;
    while (pending.length) {
      const r = pending.pop();
      if (seen.has(r.id)) continue;
      seen.add(r.id);
      if (r.type === 'INSTANCE') instance = true;
      for (const child of records.children.get(r.id) ?? []) pending.push(child);
    }
    if (instance) options.push({id:root.id, size:seen.size});
  }
  assert.ok(options.length);
  options.sort((a,b) => a.size - b.size);
  return options[Math.floor(options.length / 2)].id;
}

// This deliberately narrow experiment follows a parent chain, children and direct symbol references.
// Other reference types require separate tests. Always compare the result with the native reader.
function project(bytes, target) {
  const archive = readFigArchiveParts(bytes);
  assert.equal(archive.videos.length, 0);
  const {schema} = compileSchema(decodeBinarySchema(new ByteBuffer(inflateRawSync(archive.schemaDeflated))));
  const raw = archive.dataRaw, cursor = new ByteBuffer(raw);
  const fields = schema.definition('Message').byId;
  let field;
  do {
    field = fields[cursor.readVarUint()];
    assert.ok(field, 'Missing records');
    if (field.name !== 'nodeChanges') schema.skip(field, cursor);
  } while (field.name !== 'nodeChanges');

  const countOffset = cursor.offset, n = cursor.readVarUint();
  const vector = () => new Uint32Array(n + 1);
  const parent = vector(), child = vector(), next = vector(), symbol = vector();
  const offsets = vector(), row = vector(), keep = new Uint8Array(n + 1);
  const ids = new Map();
  const index = guid => {
    const key = guid.sessionID + ':' + guid.localID;
    if (!ids.has(key)) ids.set(key, ids.size + 1);
    return ids.get(key);
  };
  for (let i = 1; i <= n; i++) {
    offsets[i - 1] = cursor.offset;
    let id, type, owner = 0, master = 0;
    for (let tag = cursor.readVarUint(); tag; tag = cursor.readVarUint()) {
      const f = field.definition.byId[tag];
      switch (f.name) {
        case 'guid': id = index(schema.read(f, cursor)); break;
        case 'parentIndex': owner = index(schema.read(f, cursor).guid); break;
        case 'type': type = f.definition.names[cursor.readVarUint()]; break;
        case 'symbolData': {
          const data = schema.read(f, cursor);
          if (data.symbolID) master = index(data.symbolID);
          break;
        }
        default: schema.skip(f, cursor);
      }
    }
    assert.ok(id && id <= n && row[id] === 0, 'Unsupported record identity');
    row[id] = i;
    parent[id] = owner;
    symbol[id] = master;
    if (owner) {
      next[id] = child[owner];
      child[owner] = id;
    }
    if (type === 'CANVAS' || type === 'DOCUMENT' || type?.startsWith('VARIABLE')) keep[i] = 1;
  }
  offsets[n] = cursor.offset;
  assert.ok(ids.has(target));
  const pending = [ids.get(target)];
  while (pending.length) {
    const id = pending.pop(), i = row[id];
    assert.ok(i, 'Unresolved reference');
    if (keep[i] === 2) continue;
    keep[i] = 2;
    for (let p = parent[id]; p && !keep[row[p]]; p = parent[p]) {
      assert.ok(row[p], 'Unresolved parent');
      keep[row[p]] = 1;
    }
    for (let c = child[id]; c; c = next[c]) pending.push(c);
    if (symbol[id]) pending.push(symbol[id]);
  }
  const count = new ByteBuffer();
  count.writeVarUint(keep.reduce((sum, value) => sum + Number(value > 0), 0));
  const chunks = [raw.subarray(0, countOffset), count.toUint8Array()];
  for (let i = 1; i <= n; i++) {
    if (keep[i]) chunks.push(raw.subarray(offsets[i-1], offsets[i]));
  }
  chunks.push(raw.subarray(cursor.offset));
  const kiwiData = Buffer.concat(chunks);
  console.error(JSON.stringify({total:n, selected:chunks.length - 3, rawBytes:raw.length}));
  return writeFigArchive({
    ...archive, kiwiData, metaJSON:archive.metaJSON ?? '{}',
    thumbnailPNG:archive.thumbnailPNG ?? new Uint8Array(),
    images:archive.images.map(([name,data]) => ({name:'images/' + name, data}))
  });
}

const {MODE, TARGET} = process.env;
const bytes = await Bun.stdin.arrayBuffer();
if (MODE === 'choose') {
  console.log(choose(bytes));
} else {
  assert.ok(TARGET);
  const started = performance.now();
  let graph;
  if (MODE === 'project') {
    const subset = project(bytes, TARGET);
    Bun.gc(true);
    graph = await readFigFile(new Blob([subset]), {populate:'all'});
  } else {
    const doc = await openPages(bytes);
    graph = doc.graph;
    if (MODE === 'canvas') doc.loadRoots([TARGET]);
    else {
      assert.equal(MODE, 'root');
      assert.ok(loadReaderVariants(graph, [TARGET]));
    }
  }
  const root = graph.getNode(TARGET);
  const destinations = id => listPrototypeLinks(graph,id).map(l => l.destinationId).filter(Boolean);
  const proof = checkProofs(graph, destinations)(root);
  assert.ok(proof.proof && proof.roots.includes(TARGET));
  // The regular snapshot omits expanded children of instances. Check those separately.
  const expanded = [];
  function inspect(node) {
    const children = graph.getChildren(node.id);
    const fields = [node.type, node.componentId, node.x, node.y, node.width, node.height,
      node.rotation, node.visible, node.opacity, node.fills, node.strokes, node.effects,
      node.text, node.fontSize, node.fontFamily, node.fontWeight, node.boundVariables];
    expanded.push([children.length, fields]);
    for (const child of children) inspect(child);
  }
  inspect(root);
  const result = JSON.stringify([root.id, snapshot(graph,root), proof, expanded]);
  const status = readFileSync('/proc/self/status','utf8');
  const peakKiB = Number(status.match(/VmHWM:\s+(\d+)/)[1]);
  console.error(JSON.stringify({mode:MODE, expanded:expanded.length, nodes:graph.nodes.size, peakKiB, ms:Math.round(performance.now()-started)}));
  console.log(createHash('sha256').update(result).digest('hex'));
}
