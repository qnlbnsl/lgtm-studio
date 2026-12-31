// Install the checkout binding at the pinned editor's successful read and regular Save, and keep
// the editor's own first-run questions closed, since LGTM Studio embeds it in its design screen.
import { constants, copyFileSync, readFileSync, rmSync, writeFileSync } from 'node:fs'

const binding = '@/app/document/io/lgtm-design-file'
const files = 'src/app/shell/menu/files.ts'
const source = 'src/app/document/io/source/actions.ts'

function replace(path, from, to) {
  const text = readFileSync(path, 'utf8')
  const position = text.indexOf(from)
  if (position === -1 || text.indexOf(from, position + from.length) !== -1) {
    throw new Error(`The OpenPencil integration point changed in ${path}.`)
  }
  writeFileSync(path, text.slice(0, position) + to + text.slice(position + from.length))
}

// A file of ours goes where upstream has none; an upstream file of that name stops the build.
function add(name, destination) {
  copyFileSync(new URL(`./${name}`, import.meta.url), destination, constants.COPYFILE_EXCL)
}

function insertAfter(path, existing, extra) {
  replace(path, existing, `${existing}\n${extra}`)
}

add('lgtm-design-file.ts', 'src/app/document/io/lgtm-design-file.ts')

// The desktop serves a drawing over HTTP on the packaged editor's own origin.
// Keep the upstream HTTPS requirement for every other web link.
replace('src/app/document/io/web-link.ts', "  if (url.protocol !== 'https:' ||", `  const key = params.get('lgtm_frame')
  const localDrawing = url.protocol === 'http:' && url.origin === window.location.origin &&
    url.hostname.endsWith('.localhost') && key && url.searchParams.get('lgtm_frame') === key &&
    /^\\/files\\/[^/]+\\.(fig|pen)$/i.test(url.pathname)
  if ((!localDrawing && url.protocol !== 'https:') ||`)

// Use OpenPencil's own close check across all tabs. It accounts for edits made during a
// save, undo, Save As and closing a tab. The frame has no referrer, so its parent origin
// is unknown. Send just the flag, never a document name, address or frame key.
const layout = 'src/views/EditorLayout.vue'
insertAfter(layout, "import { useDocumentCloseProtection } from '@/app/document/close/use'",
  "import { pageAsksBeforeLeaving } from '@/app/document/close/exit'")
insertAfter(layout, 'useDocumentCloseProtection()', `if (window.parent !== window && new URLSearchParams(window.location.search).has('lgtm_frame')) {
  watch(pageAsksBeforeLeaving, (dirty) => {
    window.parent.postMessage({ type: 'lgtm-design-dirty', dirty }, '*')
  }, { immediate: true })
}`)

// A fresh browser profile would open OpenPencil's artificial-intelligence welcome as a modal dialog
// over the design, on every display port, since each port is its own origin with its own storage.
replace('src/views/WorkspaceView.vue', `const welcomeShown =
  createdInitialTab && (route.path === '/' || route.meta.demo) && !appRuntimeConfig.test
    ? offerAISetupOnFirstRun({ inTour: route.meta.demo === true })
    : false`, `const welcomeShown = false && offerAISetupOnFirstRun({ inTour: route.meta.demo === true })`)
// A build without a funding file asks for no donations, which the editor would otherwise ask inside
// LGTM Studio three days after the first launch.
rmSync('.github/FUNDING.yml')

// The embedded editor reaches only its own display port. OpenPencil's desktop bridge listens on the
// computer that runs the browser, so a browser build neither starts nor probes it: the start skips
// it, and a health check from Settings answers that no bridge runs, without a request.
replace('src/views/WorkspaceView.vue',
  "import { startMCPRuntime, stopMCPRuntime } from '@/app/automation/mcp/runtime'",
  "import { localMCPAvailable, startMCPRuntime, stopMCPRuntime } from '@/app/automation/mcp/runtime'")
replace('src/views/WorkspaceView.vue', '  await startMCPRuntime(getActiveStore)\n',
  '  if (localMCPAvailable()) await startMCPRuntime(getActiveStore)\n')
