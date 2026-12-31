import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { Worker } from 'node:worker_threads';
import { once } from 'node:events';
import { resolve } from 'node:path';
import { createInterface } from 'node:readline';
import test from 'node:test';
import { fileURLToPath, pathToFileURL } from 'node:url';

// Run beside the installed worker, or point SESSION_WORKER at it when running
// from Studio's checkout. The adapter-only test job has no OpenPencil packages.
const worker = process.env.SESSION_WORKER
  ? resolve(process.env.SESSION_WORKER) : fileURLToPath(new URL('./session.mjs', import.meta.url));
let skip = false;
if (!process.env.SESSION_WORKER) {
  try {
    import.meta.resolve('@open-pencil/core/tools');
  } catch (error) {
    if (error.code !== 'ERR_MODULE_NOT_FOUND') throw error;
    skip = 'Set SESSION_WORKER to the installed OpenPencil worker.';
  }
}

async function fixture(populate) {
  // A packaged worker has no node_modules. Build its test fixture with
  // the source workspace that contains this test, when available.
  let installed = createRequire(import.meta.url);
  try {
    installed.resolve('@open-pencil/core/io');
  } catch {
    installed = createRequire(worker);
  }
  const load = name => import(pathToFileURL(installed.resolve(name)));
  const { SceneGraph } = await load('@open-pencil/scene-graph');
  const { BUILTIN_IO_FORMATS, IORegistry } = await load('@open-pencil/core/io');
  const io = new IORegistry(BUILTIN_IO_FORMATS);
  const graph = new SceneGraph();
  populate?.(graph);
  const { data } = await io.writeDocument('fig', graph, { renderThumbnail: false });
  return Buffer.from(data).toString('base64');
}

function start(t, argv = []) {
  const child = new Worker(worker, { argv, stdin: true, stdout: true });
  const lines = createInterface({ input: child.stdout })[Symbol.asyncIterator]();
  const exit = once(child, 'exit');
  t.after(async () => {
    child.stdin.end();
    assert.equal((await exit)[0], 0);
  });
  return async request => {
    child.stdin.write(JSON.stringify(request) + '\n');
    const { value, done } = await lines.next();
    assert.ok(!done, 'Worker exited without a reply');
    return JSON.parse(value);
  };
}

const call = (tool, args = {}, canSave = false, actor = 'a') =>
  ({ op: 'call', actor, tool, arguments: args, canSave });
const shape = { type: 'FRAME', x: 1, y: 2, width: 120, height: 40, name: 'Hero' };

test('Two actors edit one graph and every accepted snapshot reopens with stable IDs', { skip }, async t => {
  const send = start(t);
  assert.deepEqual(await send({ op: 'open', document: await fixture() }), { result: { opened: true } });
  const initial = await send(call('list_pages'));
  assert.equal(initial.document, undefined);
  const [first, second] = await Promise.all([
    send(call('create_page', { name: 'Orders' }, true, 'a')),
    send(call('create_page', { name: 'Billing' }, true, 'b')),
  ]);
  const pages = [...initial.result.pages, first.result, second.result];
  assert.ok(first.document && second.document && first.document !== second.document);
  assert.deepEqual((await send(call('list_pages'))).result.pages, pages);
  assert.deepEqual((await send(call('get_current_page'))).result, pages[0]);
  assert.deepEqual((await send(call('get_selection'))).result.selection, []);
  const reopen = start(t);
  assert.ok((await reopen({ op: 'open', document: second.document })).result.opened);
  assert.deepEqual((await reopen(call('list_pages'))).result.pages, pages);

  const frame = await send(call('create_shape', shape, true));
  const { id } = frame.result;
  assert.ok((await send(call('update_node', { id, name: 'Denied' }))).error);
  assert.equal((await send(call('get_node', { id }))).result.name, 'Hero');
  const renamed = await send(call('update_node', { id, name: 'Header' }, true, 'b'));
  assert.ok(renamed.document);
  assert.equal((await send(call('get_node', { id }))).result.name, 'Header');
  for (const [name, args] of [
    ['set_fill', { color: '#ff8844' }], ['set_stroke', { color: '#222222', weight: 1 }],
    ['set_radius', { radius: 4 }],
  ]) {
    const reply = await send(call(name, { id, ...args }, true));
    assert.ok(reply.document, reply.error);
  }
  assert.equal((await send(call('get_page_tree'))).result.children[0].id, id);
  assert.ok((await send(call('get_bounds', { id }))).result.bounds);
  const copy = start(t);
  assert.ok((await copy({ op: 'open', document: renamed.document })).result.opened);
  assert.equal((await copy(call('get_node', { id }))).result.name, 'Header');
  assert.ok((await send(call('delete_nodes', { ids: [id] }, true))).document);
  assert.deepEqual((await send(call('get_page_tree'))).result.children, []);
});

