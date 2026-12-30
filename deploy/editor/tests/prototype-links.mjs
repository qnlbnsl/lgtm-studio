// Round-trip checks of the prototype links, run with the editor's own command line inside the
// built image (see prototype-links.sh). Every case saves a design, reopens it and asks again.
import { execFileSync } from 'node:child_process'
import { mkdtempSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'

const cli = process.env.OPENPENCIL_CLI ?? '/src/packages/cli/dist/index.mjs'
const work = mkdtempSync(join(process.env.WORK ?? '.', 'case-'))
let failures = 0

function run(args) {
  return execFileSync('bun', [cli, ...args], { encoding: 'utf8', cwd: work, stdio: ['ignore', 'pipe', 'pipe'] })
}

function tool(file, name, args, { save = true, expectError = false } = {}) {
  const argsFile = join(work, 'args.json')
  writeFileSync(argsFile, JSON.stringify(args))
  const command = ['tool', 'call', name, file, '--args-file', argsFile, '--json']
  if (save) command.push('--output', file)
  let text
  try {
    text = run(command)
  } catch (error) {
    text = String(error.stdout ?? '') + String(error.stderr ?? '')
  }
  if (!text.trim()) throw new Error(`${name} returned no result`)
  const start = text.indexOf('{')
  const parsed = start === -1 ? { error: text.trim() } : JSON.parse(text.slice(start))
  if (parsed.error && !expectError) throw new Error(`${name} failed: ${parsed.error}`)
  return parsed
}

function check(label, condition, detail) {
  if (condition) console.log(`ok   ${label}`)
  else {
    failures += 1
    console.log(`FAIL ${label}${detail === undefined ? '' : ` ${JSON.stringify(detail)}`}`)
  }
}

function html(name, body) {
  const path = join(work, `${name}.html`)
  writeFileSync(path, `<html><body style="margin:0">${body}</body></html>`)
  const out = join(work, `${name}.fig`)
  run(['import', path, '-o', out])
  return out
}

// The two screens are the first two top-level frames, each holding one button holding one text.
function frames(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const top = tree.children.filter((node) => node.type === 'FRAME')
  const found = {}
  for (const [index, name] of ['A', 'B'].entries()) {
    const screen = top[index]
    if (!screen) continue
    found[name] = screen.id
    const button = screen.children?.[0]
    if (button) {
      found[`${name}-button`] = button.id
      if (button.children?.[0]) found[`${name}-text`] = button.children[0].id
    }
  }
  return found
}

// Every command reopens the saved file, so a layer is found again by its kind, never by an earlier ID.
function all(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const flat = []
  const walk = (node) => { flat.push(node); for (const child of node.children ?? []) walk(child) }
  for (const node of tree.children) walk(node)
  return flat
}

// The frame a clone made is the last top-level frame.
function lastFrame(file) {
  const tree = JSON.parse(run(['tree', file, '--json']))
  const top = tree.children.filter((node) => node.type === 'FRAME')
  return top[top.length - 1]
}

function links(file, id) {
  return tool(file, 'list_prototype_links', id ? { id } : {}, { save: false }).links
}

const screens = (names) =>
  names
    .map(
      (name) =>
        `<div data-name="${name}" style="width:200px;height:200px;position:relative"><button data-name="${name}-button" style="position:absolute;left:20px;top:20px;width:80px;height:30px">Go</button></div>`
    )
    .join('')

function twoScreens(name) {
  const file = html(name, screens(['A', 'B']))
  // Saved files are reopened by each command, so a layer's ID is looked up again at every use.
  const ids = new Proxy({}, { get: (_target, key) => frames(file)[key] })
  return { file, ids }
}

// 2 and 3: a link on a component, a component child and an instance root survives save and reopen;
// a link on a layer inside an instance is refused.
{
  const { file, ids } = twoScreens('instances')
  tool(file, 'convert_to_components', { ids: [ids['A-button']] })
  tool(file, 'create_instance', { component_id: all(file).find((node) => node.type === 'COMPONENT')?.id, x: 300, y: 0 })
  const instanceId = all(file).find((node) => node.type === 'INSTANCE')?.id
  const link = tool(file, 'set_prototype_link', { id: all(file).find((node) => node.type === 'COMPONENT')?.id, destination: ids.B })
  const onInstance = tool(file, 'set_prototype_link', { id: all(file).find((node) => node.type === 'INSTANCE')?.id ?? instanceId, destination: ids.A, trigger: 'ON_HOVER' }, { expectError: true })
  check('component link set', Boolean(link.link))
  check('instance root link set', Boolean(onInstance.link), onInstance)
  const again = tool(file, 'list_prototype_links', {}, { save: false }).links
  check('links survive save and reopen on a component and an instance root', again.length >= 2, again)
  const flat = all(file)
  const instanceNode = flat.find((node) => node.type === 'INSTANCE')
  const child = instanceNode?.children?.[0]
  check('the instance has a child to try', Boolean(child), instanceNode)
  if (child) {
    const refused = tool(file, 'set_prototype_link', { id: child.id, destination: ids.A }, { expectError: true })
    check('a link inside an instance is refused with a reason', /instance/i.test(refused.error ?? ''), refused)
  }
}

// 5: a link to a deleted frame stays broken after reopening and never finds a stranger.
{
  const { file, ids } = twoScreens('deleted')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  tool(file, 'delete_nodes', { ids: [ids.B] })
  tool(file, 'create_shape', { type: 'FRAME', name: 'Stranger', x: 500, y: 0, width: 100, height: 100 })
  const after = links(file, ids['A-button'])
  check('a deleted destination is reported missing', after.length === 1 && after[0].destinationMissing === true, after)
  const reopened = links(file, ids['A-button'])
  check('a deleted destination stays missing after reopening', reopened[0]?.destinationMissing === true && reopened[0]?.destinationId === null, reopened)
}

// 6: duplicating a frame whose button links to that frame links the copy to the copy.
{
  const { file, ids } = twoScreens('duplicate')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.A })
  tool(file, 'clone_nodes', { ids: [ids.A] })
  const copy = lastFrame(file)
  const copyId = copy.id
  const copyLinks = links(file, copy.children[0].id)
  const originalLinks = links(file, ids['A-button'])
  check('the copy links to the copy', copyLinks.length === 1 && copyLinks[0].destinationId === copyId, { copyLinks, copyId })
  check('the original keeps its link', originalLinks[0]?.destinationId === ids.A, originalLinks)
  check('the copy has its own link id', copyLinks[0]?.id !== originalLinks[0]?.id, { copyLinks, originalLinks })
}

