// One private pipe per drawing. Only the runner has a checkout or a durable log.
import { createInterface } from 'node:readline'
import { serialize, deserialize } from 'node:v8'
import { deflateRawSync, inflateRawSync } from 'node:zlib'
import * as decoding from 'lib0/decoding'
import * as awareness from 'y-protocols/awareness'
import * as Y from 'yjs'
import { COLLAB_ACTIONS, createActionRegistry, MAX_COLLAB_MESSAGE_BYTES, openCollabRoom, readRoot, TREE_FORMAT } from '@open-pencil/collab'
import { createEditor } from '@open-pencil/core'
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io'
import { readFigFile, populateFigPage, populateAllFigPages } from '@open-pencil/core/io/formats/fig'

const limit = 64 << 20
const maxUpdate = limit - 32 // Leave space for the enclosing protobuf messages.
const invalid = { refused: 2 }
const tooLarge = { refused: 3 }
const oversized = () => Object.assign(Error('Drawing too large.'), { code: 'ROOM_TOO_LARGE' })
const from64 = text => Buffer.from(text, 'base64')
const to64 = bytes => Buffer.from(bytes).toString('base64')
const layerTypes = new Set(['CANVAS', 'FRAME', 'RECTANGLE', 'ROUNDED_RECTANGLE', 'ELLIPSE', 'TEXT',
  'LINE', 'STAR', 'POLYGON', 'VECTOR', 'BOOLEAN_OPERATION', 'GROUP', 'SECTION', 'COMPONENT',
  'COMPONENT_SET', 'INSTANCE', 'CONNECTOR', 'SHAPE_WITH_TEXT', 'STICKY', 'SLIDE', 'SLIDE_ROW',
  'SLIDE_GRID', 'SPEC', 'CODE_COMPONENT'])
const maps = new Set(['meta', 'nodes', 'images', 'pages', 'variables', 'collections', 'glyphs',
  'documentEntries', 'commentThreads', 'libraries', 'documentSettings', 'saved', 'edits'])

function connect(graph, name, send) {
  const editor = createEditor({ graph })
  let preparing = false
  const transport = createActionRegistry(send)
  const room = openCollabRoom({
    roomId: 'server', presence: false, holdsDocument: !!graph,
    joinRoom: () => ({
      ...transport, onPeerJoin() {}, onPeerLeave() {}, signalingConnected: () => true,
      discoveryMs: 0, media: null, leave: async () => transport.clear(),
    }),
    editor: {
      graph: editor.graph, documentName: name,
      get currentPageId() { return editor.state.currentPageId },
      setDocumentName(value) { this.documentName = value },
      onDocumentRenamed: () => () => {},
      onEditorEvent: (key, fn) => editor.onEditorEvent(key, (...args) => { if (!preparing) fn(...args) }),
      isReadOnly: () => preparing, isPagePending: editor.isPagePending, switchPage: editor.switchPage,
      requestRender() {}, refreshVariables() {}, refreshDocumentSettings() {}, adoptChanges: fn => fn(),
    },
  })
  return { editor, room, suppress(value) { preparing = value }, close() { room.dispose(); editor.dispose() } }
}

// Preserve the reader's original archive privately. OpenPencil patches changed
// records into it, including when some pages have never entered the room.
const compress = bytes => deflateRawSync(bytes, { level: 1 })
async function restore(snapshot, send) {
  const { archive, pages, data } = deserialize(snapshot)
  const graph = archive && await readFigFile(new Blob([archive]), { populate: 'none' })
  for (const id of pages) populateFigPage(graph, id)
  const live = connect(graph, '', send)
  const update = inflateRawSync(data, { maxOutputLength: MAX_COLLAB_MESSAGE_BYTES })
  Y.applyUpdateV2(live.room.ydoc, update, 'remote')
  if (!live.room.roomHasDocument() || !live.room.hasDocument()) throw Error('Missing drawing.')
  return { live, archive, update }
}

export async function exportDrawing(snapshot) {
  const { live } = await restore(snapshot, () => {})
  try {
    const io = new IORegistry(BUILTIN_IO_FORMATS)
    const { data } = await io.writeDocument('fig', live.editor.graph, { renderThumbnail: false })
    if (!data.length || data.length > limit) throw oversized()
    return data
  } finally { live.close() }
}

// Never try untrusted bytes first on the editor. Keep a validation copy in step,
// rebuilding it only after rejecting an update. Missing dependencies must not
// silently become part of a later member's edit.
function replica(snapshot) {
  const doc = new Y.Doc()
  for (const key of maps) doc.getMap(key)
  Y.applyUpdateV2(doc, snapshot, 'remote')
  return doc
}