test('Narrowing an auto-layout frame rewraps its label and moves the footer after reopening', { skip }, async t => {
  const document = await fixture(graph => {
    const card = graph.createNode('FRAME', graph.getPages()[0].id, {
      name: 'Card', layoutMode: 'VERTICAL', primaryAxisSizing: 'HUG', width: 460, height: 133,
      paddingLeft: 16, paddingRight: 16, paddingTop: 12, paddingBottom: 12, itemSpacing: 12,
    });
    graph.createNode('TEXT', card.id, {
      text: 'The courier needs a signed delivery note. Please check your details before submitting the order to our dispatch team.',
      fontFamily: 'Inter', fontSize: 16, x: 16, y: 12, width: 428, height: 57,
      layoutAlignSelf: 'STRETCH', textAutoResize: 'HEIGHT',
    });
    graph.createNode('RECTANGLE', card.id, {
      name: 'Footer', x: 16, y: 81, width: 428, height: 40, layoutAlignSelf: 'STRETCH',
    });
  });
  const send = start(t);
  await send({ op: 'open', document });
  const card = async request => (await request(call('get_page_tree'))).result.children[0];
  const before = await card(send);
  const edit = await send(call('update_node', { id: before.id, width: 150 }, true));
  assert.ok(edit.document, edit.error);
  const after = await card(send);
  const [label, footer] = after.children;
  assert.equal(label.w, 118);
  assert.ok(label.h > before.children[0].h);
  assert.equal(after.h, label.h + footer.h + 36);
  const reopen = start(t);
  await reopen({ op: 'open', document: edit.document });
  assert.deepEqual(await card(reopen), after);
  const box = await reopen(call('get_bounds', { id: footer.id }));
  assert.equal(box.result.bounds.y, label.h + 24);
});

test('Session rejects non-document tools, ambient access and writes without authorization', { skip }, async t => {
  const send = start(t);
  assert.ok((await send(call('list_pages'))).error);
  assert.ok((await send({ op: 'open', document: 'invalid' })).error);
  assert.ok((await send({ op: 'open', document: await fixture() })).result.opened);
  const original = await send(call('list_pages'));
  for (const name of ['unknown', 'constructor', 'eval', 'calc', 'import_web_page',
    'open_document', 'save_document', 'switch_page', 'set_selection', 'search_web']) {
    assert.deepEqual(await send(call(name, {}, true)), { error: 'unsupported' });
  }
  for (const request of [
    call('create_page', { name: 'Unauthorized' }),
    call('create_page', { name: 'Unauthorized' }, 'true'),
    call('create_page', { name: 'Unauthorized' }, true, ''),
    call('list_pages', { name: 'Unexpected' }, true),
    call('get_node', []),
    call('export_image', { path: 'output.png' }),
    call('create_shape', { ...shape, parent_id: 'missing' }, true),
    call('delete_nodes', { ids: [original.result.pages[0].id] }, true),
    call('get_page_tree', { padding: 'x'.repeat(50 * 1024) }),
  ]) {
    const reply = await send(request);
    assert.ok(reply.error, request.tool);
    assert.equal(reply.document, undefined);
  }
  assert.deepEqual(await send(call('list_pages')), original);
  assert.deepEqual((await send(call('get_page_tree'))).result.children, []);
  // This error comes from the tool itself, after write dispatch. Further
  // calls must wait for a fresh snapshot in case a tool partially edited it.
  assert.ok((await send(call('update_node', { id: 'missing', name: 'Bad' }, true))).error);
  assert.ok((await send(call('list_pages'))).error);
});