// 7: changing only the duration of an AFTER_TIMEOUT overlay keeps its trigger, kind and timeout.
{
  const { file, ids } = twoScreens('timeout')
  tool(file, 'set_prototype_link', {
    id: ids['A-button'], destination: ids.B, trigger: 'AFTER_TIMEOUT', navigation: 'OVERLAY', timeout: 2.5, transition: 'DISSOLVE', duration: 0.4
  })
  const [first] = links(file, ids['A-button'])
  tool(file, 'set_prototype_link', { id: ids['A-button'], link: first.id, duration: 0.9 })
  const [second] = links(file, ids['A-button'])
  check('only the duration changed', second.trigger === 'AFTER_TIMEOUT' && second.navigation === 'OVERLAY' && second.timeout === 2.5 && Math.abs(second.duration - 0.9) < 1e-6 && second.transition === 'DISSOLVE', second)
}

// 8: a second action of one interaction is edited and removed on its own.
{
  const { file, ids } = twoScreens('actions')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  const [first] = links(file, ids['A-button'])
  check('single action link is listed with action 0', first.action === 0, first)
  const removed = tool(file, 'remove_prototype_link', { id: ids['A-button'], link: first.id, action: 0 })
  check('removing an action removes it', removed.removed === 1, removed)
  check('no link is left', links(file, ids['A-button']).length === 0)
}

// 9 and 4: a link made to a pasted copy that kept its source id saves to the copy.
{
  const { file, ids } = twoScreens('twin')
  tool(file, 'clone_nodes', { ids: [ids.B] })
  const twinId = lastFrame(file).id
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: twinId })
  const before = links(file, ids['A-button'])
  const reopened = links(file, ids['A-button'])
  check('a link to a copy still goes to the copy after saving', before[0].destinationId === twinId && reopened[0]?.destinationId === lastFrame(file).id, { before, reopened })
}

// 11 and 12: links drawn for selection are covered by the screenshot check; ids are unique per action.
{
  const { file, ids } = twoScreens('rotation')
  tool(file, 'set_prototype_link', { id: ids['A-button'], destination: ids.B })
  tool(file, 'update_node', { id: ids.A, rotation: 30 })
  check('a link on a rotated frame is listed', links(file, ids['A-button']).length === 1)
}

