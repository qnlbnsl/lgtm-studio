// Run in packages/mcp of the pinned, patched OpenPencil build.
import assert from 'node:assert/strict'
import test from 'node:test'
import { writeFile } from 'node:fs/promises'
import { performance } from 'node:perf_hooks'

let skip = false
try { import.meta.resolve('@open-pencil/collab') }
catch { skip = 'Requires the OpenPencil build workspace.' }

async function drawing(t, screens = 1, extraPages = 0) {
  const { openDrawing, exportDrawing } = await import('./room.mjs')
  const { createEditor } = await import('@open-pencil/core')
  const { openCollabRoom, COLLAB_ACTIONS: A, createActionRegistry } = await import('@open-pencil/collab')
  const { runTool } = await import('./tools.mjs')
  const { BUILTIN_IO_FORMATS, IORegistry } = await import('@open-pencil/core/io')
  const { SceneGraph } = await import('@open-pencil/scene-graph')
  const graph = new SceneGraph()
  const ids = []
  for (let i = 0; i < screens; i++) {
    const screen = graph.createNode('FRAME', graph.getPages()[0].id, {
      name: 'Screen ' + i, width: 400, height: 800, x: i * 480,
    })
    for (let j = 0; j < 10; j++) {
      ids.push(graph.createNode('RECTANGLE', screen.id, { name: 'Card ' + j, width: 120, height: 44, y: j * 60 }).id)
    }
  }
  const others = []
  for (let i = 0; i < extraPages; i++) {
    const page = graph.addPage('Sheet ' + i)
    others.push(graph.createNode('FRAME', page.id, { name: 'Layer ' + i }).id)
  }
  const { data } = await new IORegistry(BUILTIN_IO_FORMATS).writeDocument('fig', graph, { renderThumbnail: false })
  if (screens > 1 && process.env.ROOM_FIXTURE) await writeFile(process.env.ROOM_FIXTURE, data, { mode: 0o600 })
  const start = performance.now()
  const server = await openDrawing({ document: data, name: 'Shop.fig' }, runTool)
  t.after(() => server.close())
  const open = performance.now() - start
  const peers = []
  function join(name) {
    const editor = createEditor()
    const queue = []
    const transport = createActionRegistry((kind, data) => queue.push({ kind, data }))
    const room = openCollabRoom({
      roomId: 'shop',
      editor: Object.assign(Object.create(editor), {
        documentName: 'Shop', setDocumentName() {}, onDocumentRenamed: () => () => {},
        adoptChanges: fn => fn(), isReadOnly: () => false, refreshVariables() {}, refreshDocumentSettings() {},
      }),
      joinRoom: () => ({ ...transport, onPeerJoin() {}, onPeerLeave() {}, leave: async () => {},
        media: null, signalingConnected: () => true, discoveryMs: 0 }),
    })
    const peer = {
      name, queue, room, editor, online: true,
      deliver: (key, data) => transport.deliver(A[key], data, 'server'),
      edit: fields => editor.recordEdit({ label: name }, () => editor.graph.updateNode(ids[0], fields)),
      layer: () => editor.graph.getNode(ids[0]),
      leave() { this.online = false; broadcast(server.leave(name)) },
      rejoin() {
        this.online = true
        queue.length = 0
        const { vector, presence } = server.join()
        this.deliver('syncStep1', vector)
        if (presence) this.deliver('awareness', presence)
        room.connection.sendSyncStep1(new Uint8Array([0]), 'server')
      },
    }
    t.after(() => { room.dispose(); editor.dispose() })
    peers.push(peer)
    peer.rejoin()
    return peer
  }
  function broadcast({ update, presence, gone } = {}, skipPeer) {
    for (const [key, data] of [['yjsUpdate', update], ['awareness', presence], ['awareness', gone]]) {
      if (data) for (const p of peers) if (p.online && p !== skipPeer) p.deliver(key, data)
    }
  }
  let size = 0
  async function settle() {
    for (let i = 0; i < 12; i++) {
      await new Promise(resolve => setImmediate(resolve))
      if (!peers.some(p => p.online && p.queue.length)) return
      for (const p of peers) if (p.online) for (const { kind, data } of p.queue.splice(0)) {
        if (kind === A.syncStep1) {
          const sync = server.sync(data)
          size = sync.length
          p.deliver('syncReply', sync)
        } else if (kind === A.awareness) broadcast(server.presence(p.name, data))
        else {
          const change = server.receive(data, kind === A.syncReply, false)
          assert.equal(change.refused, undefined)
          broadcast(change, change.corrected ? undefined : p)
        }
      }
    }
    assert.fail('The editors did not settle.')
  }
  const prepare = (actor, fields) => server.prepare({ actor, actorName: 'Designer ' + actor, tool: 'update_node', arguments: { id: ids[0], ...fields }, canSave: true })
  const commit = async p => {
    const reply = await server.commit(p.proposal)
    broadcast(reply)
    return reply
  }
  return { server, join, settle, prepare, commit, peers, others, id: ids[0], exportDrawing, open, syncSize: () => size }
}