replace('src/app/automation/mcp/health.ts', `): Promise<AutomationHealth | null> {
  try {
    const headers = authToken`, `): Promise<AutomationHealth | null> {
  if (!import.meta.env.DEV && !canRunHostProcesses()) return null
  try {
    const headers = authToken`)
// Fonts come from the image only: the bundled faces and the stand-ins. Online font providers start
// off, so the editor lists no Fontsource families, and the browser's font fetch refuses every other
// host even when the owner turns them on in Settings.
replace('src/app/editor/fonts/index.ts', `/** Online fonts are on until turned off in Settings. */
export const DEFAULT_ONLINE_FONTS = true`, `/** Online fonts are off in LGTM Studio's editor; its image serves the fonts it draws with. */
export const DEFAULT_ONLINE_FONTS = false`)
replace('src/app/editor/fonts/browser-fetch.ts', `const ALLOWED_WEB_FONT_HOSTS = new Set([
  'api.fontsource.org',
  'cdn.jsdelivr.net',
  'fonts.googleapis.com',
  'fonts.google.com',
  'fonts.gstatic.com'
])`, 'const ALLOWED_WEB_FONT_HOSTS = new Set<string>()')

insertAfter(files, "import { notificationMessages } from '@/app/i18n/notifications'",
  `import { designFiles, frameDesignFile } from '${binding}'`)
replace(files, '  return openFileInNewTab(file, { path: url.href, signal: init?.signal ?? undefined })', `  const design = frameDesignFile(url, response, window.location.origin)
  if (design) designFiles.set(file, design)
  return openFileInNewTab(file, { path: url.href, signal: init?.signal ?? undefined })`)

// A Save queued while a large drawing is being prepared runs at load.complete(),
// before openFileInNewTab resolves. Bind the exact File when its tab adopts it.
const opening = 'src/app/tabs/open/file.ts'
insertAfter(opening, "import { documentAssetReader } from '@/app/document/io/assets'",
  `import { designFiles } from '${binding}'
import { toast } from '@/app/shell/ui'`)
insertAfter(opening, '      store.setDocumentSource(file.name, sourceFormat, handle, path, modified)', `      const design = designFiles.get(file)
      if (design) {
        designFiles.set(store.state, design)
        if (design.notice) toast.info(design.notice)
      }`)

insertAfter(source, "import { createDocumentChanges } from '@/app/document/io/changes'",
  `import { designFiles } from '${binding}'`)
insertAfter(source, "import { cacheRecentFileCover, drawHomeCardCover } from '@/app/recent-files'",
  "import { toast } from '@/app/shell/ui'")
replace(source, '    const isFig = sourceFormat', '    designFiles.delete(state)\n    const isFig = sourceFormat')
replace(source, '    saveFigFile: () => saveAndTrack(saveFigFile),\n    saveFigFileAs: () => saveAndTrack(saveFigFileAs),', `    saveFigFile: () => saveAndTrack(async () => {
      const design = designFiles.get(state)
      if (!design) return saveFigFile()
      const version = changes.revision()
      try {
        if (!(await design.save(version, () => exportFigFile(editor.graph, figExportOptions())))) return false
      } catch (error) {
        toast.error(error instanceof Error ? error.message : 'The design file could not be saved.')
        return false
      }
      setSavedVersion(version)
      await recovery.markProtectedVersion(version).catch((error: unknown) => {
        console.warn('[Recovery] Cleanup after document write failed:', error)
      })
      return true
    }),
    saveFigFileAs: () => saveAndTrack(async () => {
      const saved = await saveFigFileAs()
      if (saved) designFiles.delete(state)
      return saved
    }),`)

// OpenPencil 0.19 clones text overrides before updating the instance and compares both
// export passes with one FigBlobTable, replacing the two former archive patches.

