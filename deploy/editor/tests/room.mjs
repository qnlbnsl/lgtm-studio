// Load this fixture from a copy of the pinned OpenPencil workspace. Its
// network boundary is the same length-prefixed stream as JoinDesignRoom.
import { BUILTIN_IO_FORMATS, IORegistry } from '@open-pencil/core/io'
import { createEditor } from '@open-pencil/core'
import { openCollabRoom, createActionRegistry, COLLAB_ACTIONS as actions } from '@open-pencil/collab'
import { Awareness, encodeAwarenessUpdate } from 'y-protocols/awareness'
import { Doc } from 'yjs'
import { randomUUID } from 'node:crypto'
import assert from 'node:assert/strict'

export function drawing({ roomBytes, roomDecoder }) {
  const generation = randomUUID()
  const editor = createEditor()
  const { graph } = editor
  const pageId = graph.getPages()[0].id
  const layers = ['Subtotal', 'Pay now'].map((name, i) => graph.createNode('RECTANGLE', pageId, {
    name, x: 80, y: 80 + i * 190, width: 320, height: i ? 60 : 160, cornerRadius: 14,
    fills: [{ type: 'SOLID', color: i ? { r: 0.32, g: 0.31, b: 0.8, a: 1 } : { r: 0.2, g: 0.22, b: 0.31, a: 1 },
      visible: true, opacity: 1 }]
  }))
  const members = new Map()
  const agents = ['Layout', 'Checkout'].map((name, i) => {
    const a = new Awareness(new Doc())
    a.setLocalState({
      user: { name, color: i ? { r: 1, g: 0.47, b: 0.19, a: 1 } : { r: 0.12, g: 0.7, b: 0.54, a: 1 } },
      hasFile: true, selection: [layers[i].id], cursor: { pageId, x: 170 + i * 140, y: 140 + i * 155, zoom: 1 }
    })
    return a
  })
  let join, leave
  const registry = createActionRegistry((kind, data, peer) => {
    if (!peer) return
    if (kind === actions.syncStep1) members.get(peer)?.({ case: 'stateVector', value: data })
    if (kind === actions.syncReply) members.get(peer)?.({ case: 'sync', value: { data } })
  })
  const room = openCollabRoom({
    roomId: generation, presence: false,
    joinRoom: () => ({
      onPeerJoin(fn) { join = fn }, onPeerLeave(fn) { leave = fn },
      makeAction: registry.makeAction, discoveryMs: 0, media: null,
      signalingConnected: () => true, async leave() {}
    }),
    editor: {
      graph, get currentPageId() { return editor.state.currentPageId },
      documentName: 'Storefront', setDocumentName(name) { this.documentName = name },
      onDocumentRenamed: () => () => {}, onEditorEvent: editor.onEditorEvent,
      isReadOnly: () => false, isPagePending: editor.isPagePending, switchPage: editor.switchPage,
      requestRender() {}, refreshVariables() {}, refreshDocumentSettings() {}, adoptChanges: fn => fn()
    }
  })
  room.shareDocument()
  return {
    id: layers[0].id,
    async file() {
      const io = new IORegistry(BUILTIN_IO_FORMATS)
      return (await io.writeDocument('fig', graph, { renderThumbnail: false })).data
    },
    open(id, output, readOnly = false) {
      let number = 0n
      const send = frame => output(roomBytes(frame))
      const decode = roomDecoder()
      members.set(id, send)
      send({ case: 'welcome', value: { generation, memberId: id, readOnly, fileName: 'Storefront.fig' } })
      join(id)
      for (const agent of agents) send({ case: 'presence', value: encodeAwarenessUpdate(agent, [agent.clientID]) })
      return {
        receive(bytes) {
          for (const { case: kind, value } of decode(bytes)) {
            if (kind === 'stateVector') registry.deliver(actions.syncStep1, value, id)
            else if (kind === 'presence') {
              registry.deliver(actions.awareness, value, id)
              for (const [member, state] of room.awareness.getStates()) {
                if (member !== room.awareness.clientID) assert.equal(state.user?.name, undefined)
              }
              for (const [peer, deliver] of members) if (peer !== id) deliver({ case: kind, value })
            } else {
              assert.ok(!readOnly && (kind === 'edit' || kind === 'sync'))
              assert.equal(value.number, ++number)
              registry.deliver(kind === 'sync' ? actions.syncReply : actions.yjsUpdate, value.data, id)
              send({ case: 'accepted', value: number })
              for (const [peer, deliver] of members) if (peer !== id) deliver({ case: kind, value: { data: value.data } })
            }
          }
        },
        close() { members.delete(id); leave(id) }
      }
    },
    close() {
      for (const agent of agents) agent.destroy()
      room.dispose()
      editor.dispose()
    }
  }
}