function validate(doc, root, touched) {
  const nodes = doc.getMap('nodes')
  const meta = doc.getMap('meta')
  if (doc.store.pendingDs || doc.store.pendingStructs || doc.share.size !== maps.size ||
      readRoot(meta) !== root || meta.get('treeFormat') !== TREE_FORMAT ||
      nodes.get(root)?.get('type') !== 'FRAME') throw Error('Invalid drawing.')
  for (const id of touched) {
    const node = nodes.get(id)
    if (!nodes.has(id)) continue
    if (!(node instanceof Y.Map) || node.get('id') !== id || !layerTypes.has(node.get('type')) ||
        !(node.get('parents') instanceof Y.Map)) throw Error('Invalid layer.')
    if (node.has('name') && typeof node.get('name') !== 'string') throw Error('Invalid layer name.')
    for (const key of ['fills', 'strokes', 'effects', 'styleRuns']) {
      if (node.has(key) && !Array.isArray(node.get(key))) throw Error('Invalid layer property.')
    }
    for (const key of ['x', 'y', 'width', 'height', 'opacity', 'rotation']) {
      if (node.has(key) && !Number.isFinite(node.get(key))) throw Error('Invalid dimension.')
    }
  }
}

// Concurrent map assignments normally break ties by Yjs client ID. For layer
// properties the runner orders them by arrival. Before garbage collection, find
// new assignments the tie-break discarded and publish the last value causally
// after both. Never revive a deleted map or replay an already integrated item.
function conflicts(doc, transaction, deletes) {
  const corrections = []
  const nodes = doc.getMap('nodes')
  for (const [client, end] of transaction.afterState) {
    const start = transaction.beforeState.get(client) ?? 0
    if (start === end) continue
    const items = doc.store.clients.get(client)
    for (let i = Y.findIndexSS(items, start); i < items.length; i++) {
      const item = items[i]
      const node = item.parent
      if (!item.deleted || !item.parentSub || !(node instanceof Y.Map) ||
          nodes.get(node.get('id')) !== node || Y.isDeleted(deletes, item.id) ||
          !(item.content instanceof Y.ContentAny)) continue
      corrections.push([node, item.parentSub, item.content.getContent().at(-1)])
    }
  }
  return corrections
}

function checkedUpdate(doc, bytes, root) {
  const touched = new Set()
  const nodes = doc.getMap('nodes')
  const observe = events => {
    for (const event of events) {
      if (event.target === nodes) for (const id of event.keysChanged) touched.add(id)
      else touched.add(event.path[0])
    }
  }
  const { ds } = Y.decodeUpdateV2(bytes)
  const changes = []
  let fixes = []
  const record = update => changes.push(update)
  nodes.observeDeep(observe)
  doc.on('updateV2', record)
  doc.once('afterTransaction', tr => {
    fixes = conflicts(doc, tr, ds)
    for (const [map, keys] of tr.changed) {
      for (const key of keys) {
        if (key === '__proto__' || key === 'constructor' || key === 'prototype') throw Error('Invalid key.')
        if (!(map instanceof Y.Map) || !map.has(key)) continue
        const value = map.get(key)
        if ((map === doc.getMap('images') || map === doc.getMap('glyphs')) && !(value instanceof Uint8Array)) {
          throw Error('Invalid image.')
        }
      }
    }
  })
  const decoder = decoding.createDecoder(bytes)
  Y.readUpdateV2(decoder, doc, 'remote')
  if (decoding.hasContent(decoder)) throw Error('Trailing data.')
  if (fixes.length) doc.transact(() => {
    for (const [node, key, value] of fixes) node.set(key, value)
  })
  nodes.unobserveDeep(observe)
  doc.off('updateV2', record)
  validate(doc, root, touched)
  return { update: changes.length ? Y.mergeUpdatesV2(changes) : null, corrected: fixes.length > 0 }
}