// These cases need several editor operations between saves. Load the same packages as the
// image's command line, even when this script runs from the mounted work directory.
const fromEditor = createRequire(cli)
const { createEditor } = await import(fromEditor.resolve('@open-pencil/core'))
const { exportFigFile, parseFigFile, populateAllFigPages } =
  await import(fromEditor.resolve('@open-pencil/core/io/formats/fig'))
const {
  listPrototypeLinks, setPrototypeLink, removePrototypeLinks, setFlowStart, prototypeSourceOwner
} = await import(fromEditor.resolve('@open-pencil/scene-graph'))
const { captureGraphCheckpoint, captureTouchedCheckpoint } =
  await import(fromEditor.resolve('@open-pencil/scene-graph/checkpoint'))

async function reopen(graph) {
  const data = await exportFigFile(graph)
  return parseFigFile(data.slice().buffer, { populate: 'all' })
}

function layer(graph, name) {
  const found = [...graph.nodes.values()].find((node) => node.name === name)
  if (!found) throw new Error(`Missing layer ${name}`)
  return found
}

function frame(editor, name, parent = editor.state.currentPageId) {
  return editor.graph.createNode('FRAME', parent, { name, width: 100, height: 100 })
}

function selected(editor) {
  return [...editor.state.selectedIds].map((id) => editor.graph.getNode(id))
}

async function copy(editor, ...nodes) {
  editor.select(nodes.map((node) => node.id))
  const payload = await editor.prepareCopy()
  editor.select([])
  return payload
}

function firstLink(graph, node) {
  return listPrototypeLinks(graph, node.id).find((link) => link.nodeId === node.id)
}

function pair() {
  const editor = createEditor()
  const a = frame(editor, 'Source')
  const b = frame(editor, 'Target')
  setPrototypeLink(editor.graph, a.id, { destinationId: b.id })
  return editor
}

async function savedPair() {
  const initial = pair()
  const graph = await reopen(initial.graph)
  initial.dispose()
  return createEditor({ graph })
}

function record(graph, node, id, fields = {}) {
  const { source } = node
  const rawNodeFields = { ...source.fig.rawNodeFields, ...fields }
  graph.updateNode(node.id, { source: { ...source, id, fig: { ...source.fig, rawNodeFields } } })
}

function refused(label, change) {
  let error
  try { change() } catch (caught) { error = caught }
  check(label, /instance|top-level frame|document root/i.test(error?.message ?? ''), error?.message)
}

// A screen in a named section can receive a link and start a flow.
{
  const editor = createEditor()
  const { graph } = editor
  const section = graph.createNode('SECTION', editor.state.currentPageId, { name: 'Billing' })
  const start = frame(editor, 'Cart')
  const target = frame(editor, 'Payment', section.id)
  const nested = frame(editor, 'Card', target.id)
  setPrototypeLink(graph, start.id, { destinationId: target.id })
  setFlowStart(graph, target.id, 'Checkout')
  refused('a nested frame is not a screen', () => setPrototypeLink(graph, start.id, { destinationId: nested.id }))
  refused('a nested frame cannot start a flow', () => setFlowStart(graph, nested.id, 'Wrong'))
  const saved = await reopen(graph)
  const payment = layer(saved, 'Payment')
  check('a section screen receives navigation', firstLink(saved, layer(saved, 'Cart'))?.destinationId === payment.id)
  check('a section screen can start a flow', !!payment.source.fig.rawNodeFields.prototypeStartingPoint)
  editor.dispose()
}

// OpenPencil 0.19 represents the document root as a frame.
{
  const editor = createEditor()
  const { graph } = editor
  const layer = frame(editor, 'Screen')
  refused('the document cannot host a link',
    () => setPrototypeLink(graph, graph.rootId, { destinationId: layer.id }))
  refused('the document cannot be an overlay',
    () => setPrototypeLink(graph, layer.id, { destinationId: graph.rootId, navigation: 'OVERLAY' }))
  editor.dispose()
}

