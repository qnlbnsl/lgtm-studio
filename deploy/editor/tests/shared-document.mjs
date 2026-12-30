// Run in the patched upstream workspace. Three independent editor instances share
// a document in memory. No Studio transport, browser, model or public room is involved.
import assert from 'node:assert/strict'
import { openCollabRoom } from '@open-pencil/collab'
import { createEditor } from '@open-pencil/core'
import { createMemoryRooms } from '@open-pencil/test-support/collab/memory-transport'

const network = createMemoryRooms()
const peers = new Set()

function join(name) {
  const editor = createEditor()
  const room = openCollabRoom({
    roomId: 'storefront',
    joinRoom: network.join,
    editor: {
      graph: editor.graph,
      get currentPageId() { return editor.state.currentPageId },
      documentName: 'Storefront',
      setDocumentName(value) { this.documentName = value },
      onDocumentRenamed: () => () => {},
      onEditorEvent: editor.onEditorEvent,
      isReadOnly: () => false,
      isPagePending: editor.isPagePending,
      switchPage: editor.switchPage,
      requestRender() {},
      refreshVariables() {},
      refreshDocumentSettings() {},
      adoptChanges: (apply) => apply(),
    },
  })
  const peer = {
    name, room, editor,
    edit: (action) => editor.recordEdit({ label: name }, () => action(editor.graph)),
    leave() {
      room.dispose()
      editor.dispose()
      peers.delete(peer)
    },
  }
  peers.add(peer)
  return peer
}

try {
  const first = join('Designer A')
  const graph = first.editor.graph
  const card = graph.createNode('RECTANGLE', graph.getPages()[0].id,
    { name: 'Checkout', width: 110, height: 48 })
  first.room.shareDocument()
  const second = join('Designer B')
  const desktop = join('Desktop')

  async function checkCard(name, width, height) {
    await network.settle()
    for (const peer of peers) {
      const layer = peer.editor.graph.getNode(card.id)
      assert.ok(layer, peer.name)
      assert.deepEqual([layer.name, layer.width, layer.height], [name, width, height], peer.name)
    }
  }

  await checkCard('Checkout', 110, 48)
  first.edit((g) => g.updateNode(card.id, { width: 160 }))
  second.edit((g) => g.updateNode(card.id, { height: 52 }))
  desktop.edit((g) => g.updateNode(card.id, { name: 'Pay' }))
  await checkCard('Pay', 160, 52)
  desktop.editor.undo.undo()
  await checkCard('Checkout', 160, 52)

  desktop.edit((g) => g.deleteNode(card.id))
  second.edit((g) => g.updateNode(card.id, { height: 55 }))
  await network.settle()
  for (const peer of peers) assert.ok(!peer.editor.graph.getNode(card.id), peer.name)
  desktop.editor.undo.undo()
  await checkCard('Checkout', 160, 52)

  desktop.leave()
  first.edit((g) => g.updateNode(card.id, { name: 'Payment' }))
  await checkCard('Payment', 160, 52)
  join('Reopened desktop')
  await checkCard('Payment', 160, 52)

  // Both edits land before messages are delivered. Either value can win.
  // Check convergence separately from which designer intended what.
  first.edit((g) => g.updateNode(card.id, { width: 170 }))
  second.edit((g) => g.updateNode(card.id, { width: 180 }))
  await network.settle()
  const winner = graph.getNode(card.id).width
  assert.ok(winner === 170 || winner === 180)
  await checkCard('Payment', winner, 52)
  console.log('Three OpenPencil editors shared edits, undo, deletion and a rejoin.')
} finally {
  for (const peer of peers) peer.leave()
}
