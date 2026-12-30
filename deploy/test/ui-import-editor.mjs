// Executed by Bun in the same editor image as the import adapter. The test
// streams the actual checkout bytes in and receives only the serialized file.
import assert from 'node:assert/strict'
import { createTextActions } from '@open-pencil/core'
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io'
import { readFigFile } from '@open-pencil/core/io/formats/fig'
import { TextEditor } from '@open-pencil/core/text'
import { listPrototypeLinks } from '@open-pencil/scene-graph'
import { getLayerOverride } from '@open-pencil/scene-graph/instances'
import { UndoManager } from '@open-pencil/scene-graph/undo'

const { mode, master, home, instance, receipt } = JSON.parse(process.env.UI_CHECK)
const load = data => readFigFile(new Blob([data]), { populate: 'all' })
const save = async graph => (await new IORegistry(BUILTIN_IO_FORMATS)
  .writeDocument('fig', graph, { renderThumbnail: false })).data
const graph = await load(await Bun.stdin.arrayBuffer())
const layers = (g, id) => g.getChildren(id).flatMap(n => [n, ...layers(g, n.id)])
const texts = (g, id) => layers(g, id).filter(n => n.type === 'TEXT')
function screenPage(g) {
  const section = g.getNode(g.getNode(home).parentId)
  assert.equal(section.type, 'SECTION')
  const page = g.getNode(section.parentId)
  assert.equal(page.type, 'CANVAS')
  return page
}
function inspect(g, label, hint) {
  screenPage(g)
  const button = g.getNode(master)
  assert.equal(button.type, 'COMPONENT')
  assert.equal(g.getNode(instance).componentId, master)
  const prop = button.componentPropertyDefinitions.find(p => p.name === 'Label')
  assert.equal(g.getNode(instance).componentPropertyAssignments[prop.id], '')
  assert.deepEqual(texts(g, master).map(n => n.text), [label, '+'])
  const placed = texts(g, instance)
  assert.deepEqual(placed.map(n => n.text), ['', hint])
  if (hint === 'Mine') {
    assert.equal(getLayerOverride(g, placed[1], 'text'), hint)
  }
  assert.ok(layers(g, receipt).some(n => n.type === 'VECTOR'))
  assert.ok(layers(g, receipt).some(n => n.fills?.some(f => f.type === 'IMAGE')))
  const links = listPrototypeLinks(g, home).filter(l => l.trigger === 'ON_CLICK')
  const orders = layers(g, home).find(n => n.name === 'orders')
  assert.equal(links.length, 2)
  for (const id of [instance, orders.id]) {
    assert.ok(links.some(l => l.nodeId === id && l.destinationId === receipt))
  }
}
if (mode === 'initial') {
  inspect(graph, '1', '+')
} else if (mode === 'edit') {
  inspect(graph, '1', '+')
  // Commit a descendant override using the editor's own text actions.
  const layer = texts(graph, instance)[1]
  const input = new TextEditor({})
  const actions = createTextActions({
    graph, undo: new UndoManager({ apply() { assert.fail("Unexpected undo during a text edit.") } }), state: {},
    getTextEditor: () => input, getRenderer: () => null, getRenderers: () => [],
    requestRender() {}, runLayoutForNode() {}, emitEditorEvent() {},
  })
  actions.startTextEditing(layer.id)
  input.selectAll()
  input.insert('Mine', layer)
  actions.updateTextEditNode(layer.id, { text: input.state.text })
  actions.commitTextEdit()
  const reopened = await load(await save(graph))
  inspect(reopened, '1', 'Mine')
  // A separate, unrelated save on the canvas must survive too.
  const canvas = screenPage(reopened)
  reopened.updateNode(canvas.id, { name: 'Orders by the owner' })
  const data = await save(reopened)
  inspect(await load(data), '1', 'Mine')
  // Bun.write to a pipe that is full starts again from the first byte, so the file would be damaged.
  await new Promise((done, failed) => process.stdout.write(data, error => error ? failed(error) : done()))
} else {
  inspect(graph, '2', 'Mine')
  assert.equal(screenPage(graph).name, 'Orders by the owner')
}