// Skia rounds the height of a line of text to a whole pixel. The archive kept the rounded height,
// and the reader takes a first line below the text's line height for the real one, so each save
// and read moved the lines of a text with a height such as 14.3 closer together. The archive
// keeps the text's own line height instead.
const shape = 'packages/core/src/canvas/text/shape.ts'
insertAfter(shape, "import type { SceneNode } from '@open-pencil/scene-graph'",
  "import { lineStepPixels } from '@open-pencil/scene-graph/text'")
replace(shape, '        lineHeight: line.height,',
  '        lineHeight: Math.max(line.height, lineStepPixels(node.lineHeight, node.fontSize) ?? 0),')

// Prototype links: a layer's click opens a frame, kept in the .fig file in Figma's own form
// (`prototypeInteractions`, with the flow start in `prototypeStartingPoint`), which the editor
// already carries unread. The model lives in the scene graph package, where the copy of a layer
// and the save of a file can reach it; the four tools, the connector drawn for a selected layer
// and the saved-GUID remap are LGTM Studio's, and each is reached from the editor at one place.
const core = 'packages/core/src'
add('prototype.ts', 'packages/scene-graph/src/prototype.ts')
add('prototype-tools.ts', `${core}/tools/prototype.ts`)
add('prototype-overlay.ts', `${core}/canvas/overlays/prototype-links.ts`)
add('prototype-export.ts', 'packages/fig/src/node-change/export/prototype.ts')

replace('packages/scene-graph/src/index.ts', "export { generateId, setIdSession } from './ids'",
  "export { generateId, setIdSession } from './ids'\nexport * from './prototype'")
// Invalidate at the mutation, before buffered events. Ordinary link edits keep the source ID.
// Both checkpoint restorers put back the map and node properties directly.
const scene = 'packages/scene-graph/src'
const graph = `${scene}/graph.ts`
// A restored checkpoint can share one cloned, unfrozen empty list between childIds
// and styleRuns. Always allocate the first child's list before later appends mutate it.
replace(graph, "import { CONTAINER_TYPES, createDefaultNode, isSharedEmpty } from './node-defaults'",
  "import { CONTAINER_TYPES, createDefaultNode } from './node-defaults'")
replace(graph, 'if (isSharedEmpty(parent.childIds))', 'if (parent.childIds.length === 0)')
insertAfter(graph, '  nodes = new Map<string, SceneNode>()', '  prototypeOwners: Map<string, string> | undefined')
replace(graph, '    this.nodes.set(node.id, node)',
  `    if (node.source.id || this.nodes.get(node.id)?.source.id) this.prototypeOwners = undefined
    this.nodes.set(node.id, node)`)
insertAfter(graph, '    this.nodes.delete(id)', '    if (node.source.id) this.prototypeOwners = undefined')
replace(graph, '    Object.assign(node, changes)',
  `    if ('source' in changes && changes.source?.id !== node.source.id) this.prototypeOwners = undefined
    Object.assign(node, changes)`)
for (const anchor of [
  '    restoreObjects(graph.nodes, snapshot.nodes, nodeRefs)',
  '    const { removed, readded } = restoreNodeMap()'
]) insertAfter(`${scene}/checkpoint.ts`, anchor, '    graph.prototypeOwners = undefined')
insertAfter('packages/fig/src/document/load-transaction.ts', '      for (const recorder of recorders) recorder.undo()',
  '      graph.prototypeOwners = undefined')

// Retain the record identity and actions of components, instance roots and owned slot content.
// A generated instance child only draws its component layer. It cannot own that layer's GUID.
const materialize = 'packages/fig/src/instance-overrides/materialize-instance.ts'
replace(materialize, '    const metadata = occurrenceMetadata(current, converted)',
  `    const metadata = occurrenceMetadata(current, converted)
    if (!container || inContent) {
      metadata.id = current.sourceId
      const record: Record<string, unknown> = current.properties
      for (const field of ['prototypeInteractions', 'prototypeStartingPoint']) {
        if (record[field] !== undefined) {
          metadata.fig.rawNodeFields = { ...metadata.fig.rawNodeFields, [field]: structuredClone(record[field]) }
        }
      }
    }`)