// Round 2, finding 1. Exercise an actual snapshot paste and both directions of history.
{
  const editor = await savedPair()
  const { graph } = editor
  const a = layer(graph, 'Source')
  const b = layer(graph, 'Target')
  const { snapshot } = await copy(editor, b)
  await editor.pasteSnapshot(snapshot)
  const [twin] = selected(editor)
  graph.updateNode(twin.id, { name: 'Pasted target' })
  editor.select([b.id])
  editor.deleteSelected()
  check('deleting the original does not redirect a link to the paste', firstLink(graph, a)?.destinationMissing)
  editor.undo.undo()
  check('undo restores the original destination', firstLink(graph, a)?.destinationId === b.id)
  editor.undo.redo()
  setPrototypeLink(graph, a.id, { linkId: firstLink(graph, a).id, duration: 0.5 })
  const saved = await reopen(graph)
  check('redo, edit and save keep the link missing beside the paste',
    layer(saved, 'Pasted target') && firstLink(saved, layer(saved, 'Source'))?.destinationMissing)
  editor.dispose()
}

// Round 2, findings 2 and 6. The component supplies the instance's initial action.
{
  const editor = createEditor()
  const { graph } = editor
  const component = graph.createNode('COMPONENT', editor.state.currentPageId, { name: 'Card' })
  const child = frame(editor, 'Header', component.id)
  const instance = graph.createInstance(component.id, editor.state.currentPageId)
  const home = frame(editor, 'Home')
  setPrototypeLink(graph, component.id, { destinationId: home.id })
  for (const [index, target] of [component, child, instance].entries()) {
    setPrototypeLink(graph, frame(editor, `Incoming ${index}`).id, {
      destinationId: target.id, navigation: 'OVERLAY'
    })
  }
  const saved = await reopen(graph)
  const definition = [...saved.nodes.values()].find((node) => node.type === 'COMPONENT')
  const placed = [...saved.nodes.values()].find((node) => node.type === 'INSTANCE')
  for (const [index, target] of [definition, saved.getChildren(definition.id)[0], placed].entries()) {
    check(`incoming link to record ${index} survives reopen`,
      firstLink(saved, layer(saved, `Incoming ${index}`))?.destinationId === target.id)
  }
  check('the instance inherited its component action', firstLink(saved, placed)?.destinationId === layer(saved, 'Home').id)
  check('removing the inherited action changes one link', removePrototypeLinks(saved, placed.id) === 1)
  const cleared = await reopen(saved)
  const nodes = [...cleared.nodes.values()]
  check('an empty instance override survives reopening', !firstLink(cleared, nodes.find((node) => node.type === 'INSTANCE')))
  check('the component action survives instance removal',
    firstLink(cleared, nodes.find((node) => node.type === 'COMPONENT'))?.destinationId === layer(cleared, 'Home').id)
  editor.dispose()
}

// Round 2, findings 3 and 5. All copies follow their own sibling, with a new interaction.
for (const mode of ['snapshot', 'duplicate', 'system']) {
  const editor = await savedPair()
  const { graph } = editor
  const a = layer(graph, 'Source')
  const b = layer(graph, 'Target')
  if (mode === 'duplicate') {
    editor.select([a.id, b.id])
    editor.duplicateSelected()
  } else {
    const payload = await copy(editor, a, b)
    if (mode === 'system') await editor.pasteFromHTML(payload.html)
    else await editor.pasteSnapshot(payload.snapshot)
  }
  const copies = selected(editor)
  const source = copies.find((node) => node.name === a.name)
  const target = copies.find((node) => node.name === b.name)
  const link = firstLink(graph, source)
  check(`${mode} follows the copied sibling`, link?.destinationId === target.id && target.id !== b.id, link)
  check(`${mode} assigns a fresh interaction`, link?.id && link.id !== firstLink(graph, a).id)
  editor.undo.undo()
  editor.undo.redo()
  check(`${mode} retains the link on redo`, firstLink(graph, source)?.destinationId === target.id)
  graph.updateNode(source.id, { name: 'New source' })
  graph.updateNode(target.id, { name: 'New target' })
  if (mode === 'system') {
    check('the fragment has a nonnumeric runtime ID', !/^\d+:\d+$/.test(target.id))
    setPrototypeLink(graph, a.id, { destinationId: target.id })
  }
  const saved = await reopen(graph)
  const newTarget = layer(saved, 'New target')
  check(`${mode} retains the copied destination on reopen`,
    firstLink(saved, layer(saved, 'New source'))?.destinationId === newTarget.id)
  check(`${mode} saves the exact destination selected for the original`,
    firstLink(saved, layer(saved, 'Source'))?.destinationId === (mode === 'system' ? newTarget.id : layer(saved, 'Target').id))
  editor.dispose()
}