test('Text, inline artwork and a page picture survive a cold reopen', { skip }, async t => {
  const send = start(t);
  await send({ op: 'open', document: await fixture() });
  const edit = async (tool, args) => {
    const reply = await send(call(tool, args, true));
    assert.ok(reply.document, reply.error);
    return reply;
  };
  const { result: { id } } = await edit('create_shape', { type: 'TEXT', x: 0, y: 0 });
  await edit('set_text', { id, text: 'Checkout' });
  await edit('set_font', { id, family: 'Inter', size: 24 });
  await edit('update_node', { id, text: 'Confirm' });
  await edit('render', { jsx: '<Frame name="Panel" w={80} h={40}><Text>Panel</Text></Frame>', y: 60 });
  await edit('import_mermaid', { mermaid: 'flowchart LR\n A --> B' });
  const { document } = await edit('import_svg', {
    svg: '<svg width="32" height="32"><rect width="24" height="24" fill="red"/></svg>',
  });
  const image = await send(call('export_image', { ids: [id] }));
  assert.equal(image.result?.mimeType, 'image/png', image.error);
  assert.ok(image.result.width > 50 && image.result.height >= 24);
  const reopen = start(t);
  await reopen({ op: 'open', document });
  assert.deepEqual(await reopen(call('export_image', { ids: [id] })), image);
  const vector = await reopen(call('export_svg', { ids: [id] }));
  assert.match(vector.result?.svg, /<svg/);
  const pdf = await reopen(call('export_pdf', { ids: [id] }));
  assert.equal(pdf.result?.mimeType, 'application/pdf', pdf.error);
  const page = await reopen(call('export_image', { format: 'WEBP' }));
  assert.equal(page.result?.mimeType, 'image/webp', page.error);
  assert.ok(page.result.width > image.result.width);
});

test('Drawing markup cannot run statements', { skip }, async t => {
  const send = start(t);
  await send({ op: 'open', document: await fixture() });
  const reply = await send(call('render', { jsx: 'const w = 42; return <Frame w={w} />' }, true));
  assert.ok(reply.error);
  assert.equal(reply.document, undefined);
});

test('The bundled room enforces tool permissions and declarative markup before publishing', { skip: skip || !process.env.SESSION_WORKER }, async t => {
  const send = start(t, ['--room']);
  const { snapshot } = await send({ op: 'open', name: 'Example.fig', data: await fixture() });
  const prepare = (jsx, canSave) => send({ ...call('render', { jsx }, canSave), op: 'prepare' });
  const markup = '<Frame name="Header" w={80} h={40} />';
  assert.match((await prepare(markup, false)).error, /permission/);
  assert.ok((await prepare('const w = 42; return <Frame w={w} />', true)).error);
  const { proposal, error } = await prepare(markup, true);
  assert.ok(proposal, error);
  assert.deepEqual(await send({ op: 'snapshot' }), { snapshot });
  assert.ok((await send({ op: 'commit', data: proposal })).update);
  const saved = await start(t, ['--room'])({ op: 'export', data: (await send({ op: 'snapshot' })).snapshot });
  const reader = start(t);
  await reader({ op: 'open', document: saved.document });
  assert.equal((await reader(call('get_page_tree'))).result.children[0].name, 'Header');
});
