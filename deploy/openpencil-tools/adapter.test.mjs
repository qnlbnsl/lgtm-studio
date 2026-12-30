import assert from 'node:assert/strict';
import test from 'node:test';
import { makePencilHandler } from './adapter.mjs';

function request(operation, document) {
  const body = new FormData();
  body.set('request', JSON.stringify(operation));
  if (document) body.set('document', new Blob(['original']), document);
  return new Request('http://127.0.0.1/tool', { method: 'POST', body });
}

test('The adapter lists only document tools and refuses writes without a guarded original', async () => {
  const definitions = [
    { name: 'list_pages', availability: 'default', effect: 'read', capabilities: ['document:read'] },
    { name: 'create_page', availability: 'default', effect: 'write', capabilities: ['document:write'] },
    { name: 'open_file', availability: 'default', effect: 'read', capabilities: ['filesystem:read', 'document:read'] },
    { name: 'eval', availability: 'eval', effect: 'write', capabilities: ['code:execute', 'document:write'] },
  ];
  let calls = 0;
  const handle = makePencilHandler(definitions, async (tool, args, file, save) => {
    calls++;
    assert.deepEqual([tool, args, file.name, await file.text(), save], ['create_page', { name: 'Draft' }, 'document.fig', 'original', true]);
    return { result: { id: '1' }, document: new Blob(['saved']) };
  });
  const list = await handle(request({ operation: 'list' }));
  assert.deepEqual(JSON.parse((await list.formData()).get('result')), [
    { name: 'list_pages', effect: 'read' }, { name: 'create_page', effect: 'write' },
  ]);
  const operation = { operation: 'call', tool: 'create_page', arguments: { name: 'Draft' } };
  for (const [input, file] of [
    [{ ...operation, tool: 'eval', canSave: true }, 'document.fig'],
    [{ ...operation, tool: 'open_file' }, 'document.fig'],
    [operation, 'document.fig'],
    [{ ...operation, canSave: true }, 'document.pen'],
    [{ ...operation, canSave: true }, 'some-other.fig'],
  ]) {
    assert.equal((await handle(request(input, file))).status, 422);
  }
  assert.equal(calls, 0);
  const edited = await handle(request({ ...operation, canSave: true }, 'document.fig'));
  const body = await edited.formData();
  assert.deepEqual(JSON.parse(body.get('result')), { id: '1' });
  assert.equal(await body.get('document').text(), 'saved');
  assert.equal(calls, 1);
});

test('The bounded import can create a drawing without widening ordinary tool limits', async () => {
  const handler = makePencilHandler([], null, null, async (job, file, save) => {
    assert.equal(file, null);
    assert.equal(save, true);
    return { result: { node: '1:2' }, document: new Blob(['saved']) };
  });
  const argument = { Action: 'capture', spec: 'x'.repeat(65536) };
  const input = { operation: 'ui_import', arguments: argument, canSave: true };
  assert.equal((await handler(request(input))).status, 200);
  assert.equal((await handler(request({ ...input, arguments:{Action:'capture',Node:'1:2'} }))).status, 200);
  for (const patch of [{ canSave: false }, { operation: 'list' }, { arguments: { Action: 'flow' } },
    { arguments: { Action: 'capture', Node: '1:2', Masters: { button: '1:1' } } }]) {
    assert.equal((await handler(request({ ...input, ...patch }))).status, 422);
  }
});

test('An import gets a longer idle deadline only after validation', async () => {
  const calls=[];
  const server={timeout:(_,seconds)=>calls.push(seconds)};
  const handle=makePencilHandler([],null,null,async()=>({result:{}}));
  await handle(request({operation:'list'}),server);
  await handle(request({operation:'ui_import',arguments:{Action:'flow'},canSave:true}),server);
  assert.deepEqual(calls,[]);
  await handle(request({operation:'ui_import',arguments:{Action:'capture'},canSave:true}),server);
  assert.deepEqual(calls,[0]);
});

test('Document calls and font checks use the child deadline after validation', async () => {
  const calls = [];
  const server = { timeout: (_, seconds) => calls.push(seconds) };
  const handle = makePencilHandler([
    { name: 'list_pages', availability: 'default', effect: 'read', capabilities: ['document:read'] },
  ], async () => ({ result: {} }), async () => []);
  const input = { operation: 'call', tool: 'list_pages', arguments: {} };
  await handle(request(input), server);
  await handle(request({ operation: 'inspect_fonts' }), server);
  assert.deepEqual(calls, []);
  await handle(request(input, 'document.fig'), server);
  await handle(request({ operation: 'inspect_fonts' }, 'document.fig'), server);
  assert.deepEqual(calls, [0, 0]);
});