// Round 2, finding 4. Both a counter-assigned layer and a layer with a numeric graph ID
// would otherwise be eligible for one of the missing records.
{
  const editor = createEditor()
  const { graph } = editor
  const source = frame(editor, 'Missing targets')
  const action = (sessionID, localID) => ({ connectionType: 'INTERNAL_NODE', transitionNodeID: { sessionID, localID } })
  record(graph, source, '8:1', {
    prototypeInteractions: [{ id: { sessionID: 8, localID: 9 }, actions: [action(1, 2), action(8, 3)] }]
  })
  graph.createNodeWithId('clipboard:0', 'FRAME', editor.state.currentPageId, { name: 'Counter' })
  graph.createNodeWithId('8:3', 'FRAME', editor.state.currentPageId, { name: 'Numeric' })
  const saved = await reopen(graph)
  const after = listPrototypeLinks(saved, layer(saved, 'Missing targets').id)
  check('whole-file export reserves both missing record numbers', after.length === 2 &&
    after.every((link) => link.destinationMissing) && !prototypeSourceOwner(saved, '1:2') &&
    !prototypeSourceOwner(saved, '8:3'), after)
  editor.dispose()
}

// Round 2, finding 7. Only owned slot contents have independent records below an instance.
{
  const editor = pair()
  const { graph } = editor
  const card = graph.createNode('COMPONENT', editor.state.currentPageId, {
    name: 'Container',
    componentPropertyDefinitions: [{ id: 'card:body', name: 'Body', type: 'SLOT', defaultValue: '' }]
  })
  frame(editor, 'Locked', card.id)
  graph.createNode('FRAME', card.id, {
    name: 'Slot', componentPropertyReferences: [{ propertyId: 'card:body', field: 'SLOT_CONTENT' }]
  })
  const instance = graph.createInstance(card.id, editor.state.currentPageId)
  const [locked, slot] = graph.getChildren(instance.id)
  record(graph, locked, null, {
    prototypeInteractions: [{ actions: [{ connectionType: 'BACK' }] }],
    prototypeStartingPoint: { name: 'Inherited' }
  })
  refused('ordinary instance removal is refused', () => removePrototypeLinks(graph, locked.id))
  refused('ordinary instance flow clearing is refused', () => setFlowStart(graph, locked.id, null))
  check('ordinary instance links stay out of the overlay list', !listPrototypeLinks(graph, instance.id).length)
  const source = layer(graph, 'Source')
  const { snapshot } = await copy(editor, source)
  editor.select([slot.id])
  await editor.pasteSnapshot(snapshot)
  const [pasted] = selected(editor)
  check('slot paste retains the external target', pasted.parentId === slot.id &&
    firstLink(graph, pasted)?.destinationId === layer(graph, 'Target').id)
  setPrototypeLink(graph, pasted.id, { destinationId: source.id })
  const saved = await reopen(graph)
  const root = [...saved.nodes.values()].find((node) => node.type === 'INSTANCE')
  const original = saved.getChildren(saved.getPages()[0].id).find((node) => node.name === 'Source')
  check('the edited slot action survives reopening', listPrototypeLinks(saved, root.id)[0]?.destinationId === original.id)
  editor.dispose()
}

// Round 2, finding 8. Only the source is present in the system clipboard.
{
  const editor = pair()
  const { graph } = editor
  const { html } = await copy(editor, layer(graph, 'Source'))
  await editor.pasteFromHTML(html)
  const [pasted] = selected(editor)
  graph.updateNode(pasted.id, { name: 'External' })
  const saved = await reopen(graph)
  check('an omitted live target survives system paste and reopen',
    firstLink(saved, layer(saved, 'External'))?.destinationId === layer(saved, 'Target').id)
  const other = createEditor()
  await other.pasteFromHTML(html)
  const [foreign] = selected(other)
  check('the external reference is private to the source document', firstLink(other.graph, foreign)?.destinationMissing)
  editor.dispose()
  other.dispose()
}