// A nested instance can write its assigned slot through both the property and its
// override. Both assignments refer to the same records, which must be emitted once.
const slots = 'packages/fig/src/node-change/export/slots.ts'
insertAfter(slots, "import type { KiwiNodeChange, SceneNodeToKiwiContext } from './context'",
  'const writtenSlots = new WeakMap<KiwiNodeChange[], Map<string, GUID>>()')
insertAfter(slots, '  if (!sink || !frame) return null',
  `  let written = writtenSlots.get(sink)
  if (!written) writtenSlots.set(sink, written = new Map<string, GUID>())
  const prior = written.get(frame.id)
  if (prior) return { defID, varValue: slotContentValue(prior) }`)
insertAfter(slots, '  markSlotContent(root)', '  written.set(frame.id, root.guid)')

// Collect every cloned subtree before resolving links across selected roots. Other references
// keep the editor's per-tree semantics, including duplication of a component as an instance.
const copied = `${scene}/transfer/copied.ts`
insertAfter(copied, "import type { SceneGraph } from '../graph'",
  "import { remapCopiedPrototypeLinks } from '../prototype'")
insertAfter(copied, '  followTextLinks?: boolean', '  prototypeIds?: Map<string, string>')
replace(copied,
  "    if (Object.keys(changes).length > 0) graph.updateNode(node.id, changes)\n  }\n}",
  `    if (Object.keys(changes).length > 0) graph.updateNode(node.id, changes)
  }
  if (options.prototypeIds) {
    for (const [original, copy] of mappedIds) options.prototypeIds.set(original, copy)
  } else remapCopiedPrototypeLinks(graph, mappedIds)
}`)
replace(graph, `    overrides: Partial<SceneNode> = {}
  ): SceneNode | null {
    const source = this.nodes.get(sourceId)`, `    overrides: Partial<SceneNode> = {},
    prototypeIds?: Map<string, string>
  ): SceneNode | null {
    const source = this.nodes.get(sourceId)`)
replace(graph, '    remapCopiedReferences(this, ids)', '    remapCopiedReferences(this, ids, { prototypeIds })')

const clipboard = `${core}/editor/clipboard.ts`
insertAfter(clipboard, "import { isEqual, uniq } from 'es-toolkit'",
  "import { remapCopiedPrototypeLinks } from '@open-pencil/scene-graph'")
replace(clipboard, '  position: Vector\n): SceneNode | null {',
  '  position: Vector,\n  prototypeIds?: Map<string, string>\n): SceneNode | null {')
replace(clipboard, '    return ctx.graph.createInstance(node.id, parentId, { name: node.name, ...position })',
  `    const instance = ctx.graph.createInstance(node.id, parentId, { name: node.name, ...position })
    if (instance && !prototypeIds) {
      remapCopiedPrototypeLinks(ctx.graph, new Map([[node.id, instance.id]]))
    }
    return instance`)
replace(clipboard, '  return ctx.graph.cloneTree(node.id, parentId, { name: node.name, ...position })',
  '  return ctx.graph.cloneTree(node.id, parentId, { name: node.name, ...position }, prototypeIds)')
insertAfter(clipboard, '    const newRootIds: string[] = []', '    const prototypeIds = new Map<string, string>()')
replace(clipboard, '      const clone = duplicateNode(ctx, node, parentId, position)',
  '      const clone = duplicateNode(ctx, node, parentId, position, prototypeIds)')
replace(clipboard, `      newRootIds.push(clone.id)
    }`, `      newRootIds.push(clone.id)
      prototypeIds.set(node.id, clone.id)
    }
    remapCopiedPrototypeLinks(ctx.graph, prototypeIds)`)

// Both clipboard formats start with references resolved against the live document.
const snapshot = `${core}/editor/clipboard/snapshot.ts`
insertAfter(snapshot, "import { copyImages } from '@open-pencil/scene-graph/images'",
  "import { capturePrototypeLinks } from '@open-pencil/scene-graph'")
