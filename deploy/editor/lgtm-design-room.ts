// Studio owns the authenticated stream. This tab owns the Yjs document, even
// while the stream is down. A new connection exchanges state vectors with it.
import { ref, watch } from 'vue'
import { COLLAB_ACTIONS as actions, createActionRegistry, RELAY_SERVER_PEER as server } from '@open-pencil/collab'
import { addSession, removeSession } from '@/app/collab/rooms'
import { openRoomSession, type RoomSession } from '@/app/collab/session'
import { downloadBlob, fitPageToViewport } from '@/app/document/io/browser'
import { liveDrawings } from '@/app/document/io/lgtm-design-file'
import { allTabs, closeTab, createTab, getTabById } from '@/app/tabs'
import { PEER_COLORS } from '@/constants'

type Welcome = { generation: string; memberId: string; readOnly: boolean; fileName: string }
type Frame = { epoch: number } & (
  | { kind: 'welcome'; value: Welcome }
  | { kind: 'sync' | 'edit'; value: { data: Uint8Array } }
  | { kind: 'accepted'; value: bigint }
  | { kind: 'stateVector' | 'presence'; value: Uint8Array }
  | { kind: 'saved' | 'saveFailed' | 'refused' | 'lost' | 'file' | 'ended' }
)

function drawing() {
  const tab = createTab()
  // Let Vue mount the workspace before switching the active tool profile.
  queueMicrotask(() => tab.store.setReadOnly(true))
  const status = ref('Joining…')
  const pending = ref(false)
  liveDrawings.set(tab.store.state, { status, pending })
  return { tab, status, pending }
}

// Keep each displaced document available until its copy is downloaded or
// the person explicitly closes its tab. Never merge it into a new generation.
export const copies = ref<string[]>([])
export async function downloadCopy() {
  const id = copies.value[0]
  const old = getTabById(id)
  if (!old) return
  const saved = await old.store.saveFigFileCopy(async (bytes) => {
    downloadBlob(bytes, old.store.state.documentName + '.fig', 'application/octet-stream')
  })
  if (saved) await closeTab(id, 'discard')
}

function connect(port: MessagePort, openFile: () => Promise<void>) {
  let { tab, status, pending } = drawing()
  let session: RoomSession | undefined
  let epoch = 0
  let number = 0n
  let sentSync = false
  let readOnly = true
  let ready = false
  let refused = false
  let joined = (_peer: string) => {}
  let left = (_peer: string) => {}

  function send(kind: string, data: Uint8Array) {
    if (kind === actions.yjsUpdate && !readOnly) pending.value = true
    if (!epoch) return
    if (kind === actions.yjsUpdate || kind === actions.syncReply) {
      if (readOnly || refused) return
      port.postMessage({ epoch, kind: kind === actions.yjsUpdate ? 'edit' : 'sync', number: ++number, data })
      if (kind === actions.syncReply) sentSync = true
    } else if (kind === actions.syncStep1 || kind === actions.awareness) {
      port.postMessage({ epoch, kind: kind === actions.syncStep1 ? 'stateVector' : 'presence', data })
    }
  }
  const registry = createActionRegistry(send)
  const stop = watch(allTabs, () => {
    copies.value = copies.value.filter(id => getTabById(id))
    if (getTabById(tab.id)) return
    stop()
    port.postMessage({ kind: 'close' })
    port.close()
  })

  function welcome(info: Welcome, next: number) {
    if (session && session.roomId !== info.generation) {
      const displaced = tab
      displaced.store.setReadOnly(true)
      status.value = 'The file was replaced.'
      removeSession(session)
      session = undefined
      registry.clear()
      if (pending.value) copies.value.push(displaced.id)
      else void closeTab(displaced.id, 'discard')
      const fresh = drawing()
      tab = fresh.tab
      status = fresh.status
      status.value = 'The file was replaced.'
      pending = fresh.pending
      ready = false
    }
    readOnly = info.readOnly
    refused = false
    if (!session) {
      tab.store.state.documentName = info.fileName.replace(/\.fig$/i, '')
      session = openRoomSession({
        roomId: info.generation, store: tab.store, origin: 'shared', leavable: false,
        holdsDocument: true, studio: true,
        identity: { name: ref('You'), color: PEER_COLORS[parseInt(info.memberId.slice(0, 8), 16) % PEER_COLORS.length] },
        joinRoom: () => ({
          makeAction: registry.makeAction, media: null, discoveryMs: 0,
          signalingConnected: () => epoch !== 0,
          onPeerJoin: fn => { joined = fn },
          onPeerLeave: fn => { left = fn },
          leave: async () => {}
        })
      })
      addSession(session)
      session.onSynced(() => {
        if (!session?.roomHasDocument() || refused) return
        if (!ready) void fitPageToViewport(tab.store)
        ready = true
        tab.store.setReadOnly(readOnly)
        const live = readOnly ? 'Read-only' : 'Live'
        if (status.value !== 'The file was replaced.') status.value = live
        else setTimeout(() => {
          if (epoch === next && status.value === 'The file was replaced.') status.value = live
        }, 3000)
      })
    }
    if (ready) tab.store.setReadOnly(readOnly)
    number = 0n
    sentSync = false
    epoch = next
    joined(server)
  }

  port.onmessage = ({ data: frame }: MessageEvent<Frame>) => {
    if (frame.kind === 'file') {
      // A later page can exceed the room limit. Keep any unsent work open.
      if (session) {
        tab.store.setReadOnly(true)
        removeSession(session)
        if (pending.value) {
          status.value = 'Drawing closed'
          copies.value.push(tab.id)
          return
        }
      }
      void closeTab(tab.id, 'discard')
      void openFile()
      return
    }
    if (frame.kind === 'welcome') return welcome(frame.value, frame.epoch)
    if (frame.kind === 'lost' || frame.kind === 'ended') {
      epoch = 0
      left(server)
      if (frame.kind === 'ended') tab.store.setReadOnly(true)
      status.value = frame.kind === 'ended' ? 'Drawing closed' : 'Reconnecting…'
      return
    }
    if (!epoch || frame.epoch !== epoch) return
    switch (frame.kind) {
      case 'stateVector':
        if (!readOnly) registry.deliver(actions.syncStep1, frame.value, server)
        break
      case 'presence': registry.deliver(actions.awareness, frame.value, server); break
      case 'sync': registry.deliver(actions.syncReply, frame.value.data, server); break
      case 'edit': registry.deliver(actions.yjsUpdate, frame.value.data, server); break
      case 'accepted':
        // Only the sync reply covers edits made while disconnected.
        if (sentSync && frame.value === number) pending.value = false
        break
      case 'refused':
        refused = true
        tab.store.setReadOnly(true)
        status.value = 'Edits were refused.'
        break
      case 'saveFailed': if (!refused) status.value = 'File save failed.'; break
      case 'saved': if (!refused) status.value = readOnly ? 'Read-only' : 'Live'; break
    }
  }
}

export function startDesignRoom(openFile: () => Promise<void>) {
  const origin = new URLSearchParams(location.search).get('lgtm_room')
  if (!origin || window.parent === window) return false
  function receive(event: MessageEvent) {
    if (event.source !== window.parent || event.origin !== origin ||
        event.data !== 'lgtm-design-port' || event.ports.length !== 1) return
    window.removeEventListener('message', receive)
    connect(event.ports[0], openFile)
  }
  window.addEventListener('message', receive)
  window.parent.postMessage('lgtm-design-ready', origin)
  return true
}
