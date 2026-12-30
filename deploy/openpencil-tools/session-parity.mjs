// Run with Bun in the patched workspace. Compare the packaged Node worker
// with the editor's actual command on exactly the same saved drawing.
import assert from 'node:assert/strict';
import { dirname } from 'node:path';
import { spawn } from 'node:child_process';
import { createInterface } from 'node:readline';
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io';
import { ALL_TOOLS } from '@open-pencil/core/tools';
import { SceneGraph } from '@open-pencil/scene-graph';
import { createToolDescriptors } from './dist/tools.mjs';
import { makePencilHandler, runPinnedTool } from './adapter.mjs';

const graph = new SceneGraph();
const label = graph.createNode('TEXT', graph.getPages()[0].id, {
  name: 'Title', text: 'Order', fontFamily: 'Inter', fontSize: 22, width: 200, height: 48,
});
const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig', graph, { renderThumbnail: false });
const file = new File([data], 'document.fig');
const child = spawn('node', ['--permission', '--allow-fs-read=' + dirname(process.argv[2]),
  '--disallow-code-generation-from-strings', process.argv[2]], { stdio: ['pipe', 'pipe', 'inherit'] });
const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
async function send(request) {
  child.stdin.write(JSON.stringify(request) + '\n');
  const { value } = await lines.next();
  return JSON.parse(value);
}
const call = (tool, args, canSave = false) => send({ op: 'call', actor: 'editor', tool, arguments: args, canSave });

try {
  await send({ op: 'open', document: Buffer.from(data).toString('base64') });
  const definitions = createToolDescriptors(false).filter(d =>
    ALL_TOOLS.some(t => t.name === d.name && t.execution.mutation !== 'view'));
  const handler = makePencilHandler(definitions, runPinnedTool);
  const form = new FormData();
  form.set('request', '{"operation":"list"}');
  const list = await handler(new Request('http://localhost/tool', { method: 'POST', body: form }));
  const tools = JSON.parse((await list.formData()).get('result'));
  for (const { name, effect } of tools) {
    const reply = await call(name, { unexpected: true });
    assert.notEqual(reply.error, 'unsupported', name);
    assert.equal(reply.error === 'OpenPencil edit permission required.', effect === 'write', name);
  }

  const signal = new AbortController().signal;
  const args = { id: label.id, text: 'Checkout' };
  const editor = await runPinnedTool('set_text', args, file, true, signal);
  const worker = await call('set_text', args, true);
  assert.deepEqual(worker.result, editor.result);
  assert.ok(worker.document && editor.document);
  const saved = new File([editor.document], 'document.fig');
  for (const [name, input] of [
    ['get_node', { id: label.id }], ['export_image', {}], ['export_image', { ids: [label.id], scale: 2 }],
  ]) {
    const { result } = await runPinnedTool(name, input, saved, false, signal);
    if (name === 'export_image') assert.ok(result.base64 && result.byteLength > 100);
    assert.deepEqual((await call(name, input)).result, result, name);
  }
  console.log(`Matched ${tools.length} tool permissions, text and both pictures.`);
} finally {
  child.stdin.end();
}