replace(snapshot, '    return tree', '    copies.push(tree)\n    return tree')
insertAfter(snapshot, '  const capturedNodes: SceneNode[] = []', '  const copies: SceneNode[] = []')
insertAfter(snapshot, '  for (const node of nodes) visitReferences(node)', '  capturePrototypeLinks(graph, copies)')
replace(clipboard, `      ctx.graph.createNodeWithId(id, source.type, parentId, {
        ...structuredClone(rest),`,
  `      const props = structuredClone(rest)
      props.source.id = null
      props.source.orderKey = null
      ctx.graph.createNodeWithId(id, source.type, parentId, {
        ...props,`)
replace(clipboard, '      keepPastedBoundPaints(ctx.graph, copiedIds, applied)',
  '      remapCopiedPrototypeLinks(ctx.graph, copiedIds, true)\n      keepPastedBoundPaints(ctx.graph, copiedIds, applied)')

const transfer = `${scene}/transfer/plan.ts`
insertAfter(transfer, "import { prepareNodeTransfer } from './nodes'",
  "import { transferPrototypeLinks } from '../prototype'")
replace(transfer, `    nodes: ordered.map((node) => ({
      id: mapped(node.id),
      type: node.type,
      parentId: destinationParent(node),
      props: withStyleId(
        node,
        prepareNodeTransfer(node, references, { releaseUncarriedVariables: true }),
        styles
      )
    })),`, `    nodes: ordered.map((node) => {
      const props = withStyleId(
        node,
        prepareNodeTransfer(node, references, { releaseUncarriedVariables: true }),
        styles
      )
      transferPrototypeLinks(source, target, node, props, nodes)
      return { id: mapped(node.id), type: node.type, parentId: destinationParent(node), props }
    }),`)

// Reserve missing destinations before both numeric graph IDs and counter GUIDs are assigned.
const setup = `${core}/io/formats/fig/export/setup.ts`
insertAfter(setup, "import { ownsSlotContent } from '@open-pencil/scene-graph/slots'",
  "import { missingPrototypeGuids } from '@open-pencil/scene-graph'")
insertAfter(setup, '  const assignedGuidValues = new Set<string>()',
  `  for (const id of missingPrototypeGuids(graph, options.recordOwners)) {
    assignedGuidValues.add(id)
    const guid = parseGuidOrNull(id)
    if (guid && guid.sessionID <= 1) localIdCounter.value = Math.max(localIdCounter.value, guid.localID + 1)
  }`)

const registry = `${core}/tools/registry/extended.ts`
replace(registry, "import type { ToolDef } from '#core/tools/schema'",
  "import { PROTOTYPE_TOOLS } from '#core/tools/prototype'\nimport type { ToolDef } from '#core/tools/schema'")
replace(registry, '  // Create (advanced)\n', '  // Prototype links\n  ...PROTOTYPE_TOOLS,\n  // Create (advanced)\n')

const overlayPass = `${core}/canvas/renderer/overlay-pass.ts`
replace(overlayPass, "import { drawPixelGrid } from '#core/canvas/overlays/pixel-grid'",
  "import { drawPixelGrid } from '#core/canvas/overlays/pixel-grid'\nimport { drawPrototypeLinks } from '#core/canvas/overlays/prototype-links'")
replace(overlayPass,
  '  drawHoverHighlight(r, canvas, graph, hoveredNodeId, overlays.rotationPreview)\n',
  '  drawHoverHighlight(r, canvas, graph, hoveredNodeId, overlays.rotationPreview)\n' +
  '  if (!measuring) drawPrototypeLinks(r, canvas, graph, selectedIds, overlays.rotationPreview)\n')

const exportNode = 'packages/fig/src/node-change/export/node.ts'
replace(exportNode, "import { generatedFrameRecord, writesGeneratedFrame } from './generated'",
  "import { generatedFrameRecord, writesGeneratedFrame } from './generated'\nimport { remapPrototypeInteractions } from './prototype'")
insertAfter(exportNode, '  applySavedFields(context, node, nc, saved, localIdCounter)',
  '  remapPrototypeInteractions(context, node, nc, localIdCounter)')