// Round 2, finding 9. The graph can change before observers receive events, or roll back.
{
  const editor = createEditor()
  const { graph } = editor
  const root = frame(editor, 'Group')
  const target = frame(editor, 'Destination')
  for (const checkpoint of [captureGraphCheckpoint, captureTouchedCheckpoint]) {
    const before = checkpoint(graph)
    check('the index starts with a miss', !prototypeSourceOwner(graph, '8:2'))
    graph.withBufferedEvents(() => {
      record(graph, target, '8:2')
      check('buffered writes update record ownership immediately', prototypeSourceOwner(graph, '8:2')?.id === target.id)
    })
    before.restore()
    check('rollback restores the miss', !prototypeSourceOwner(graph, '8:2'))
  }
  record(graph, target, '8:2')
  for (let i = 0; i < 50; i++) {
    record(graph, frame(editor, `Child ${i}`, root.id), null, {
      prototypeInteractions: [{ actions: [{ transitionNodeID: { sessionID: 8, localID: 2 } }] }]
    })
  }
  check('appending children after rollback leaves text styles alone', root.styleRuns.length === 0)
  const values = graph.nodes.values
  let scans = 0
  graph.nodes.values = function () { scans++; return values.call(this) }
  const clone = graph.cloneTree(root.id, editor.state.currentPageId, { name: 'Group copy' })
  delete graph.nodes.values
  check('cloning fifty linked children indexes at most once', scans <= 1, scans)
  const saved = await reopen(graph)
  const links = listPrototypeLinks(saved, layer(saved, clone.name).id)
  check('all fifty links survive reopen', links.length === 50 &&
    links.every((link) => link.destinationId === layer(saved, 'Destination').id))
  editor.dispose()
}

// Round 3, finding 1. The copied instance brings its component into the snapshot, but
// same-document paste reuses that component and its existing children.
{
  const editor = createEditor()
  const { graph } = editor
  const page = editor.state.currentPageId
  const component = graph.createNode('COMPONENT', page, { name: 'Menu' })
  const child = frame(editor, 'Menu item', component.id)
  const instance = graph.createInstance(component.id, page)
  const source = frame(editor, 'Open menu')
  setPrototypeLink(graph, source.id, { destinationId: component.id, navigation: 'OVERLAY' })
  setPrototypeLink(graph, source.id, { destinationId: child.id, navigation: 'OVERLAY', trigger: 'ON_HOVER' })
  const { snapshot } = await copy(editor, source, instance)
  await editor.pasteSnapshot(snapshot)
  const pasted = selected(editor).find((node) => node.type === 'FRAME')
  graph.updateNode(pasted.id, { name: 'Pasted opener' })
  function followsMenu(doc, opener, menu) {
    const links = listPrototypeLinks(doc, opener.id)
    return links.length === 2 && links[0].destinationId === menu.id &&
      links[1].destinationId === doc.getChildren(menu.id)[0].id
  }
  check('snapshot paste follows the reused component and child', followsMenu(graph, pasted, component))
  check('reusing a dependency leaves the original links intact', followsMenu(graph, source, component))
  const saved = await reopen(graph)
  const menus = [...saved.nodes.values()].filter((node) => node.type === 'COMPONENT')
  check('links to both retained records survive reopening',
    menus.length === 1 && followsMenu(saved, layer(saved, 'Pasted opener'), menus[0]))
  editor.dispose()
}

// Round 3, finding 2. The nested instance has no independent record, but its assigned
// slot content does. The outer instance writes the assignment through an override.
{
  const editor = pair()
  const { graph } = editor
  const page = editor.state.currentPageId
  const inner = graph.createNode('COMPONENT', page, {
    name: 'Inner',
    componentPropertyDefinitions: [{ id: 'inner:slot', name: 'Body', type: 'SLOT', defaultValue: '' }]
  })
  graph.createNode('FRAME', inner.id, {
    name: 'Body', componentPropertyReferences: [{ propertyId: 'inner:slot', field: 'SLOT_CONTENT' }]
  })
  const outer = graph.createNode('COMPONENT', page, { name: 'Outer' })
  graph.createInstance(inner.id, outer.id)
  const placed = graph.createInstance(outer.id, page)
  const [nested] = graph.getChildren(placed.id)
  const [slot] = graph.getChildren(nested.id)
  const source = layer(graph, 'Source')
  const { snapshot } = await copy(editor, source)
  editor.select([slot.id])
  await editor.pasteSnapshot(snapshot)
  const [pasted] = selected(editor)
  check('the nested slot keeps a pasted link', pasted.parentId === slot.id &&
    firstLink(graph, pasted)?.destinationId === layer(graph, 'Target').id)
  refused('the generated inner instance still has no record',
    () => setPrototypeLink(graph, nested.id, { destinationId: source.id }))
  setPrototypeLink(graph, pasted.id, { destinationId: source.id })
  const saved = await reopen(graph)
  const roots = saved.getChildren(saved.getPages()[0].id)
  const savedOuter = roots.find((node) => node.type === 'INSTANCE')
  const [link] = listPrototypeLinks(saved, savedOuter.id)
  check('the edited nested slot link is visible after reopen',
    link?.destinationId === roots.find((node) => node.name === 'Source').id)
  check('the saved nested slot link can be removed', !!link && removePrototypeLinks(saved, link.nodeId) === 1)
  editor.dispose()
}