test('The drawing numbers active chats without exposing their identifiers', { skip }, async t => {
  const { join, server, commit, id } = await drawing(t)
  const first = join('Desktop')
  let width = 120
  async function edit(actor, actorName) {
    await commit(await server.prepare({ actor, actorName, tool: 'update_node',
      arguments: { id, width: ++width }, canSave: true }))
  }
  const names = peer => [...peer.room.awareness.getStates().values()].map(s => s.user?.name).filter(Boolean).sort()
  await edit('a', 'Chat a')
  assert.deepEqual(names(first), ['Chat'])
  const states = first.room.awareness.getStates()
  const [firstChat] = [...states].find(([, state]) => state.user?.name === 'Chat')
  await edit('b', 'Chat b')
  assert.equal(states.get(firstChat).user.name, 'Chat 1')
  await edit('c', 'Architecture c')
  await edit('d', 'Chat support')
  const expected = ['Architecture', 'Chat 1', 'Chat 2', 'Chat support']
  assert.deepEqual(names(first), expected)
  const late = join('Second')
  assert.deepEqual(names(late), expected)
  await edit('a', 'Chat a')
  first.deliver('awareness', server.agent('a', false).presence)
  assert.equal(states.get(firstChat).user.name, 'Chat 1')
  assert.deepEqual(names(first), expected)
  const { presence } = server.agent('a', true)
  for (const peer of [first, late]) peer.deliver('awareness', presence)
  for (const peer of [first, late, join('Third')]) {
    assert.deepEqual(names(peer), ['Architecture', 'Chat', 'Chat support'])
  }
})

test('Two agents and a person share edits, undo, deletions and offline changes', { skip }, async t => {
  const { join, settle, peers, server, prepare, commit, id } = await drawing(t)
  const a = join('A'), b = join('B'), c = join('Desktop')
  await settle()
  const check = (width, height, name) => {
    for (const p of peers) {
      const layer = p.layer()
      assert.deepEqual([layer.width, layer.height, layer.name], [width, height, name], p.name)
    }
  }
  check(120, 44, 'Card 0')
  const first = await prepare('A', { width: 133 })
  const second = await prepare('B', { height: 66 })
  const before = server.snapshot()
  await prepare('C', { name: 'Never committed' })
  assert.deepEqual(server.snapshot(), before)
  c.edit({ name: 'Pay' })
  await settle()
  const change = await commit(first)
  assert.ok(change.presence)
  const decoder = await import('lib0/decoding')
  const state = decoder.createDecoder(change.presence)
  assert.equal(decoder.readVarUint(state), 1)
  const client = decoder.readVarUint(state)
  decoder.readVarUint(state) // clock
  const { user, agents, selection, cursor } = JSON.parse(decoder.readVarString(state))
  assert.equal(user.name, 'Designer A')
  assert.equal(agents, undefined)
  assert.deepEqual(selection, [id])
  assert.equal(cursor.pageId, c.editor.state.currentPageId)
  await commit(second)
  const remote = () => [...c.room.awareness.getStates().values()].map(s => s.user?.name).filter(Boolean)
  assert.ok(remote().includes('Designer A') && remote().includes('Designer B'))
  c.deliver('awareness', server.agent('A', false).presence)
  assert.equal(c.room.awareness.getStates().get(client).user.name, 'Designer A')
  c.deliver('awareness', server.agent('A', true).presence)
  assert.ok(!remote().includes('Designer A') && remote().includes('Designer B'))
  await settle()
  check(133, 66, 'Pay')
  c.editor.undo.undo()
  await settle()
  check(133, 66, 'Card 0')
  // Force the Yjs tie-break opposite to arrival order.
  a.room.ydoc.clientID = 9000
  b.room.ydoc.clientID = 8000
  a.edit({ width: 100 })
  b.edit({ width: 101 })
  c.edit({ height: 88 })
  await settle()
  check(101, 88, 'Card 0')
  c.room.awareness.setLocalStateField('user', { name: 'Viewer' })
  await settle()
  assert.ok(a.room.awareness.getStates().has(c.room.awareness.clientID))
  c.leave()
  assert.ok(!a.room.awareness.getStates().has(c.room.awareness.clientID))
  c.edit({ name: 'Away' })
  a.edit({ height: 91 })
  await settle()
  c.rejoin()
  await settle()
  check(101, 91, 'Away')
  const late = await prepare('A', { name: 'Too late' })
  c.editor.recordEdit({ label: 'Remove' }, () => c.editor.graph.deleteNode(id))
  await settle()
  assert.ok((await commit(late)).error.includes(id))
  assert.ok((await prepare('B', { height: 12 })).error.includes(id))
  for (const p of peers) assert.equal(p.layer(), undefined)
})