// A frame's flow starting point is kept with the layer's other raw fields, as its links are.
replace('packages/fig/src/node-change/convert.ts', "  'prototypeInteractions',\n",
  "  'prototypeInteractions',\n  'prototypeStartingPoint',\n")

// A Studio tab uses the editor's room binding, presence and history. Only
// the runner keeps a copy. Public discovery and local room persistence are off.
add('lgtm-design-room.ts', 'src/app/document/io/lgtm-design-room.ts')
const workspace = 'src/views/WorkspaceView.vue'
insertAfter(workspace, "import { useJoinRoom } from '@/app/collab/join'",
  "import { startDesignRoom } from '@/app/document/io/lgtm-design-room'")
replace(workspace, 'await openWebLinkFromLocation(window.location.search, stripWebLinkParams, {',
  `const search = window.location.search
      const openFile = () => openWebLinkFromLocation(search, stripWebLinkParams, {`)
insertAfter(workspace, "        notify: (message, level) => (level === 'error' ? toast.error : toast.info)(message)\n      })",
  '      if (!startDesignRoom(openFile)) await openFile()')
replace(layout, "new URLSearchParams(window.location.search).has('lgtm_frame')",
  "['lgtm_frame', 'lgtm_room'].some(key => new URLSearchParams(window.location.search).has(key))")
replace(source, "import { designFiles } from '@/app/document/io/lgtm-design-file'",
  "import { designFiles, liveDrawings } from '@/app/document/io/lgtm-design-file'")
replace(source, '      const design = designFiles.get(state)', `      const room = liveDrawings.get(state)
      if (room) return !room.pending.value
      const design = designFiles.get(state)`)
replace(source, '    hasUnsavedChanges: changes.hasUnsavedChanges,',
  '    hasUnsavedChanges: () => liveDrawings.get(state)?.pending.value ?? changes.hasUnsavedChanges(),')
replace(source, '    isEnabled: () => recoveryEnabled.value && !librariesMoved,',
  '    isEnabled: () => !liveDrawings.has(state) && recoveryEnabled.value && !librariesMoved,')

// Save As downloads a copy. A picker cannot bind a new file to a live room.
const saveActions = 'src/app/document/io/save/actions.ts'
insertAfter(saveActions, "import { downloadBlob } from '@/app/document/io/browser'",
  "import { liveDrawings } from '@/app/document/io/lgtm-design-file'")
insertAfter(saveActions, '  async function saveFigFileAs() {', `    if (liveDrawings.has(state)) {
      await download(documentFileName(state.documentName, state.documentKind), await buildFigStream())
      return true
    }
    if (window.parent !== window && new URLSearchParams(window.location.search).has('lgtm_frame')) {
      return downloadBuilt(getDownloadName() ?? documentFileName(state.documentName, state.documentKind))
    }`)

const rooms = 'src/app/collab/rooms.ts'
for (const name of ['addSession', 'removeSession']) replace(rooms, 'function ' + name + '(', 'export function ' + name + '(')
replace(rooms, '  if (!isRoomId(roomId)) return null', '  if (!transport || !isRoomId(roomId)) return null')
replace('src/app/collab/use.ts', '      return shareDocument(store, roomId).roomId', '      return null')
replace('src/app/collab/transport/index.ts',
  '  usesTestTransport() ? joinTestCollabRoom(roomId) : joinTrysteroCollabRoom(roomId)',
  "  { throw new Error('Public rooms are unavailable.') }")
const session = 'src/app/collab/session.ts'
insertAfter(session, '  holdsDocument?: boolean', '  studio?: (waiting: boolean) => void')
insertAfter(session, '  holdsDocument = false,', '  studio,')
replace(session, '    openSavedCopy,', '    openSavedCopy: studio ? undefined : openSavedCopy,')
replace(session, 'name: identity.name.value, color: identity.color', 'name: studio ? undefined : identity.name.value, color: identity.color')