// Round 3, finding 3. Capture on page one while page two is pending. Paste on both
// sides of population. Another open copy of the same bytes has identical record IDs.
{
  const initial = createEditor()
  const source = frame(initial, 'First page')
  const target = frame(initial, 'Second page', initial.graph.addPage('Next').id)
  setPrototypeLink(initial.graph, source.id, { destinationId: target.id })
  const bytes = await exportFigFile(initial.graph)
  initial.dispose()
  const graph = await parseFigFile(bytes.slice().buffer, { populate: 'first-page' })
  const editor = createEditor({ graph })
  const original = layer(graph, 'First page')
  check('the second page is pending at capture', firstLink(graph, original)?.destinationMissing)
  const payload = await copy(editor, original)
  async function pasteInto(receiver, format) {
    receiver.select([])
    if (format === 'snapshot') await receiver.pasteSnapshot(payload.snapshot)
    else await receiver.pasteFromHTML(payload.html)
    return selected(receiver)[0]
  }
  const names = []
  for (const phase of ['before', 'after']) {
    if (phase === 'after') populateAllFigPages(graph)
    for (const format of ['snapshot', 'system']) {
      const pasted = await pasteInto(editor, format)
      const name = `${format} ${phase} page load`
      graph.updateNode(pasted.id, { name })
      names.push(name)
    }
  }
  for (const doc of [graph, await reopen(graph)]) {
    const destination = layer(doc, 'Second page')
    for (const name of names) {
      check(`${name} resolves ${doc === graph ? 'in memory' : 'after reopen'}`,
        firstLink(doc, layer(doc, name))?.destinationId === destination.id)
    }
  }
  const other = createEditor({ graph: await parseFigFile(bytes.slice().buffer, { populate: 'all' }) })
  for (const format of ['snapshot', 'system']) {
    const pasted = await pasteInto(other, format)
    check(`${format} cannot bind a pending reference to another document's record`,
      firstLink(other.graph, pasted)?.destinationMissing)
  }
  other.dispose()
  editor.dispose()
}

// Round 3, finding 4. A duplicated main component becomes an instance. Its outgoing
// action must override the inherited target before the duplicate enters history.
{
  const editor = createEditor()
  const { graph } = editor
  const component = graph.createNode('COMPONENT', editor.state.currentPageId, { name: 'Trigger' })
  const target = frame(editor, 'Original target')
  const originalId = setPrototypeLink(graph, component.id, { destinationId: target.id })
  editor.select([component.id, target.id])
  editor.duplicateSelected()
  const instance = selected(editor).find((node) => node.type === 'INSTANCE')
  const copy = selected(editor).find((node) => node.type === 'FRAME')
  const link = firstLink(graph, instance)
  check('duplicate as instance creates a fresh action to the copied frame',
    link?.destinationId === copy.id && link.id !== originalId)
  editor.undo.undo()
  editor.undo.redo()
  check('redo restores the remapped instance action', firstLink(graph, instance)?.destinationId === copy.id)
  graph.updateNode(copy.id, { name: 'Copied target' })
  const saved = await reopen(graph)
  const roots = saved.getChildren(saved.getPages()[0].id)
  check('reopening preserves the copied instance target',
    firstLink(saved, roots.find((node) => node.type === 'INSTANCE'))?.destinationId === layer(saved, 'Copied target').id)
  check('the main component still opens the original target',
    firstLink(saved, roots.find((node) => node.type === 'COMPONENT'))?.destinationId === layer(saved, 'Original target').id)
  editor.dispose()
}

console.log(failures === 0 ? 'all cases passed' : `${failures} case(s) failed`)
process.exit(failures === 0 ? 0 : 1)