function targets(args) {
  const ids = [args.id, args.root_id, args.parent_id, args.page_id, args.destination, args.node_id,
    args.from, args.to, args.component_id, args.replace_id]
  for (const list of [args.ids, args.page_ids, args.instance_ids, args.candidate_ids]) {
    if (Array.isArray(list)) for (const id of list) ids.push(id)
  }
  // Batch edits and patches carry their layer references in text. OpenPencil
  // still parses and validates the actual operations before changing anything.
  if (typeof args.operations === 'string') {
    try {
      const ops = JSON.parse(args.operations)
      if (Array.isArray(ops)) for (const op of ops) ids.push(op?.id)
    } catch { /* The tool reports malformed input. */ }
  }
  if (typeof args.patch === 'string') {
    for (const [, id] of args.patch.matchAll(/^@@ .* #(\S+)/gm)) ids.push(id)
  }
  return ids.filter(id => typeof id === 'string' && id)
}

function missing(graph, ids) {
  for (const id of ids) {
    if (!graph.getNode(id)) return { error: 'Layer ' + id.slice(0, 80) + ' or its page was removed.' }
  }
}

export async function openDrawing({ document, snapshot, name }, runTool) {
  const pending = []
  const send = (kind, data) => {
    if (kind === COLLAB_ACTIONS.yjsUpdate) pending.push(data)
  }
  let live, archive, update
  if (snapshot) {
    ;({ live, archive, update } = await restore(snapshot, send))
  } else {
    const graph = await readFigFile(new Blob([document]), { populate: 'first-page' })
    live = connect(graph, name, send)
    if (graph.getPages(true).some(p => live.editor.isPagePending(p.id))) archive = document
    live.room.shareDocument()
  }
  const { editor, room } = live
  const { ydoc, awareness: people } = room
  await Promise.resolve()
  pending.length = 0
  if (!room.roomHasDocument()) throw Error('Cannot open drawing.')
  const root = editor.graph.rootId
  const encode = () => Y.encodeStateAsUpdateV2(ydoc)
  const initial = update ?? encode()
  let size = initial.length
  // The initial checkpoint and a joining editor need the same full update.
  let packed
  ydoc.on('updateV2', () => { packed = undefined })
  function full(bytes = undefined) {
    if (packed) return packed
    bytes ??= encode()
    if (bytes.length > MAX_COLLAB_MESSAGE_BYTES) throw oversized()
    return packed = compress(bytes)
  }
  full(initial)
  const checkpoint = () => {
    const pages = archive ? [...ydoc.getMap('pages').keys()] : []
    const saved = serialize({ archive, pages, data: full() })
    if (saved.length > limit) throw oversized()
    return saved
  }
  let shadow = replica(initial)
  const clients = new Map()
  const agents = new Map()
  const states = ids => awareness.encodeAwarenessUpdate(people, ids)

  // Page loads are OpenPencil file loads, not edits. Its room settles the
  // load, updates instances and emits one Yjs transaction per pending page.
  async function loadPages(ids) {
    for (const id of ids) {
      const page = editor.graph.getNode(id)?.type === 'CANVAS' ? id :
        editor.graph.pageOf(id) ?? await editor.pageHoldingNode(id)
      if (page && editor.isPagePending(page)) await editor.loadPageNodes(page)
    }
    if (!pending.length) return {}
    const bytes = pending.length === 1 ? pending.pop() : Y.mergeUpdatesV2(pending.splice(0))
    Y.applyUpdateV2(shadow, bytes, 'remote')
    size += bytes.length
    const sync = compress(bytes)
    if (sync.length > maxUpdate) return tooLarge
    return { sync }
  }

  function receive(data, compressed, readOnly) {
    if (readOnly) return { refused: 1 }
    if (!data.length) return invalid
    if (data.length > limit) return tooLarge
    let update, corrected
    try {
      let bytes = data
      if (compressed) {
        const result = inflateRawSync(data, { maxOutputLength: limit, info: true })
        if (result.engine.bytesWritten !== data.length) return invalid
        bytes = result.buffer
      }
      ;({ update, corrected } = checkedUpdate(shadow, bytes, root))
      if (!update) return {}
      size += update.length
      if (size > MAX_COLLAB_MESSAGE_BYTES) size = Y.encodeStateAsUpdateV2(shadow).length
      if (update.length > maxUpdate || size > MAX_COLLAB_MESSAGE_BYTES) {
        shadow.destroy()
        const current = encode()
        shadow = replica(current)
        size = current.length
        return tooLarge
      }
    } catch (error) {
      shadow.destroy()
      shadow = replica(encode())
      return error.code === 'ERR_BUFFER_TOO_LARGE' ? tooLarge : invalid
    }
    Y.applyUpdateV2(ydoc, update, 'remote')
    return { update, corrected }
  }

  async function prepare(req) {
    const ids = targets(req.arguments).filter(id =>
      !editor.graph.variables.has(id) && !editor.graph.variableCollections.has(id))
    const absent = req.canSave && missing(editor.graph, ids)
    if (absent) return absent
    // Capture the command's field-level change on the live graph and undo it
    // before releasing the serial executor. No room event leaves this scope.
    live.suppress(true)
    let change
    try {
      const images = new Map(editor.graph.images)
      const reply = await editor.recordEditAsync({
        label: req.actor, push: false, onRecorded: value => { change = value },
      }, () => runTool(editor.graph, req))
      const added = [...editor.graph.images].filter(([key]) => !images.has(key))
      editor.restoreDocumentChange(change, 'before')
      for (const [key] of added) editor.graph.images.delete(key)
      if (reply.error || !reply.changed) return reply
      const required = new Set([...ids, ...change.deleted.map(x => x.id), ...change.updated.map(x => x.id)])
      for (const page of change.pageIds) if (editor.graph.getNode(page)) required.add(page)
      for (const { parentId } of change.created) if (editor.graph.getNode(parentId)) required.add(parentId)
      const proposal = serialize({ actor: req.actor, actorName: req.actorName, change, added, required: [...required] })
      if (proposal.length > limit) return { error: 'The edit is too large.' }
      return { result: reply.result, proposal }
    } finally { live.suppress(false) }
  }

  async function commit(proposal) {
    const { actor, actorName, change, added, required } = deserialize(proposal)
    const absent = missing(editor.graph, required)
    if (absent) return absent
    const selection = [...change.created, ...change.updated, ...change.deleted].map(x => x.id).slice(0, 256)
    for (const [key, data] of added) editor.graph.images.set(key, data)
    editor.recordEdit({ label: actor, ownStep: true }, () => editor.restoreDocumentChange(change, 'after'))
    await Promise.resolve()
    editor.undo.clear()
    if (!pending.length) return {}
    const update = Y.mergeUpdatesV2(pending.splice(0))
    Y.applyUpdateV2(shadow, update, 'remote')
    size += update.length
    if (update.length > maxUpdate || (size > MAX_COLLAB_MESSAGE_BYTES && (size = encode().length) > MAX_COLLAB_MESSAGE_BYTES)) {
      throw oversized()
    }
    let agent = agents.get(actor)
    if (!agent) {
      agent = { client: new awareness.Awareness(new Y.Doc()) }
      agents.set(actor, agent)
    }
    const name = actorName?.trim() || 'Agent'
    agent.kind = ['Chat', 'Architecture'].find(kind => name === kind + ' ' + actor)
    // OpenPencil drops agents with names longer than 40 UTF-16 units.
    agent.name = name.slice(0, 40).replace(/[\uD800-\uDBFF]$/, '')
    const id = selection.find(id => editor.graph.getNode(id))
    const pageId = id && editor.graph.pageOf(id)
    const cursor = pageId ? { ...editor.graph.getAbsolutePosition(id), pageId } : undefined
    return { update, presence: publishAgent(agent, { selection, cursor, treeFormat: TREE_FORMAT }) }
  }

  // A second chat changes the first chat's label too. Publish those changes
  // together and keep the same names in the room's snapshot for newcomers.
  function publishAgent(agent, state) {
    const changed = []
    function publish(client, value) {
      client.setLocalState(value)
      awareness.applyAwarenessUpdate(people, awareness.encodeAwarenessUpdate(client, [client.clientID]), 'remote')
      changed.push(client.clientID)
    }
    if (!state) publish(agent.client, null)
    const groups = Map.groupBy(agents.values(), entry => entry.kind)
    for (const [kind, group] of groups) {
      for (const [i, entry] of group.entries()) {
        const name = kind ? (group.length > 1 ? kind + ' ' + (i + 1) : kind) : entry.name
        const previous = entry.client.getLocalState()
        if (entry === agent || previous.user.name !== name) {
          publish(entry.client, { ...(entry === agent ? state : previous), user: { name } })
        }
      }
    }
    return states(changed)
  }

  return {
    async prepare(req) {
      // A document-wide read must not send every page to every member.
      const whole = req.tool === 'get_document_info' || req.tool === 'list_components' ||
        (req.tool === 'get_font_status' && req.arguments.scope === 'document') ||
        (req.tool === 'export_pdf' && req.arguments.mode === 'pages' && !req.arguments.page_ids)
      if (whole && archive && editor.graph.getPages().some(p => editor.isPagePending(p.id))) {
        const { live: copy } = await restore(checkpoint(), () => {})
        try {
          copy.suppress(true)
          populateAllFigPages(copy.editor.graph)
          return await runTool(copy.editor.graph, { ...req, canSave: false })
        } finally { copy.close() }
      }
      const ids = targets(req.arguments)
      if (!req.arguments.page_id && typeof req.arguments.page === 'string') {
        const page = editor.graph.getPages().find(p => p.id === req.arguments.page || p.name === req.arguments.page)
        if (page) ids.push(page.id)
      }
      const loaded = await loadPages(ids)
      if (loaded.refused) return loaded
      return { ...loaded, ...await prepare(req) }
    },
    async visit(member, data) {
      const reply = this.presence(member, data)
      if (!reply.presence) return reply
      const page = people.getStates().get(clients.get(member))?.studioPage
      if (typeof page === 'string' && editor.graph.getNode(page)?.type === 'CANVAS') {
        Object.assign(reply, await loadPages([page]))
      }
      return reply
    },
    agent(actor, leave) {
      const agent = agents.get(actor)
      if (!agent) return {}
      if (leave) agents.delete(actor)
      const presence = publishAgent(agent, leave ? null : agent.client.getLocalState())
      if (leave) {
        people.meta.delete(agent.client.clientID)
        agent.client.doc.destroy()
      }
      return { presence }
    },
    commit, receive, snapshot: checkpoint,
    replay(data) {
      Y.applyUpdateV2(ydoc, data, 'remote')
      Y.applyUpdateV2(shadow, data, 'remote')
      size += data.length
    },
    join: () => ({ vector: Y.encodeStateVector(ydoc), presence: states([...people.getStates().keys()]) }),
    sync(vector) {
      if (vector.length > 1 << 20) throw Error('Invalid vector.')
      let reply
      try { reply = vector.length === 1 && !vector[0] ? full() : compress(Y.encodeStateAsUpdateV2(ydoc, vector)) }
      catch { return null }
      if (reply.length > maxUpdate) return null
      return reply
    },
    presence(member, data) {
      if (data.length > 65536) return {}
      try {
        const reader = decoding.createDecoder(data)
        if (decoding.readVarUint(reader) !== 1) return {}
        const id = decoding.readVarUint(reader)
        const clock = decoding.readVarUint(reader)
        const state = JSON.parse(decoding.readVarString(reader))
        if (decoding.hasContent(reader) || id === people.clientID || [...agents.values()].some(a => a.client.clientID === id) || id > 0xffffffff ||
            !Number.isSafeInteger(clock) || (state !== null && (typeof state !== 'object' || Array.isArray(state)))) return {}
        if (clients.has(member) ? clients.get(member) !== id : [...clients.values()].includes(id)) return {}
        if (state === null && !clients.has(member)) return {}
        awareness.applyAwarenessUpdate(people, data, 'remote')
        if (!people.meta.has(id)) return {}
        clients.set(member, id)
        return { presence: states([id]) }
      } catch { return {} }
    },
    leave(member) {
      const id = clients.get(member)
      if (id === undefined) return {}
      clients.delete(member)
      awareness.removeAwarenessStates(people, [id], 'peer-left')
      const gone = states([id])
      people.meta.delete(id)
      return { gone }
    },
    close() { for (const { client } of agents.values()) client.doc.destroy(); shadow.destroy(); live.close() },
  }
}

// Go sends one request at a time. Binary fields use base64 only on this pipe.
export async function serveRoom(runTool) {
  let room
  async function execute(req) {
    const data = req.data && from64(req.data)
    switch (req.op) {
      case 'open':
        room = await openDrawing({ document: data, name: req.name }, runTool)
        return { snapshot: room.snapshot() }
      case 'restore':
        room = await openDrawing({ snapshot: data }, runTool)
        return {}
      case 'export': return { document: await exportDrawing(data) }
      case 'snapshot': return { snapshot: room.snapshot() }
      case 'ping': return {}
      case 'replay': room.replay(data); return {}
      case 'join': return room.join()
      case 'sync': return { sync: room.sync(data) }
      case 'edit': return room.receive(data, req.compressed, req.readOnly)
      case 'presence': return room.visit(req.member, data)
      case 'agent': return room.agent(req.actor, req.leave)
      case 'leave': return room.leave(req.member)
      case 'prepare': return room.prepare(req)
      case 'commit': return room.commit(data)
      default: throw Error('Bad operation.')
    }
  }
  try {
    for await (const line of createInterface({ input: process.stdin })) {
      const reply = await execute(JSON.parse(line)).catch(error => {
        if (error.code === 'ROOM_TOO_LARGE') return tooLarge
        throw error
      })
      for (const key of ['update', 'vector', 'presence', 'gone', 'sync', 'snapshot', 'document', 'proposal']) {
        if (reply[key]) reply[key] = to64(reply[key])
      }
      process.stdout.write(JSON.stringify(reply) + '\n')
    }
  } finally { room?.close() }
}