// Ask the runner as soon as the local reader starts. Only the runner
// should publish a page load. The browser follows it like a read-only peer.
insertAfter(session, '  const stopNameWatch = watch(identity.name, broadcastIdentity)', `  const pages = room.ydoc.getMap('pages')
  const waiting = new Set<string>()
  function visit(pageId: string) {
    awareness.setLocalStateField('studioPage', pageId)
    studio?.(waiting.has(pageId) && !pages.has(pageId))
  }
  const stopLoading = studio && store.onEditorEvent('page:loading', pageId => {
    waiting.add(pageId)
    visit(pageId)
  })
  const stopPageWatch = studio && watch(() => store.state.currentPageId, visit, { immediate: true })
  function loaded() {
    for (const id of waiting) if (pages.has(id)) waiting.delete(id)
    studio?.(waiting.has(store.state.currentPageId))
  }
  if (studio) pages.observe(loaded)`)
insertAfter(session, '      stopNameWatch()', `      stopLoading?.()
      stopPageWatch?.()
      pages.unobserve(loaded)`)

const panel = 'src/components/collab-panel/CollabPanel.vue'
add('LgtmRoomStatus.vue', 'src/components/collab-panel/LgtmRoomStatus.vue')
const statusImport = "import LgtmRoomStatus from '@/components/collab-panel/LgtmRoomStatus.vue'"
replace(panel, "import VoiceCallControl from '@/components/voice-call/VoiceCallControl.vue'", statusImport)
replace(panel, 'flex w-full items-center justify-end', 'flex w-full flex-wrap items-center justify-end')
replace(panel, '    <VoiceCallControl v-if="collab.state.inRoom" :people="collab.callRows" />', '')
replace(panel, '    <CloudShareButton v-if="cloud" />\n    <CollabSharePopover v-else />', '    <LgtmRoomStatus />')
const mobile = 'src/components/MobileHud/MobileHud.vue'
replace(mobile, "import MobileShareButton from '@/components/MobileHud/MobileShareButton.vue'", statusImport)
replace(mobile, 'flex items-start px-3 pt-3', 'flex items-start gap-1.5 px-3 pt-3')
replace(mobile, 'pointer-events-auto flex items-center gap-1.5', 'pointer-events-auto flex min-w-0 items-start gap-1.5')
replace(mobile, '      <MobileShareButton />', '      <LgtmRoomStatus mobile />')
const homeSearch = ['src/components', 'home', 'search/HomeSearchActions.vue'].join('/')
for (const compact of ['', 'compact ']) replace(homeSearch, `<HomeJoinRoom ${compact}:size="isTouch ? 'lg' : 'md'" />`, '')

// Keep the editor's people list and point it at the selected layer.
const rows = 'src/components/presence/rows.ts'
replace(rows, '  name: string\n  color: Color', '  name: string\n  layer?: string\n  color: Color')
insertAfter(rows, '      name: peer.name,', '      layer: peer.selection?.length ? pageName(peer.selection[0]) : undefined,')
replace(rows, "page: agent.status !== 'idle' && agent.cursor ? pageName(agent.cursor.pageId) : undefined,",
  "page: agent.selection?.length ? pageName(agent.selection[0]) : undefined,")
const list = 'src/components/presence/PresenceList.vue'
replace(list, '               ? `${person.name || common.you} (${common.youSuffix})`'.trim(),
  '? common.you')
insertAfter(list, '              : person.name\n          }}\n        </span>',
  '        <span v-if="person.layer" :class="ui.status()">{{ person.layer }}</span>')
// Give the name and layer room in the narrow pane, too.
for (const style of ['collaboration/presence-avatars', 'mobile/presence-popover']) {
  replace('src/theme/' + style + '.ts', 'w-60', 'w-80 max-w-[calc(100vw-2rem)]')
}
replace('src/theme/collaboration/presence-list.ts', "name: [NAME, 'flex-1']", "name: [NAME, 'flex-[2]']")
replace(list, '<span :class="ui.name()">', '<span :class="ui.name()" :title="person.name">')