test('An agent loads a pending layer, and whole-document reads keep other pages private', { skip }, async t => {
  const { server, join, settle, others, exportDrawing } = await drawing(t, 1, 2)
  const { readFigFile } = await import('@open-pencil/core/io/formats/fig')
  const peer = join('Person')
  await settle()
  const [id, untouched] = others
  const graph = peer.editor.graph
  assert.ok(!graph.getNode(id))
  const before = server.snapshot()
  const info = await server.prepare({ actor: 'A', tool: 'get_document_info', arguments: {} })
  assert.equal(info.result.pages[2].nodes, 1)
  assert.deepEqual(server.snapshot(), before)
  const operations = JSON.stringify([{ id, props: { name: 'Pay' } }])
  const edit = await server.prepare({ actor: 'A', tool: 'batch_update', canSave: true, arguments: { operations } })
  peer.deliver('syncReply', edit.sync)
  const { update } = await server.commit(edit.proposal)
  peer.deliver('yjsUpdate', update)
  await settle()
  assert.equal(graph.getNode(id).name, 'Pay')
  assert.ok(!graph.getNode(untouched))
  const data = await exportDrawing(server.snapshot())
  const saved = await readFigFile(new Blob([data]), { populate: 'all' })
  assert.equal(saved.getNode(id).name, 'Pay')
  assert.equal(saved.getNode(untouched).name, 'Layer 1')
  const query = await server.prepare({ actor: 'A', tool: 'query_nodes', arguments: { page: 'Sheet 1', selector: '//FRAME' } })
  assert.equal(query.result.nodes[0].id, untouched)
  assert.ok(query.sync)
})

test('A viewer and bad input leave the document intact', { skip }, async t => {
  const { join, settle, server } = await drawing(t)
  const viewer = join('Viewer')
  await settle()
  const before = server.snapshot()
  viewer.edit({ width: 200 })
  await new Promise(resolve => setImmediate(resolve))
  for (const { data } of viewer.queue) assert.equal(server.receive(data, false, true).refused, 1)
  for (const compressed of [false, true]) {
    assert.equal(server.receive(Uint8Array.of(255), compressed, false).refused, 2)
  }
  assert.equal(server.receive(new Uint8Array(67108865), false, false).refused, 3)
  const Y = await import('yjs')
  const foreign = new Y.Doc()
  foreign.getMap('unrelated').set('bad', true)
  assert.equal(server.receive(Y.encodeStateAsUpdateV2(foreign), false, false).refused, 2)
  foreign.destroy()
  assert.deepEqual(server.snapshot(), before)
})

test('Deleting a page after preparation cannot restore its contents', { skip }, async t => {
  const { join, settle, server, prepare, commit, id } = await drawing(t)
  const peer = join('Desktop')
  await settle()
  const draft = await prepare('Designer', { width: 140 })
  const graph = peer.editor.graph
  const page = graph.getPages()[0].id
  peer.editor.recordEdit({ label: 'Replace page' }, () => {
    graph.addPage('New')
    graph.deleteNode(page)
  })
  await settle()
  const before = server.snapshot()
  assert.ok((await commit(draft)).error.includes(id))
  assert.deepEqual(server.snapshot(), before)
})

test('Measure a generated drawing', { skip: skip || !process.env.ROOM_MEASURE }, async t => {
  const d = await drawing(t, 400)
  const a = d.join('A'), b = d.join('B')
  await d.settle()
  const start = performance.now()
  const saving = d.exportDrawing(d.server.snapshot())
  const edit = performance.now()
  a.edit({ width: 181 })
  await d.settle()
  assert.equal(b.layer().width, 181)
  const latency = performance.now() - edit
  const bytes = await saving
  console.log({ screens: 400, layers: 4400, openMs: d.open, syncBytes: d.syncSize(), editMs: latency,
    saveMs: performance.now() - start, fileBytes: bytes.length, rssMiB: process.memoryUsage().rss / 1048576 })
})
