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
replace('src/app/automation/mcp/spawn.ts', `): Promise<AutomationHealth | null> {
  try {
    const headers = authToken`, `): Promise<AutomationHealth | null> {
  if (!import.meta.env.DEV && !isTauri()) return null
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
replace(files, '  await openFileInNewTab(file, undefined, url.href)', `  const design = frameDesignFile(url, response, window.location.origin)
  const tab = await openFileInNewTab(file, undefined, url.href)
  if (design && !designFiles.has(tab.state)) designFiles.set(tab.state, design)`)

insertAfter(source, "import { createDocumentChanges } from '@/app/document/io/changes'",
  `import { designFiles } from '${binding}'`)
insertAfter(source, "import { cacheRecentFileCover, drawHomeCardCover } from '@/app/recent-files'",
  "import { toast } from '@/app/shell/ui'")
replace(source, '    const isFig = sourceFormat', '    designFiles.delete(state)\n    const isFig = sourceFormat')
replace(source, '    saveFigFile: () => saveAndTrack(saveFigFile),\n    saveFigFileAs: () => saveAndTrack(saveFigFileAs),', `    saveFigFile: () => saveAndTrack(async () => {
      const design = designFiles.get(state)
      if (!design) return saveFigFile()
      const version = changes.capture()
      try {
        if (!(await design.save(version, buildFigFile))) return false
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

// The archive writer compares each instance with its state before the first edit.
// Notify it before the text editor mutates the override map in place, just as
// the scene graph's recordInstanceOverride does for other edits.
const textOverride = "    setInstanceOverride(instance.instanceOverrides, instance.id, nodeId, 'text', text)"
replace('packages/core/src/editor/text.ts', textOverride,
  `    ctx.graph.willChangeNode(instance)\n${textOverride}`)

// The archive writer names a shape by its place in a table of bytes. It compared a layer with its
// saved state by that place alone, so a new outline in the old one's place was not saved when the
// layer kept its size. Both sides now name the same bytes by the same place, and other bytes by
// another. OpenPencil's later versions do the same with one table for both.
const patchFields = 'packages/core/src/io/formats/fig/export/patch/fields.ts'
replace(patchFields, 'interface PathEntry {', `/**
 * Renames the shapes of records by their bytes: \`places\` holds the place of each shape so far. The
 * first \`archived\` places belong to the archive, which both sides name alike.
 */
function nameShapesByBytes(
  records: Iterable<NodeChange>,
  blobs: readonly Uint8Array[],
  archived: number,
  places: Map<string, number>,
  unknown: (place: number) => number
): void {
  const text = new TextDecoder('latin1')
  const visit = (value: unknown): void => {
    if (!value || typeof value !== 'object' || ArrayBuffer.isView(value)) return
    if (Array.isArray(value)) return value.forEach(visit)
    for (const [key, child] of Object.entries(value)) {
      if (typeof child !== 'number') visit(child)
      else if ((key === 'commandsBlob' || key === 'vectorNetworkBlob') && child >= archived) {
        const bytes = text.decode(blobs[child])
        if (!places.has(bytes)) places.set(bytes, unknown(child))
        Reflect.set(value, key, places.get(bytes))
      }
    }
  }
  for (const record of records) visit(record)
}

interface PathEntry {`)
replace(patchFields, `  write: RecordWriter
): Promise<Map<string, NodeChange> | null> {`, `  write: RecordWriter,
  places: Map<string, number>
): Promise<Map<string, NodeChange> | null> {`)
replace(patchFields, `  if (!records) return null
  return new Map(`, `  if (!records) return null
  nameShapesByBytes(records, setup.blobs, info.blobCount, places, (place) => -1 - place)
  return new Map(`)
replace(patchFields, `  written: readonly NodeChange[],
  write: RecordWriter
)`, `  written: readonly NodeChange[],
  write: RecordWriter,
  blobs: readonly Uint8Array[]
)`)
replace(patchFields, `  const baseline =
    guids.size > 0 ? await baselineRecords(source, runtime, info, recordOwners, guids, write) : null`, `  const places = new Map<string, number>()
  nameShapesByBytes(written, blobs, info.blobCount, places, (place) => place)
  const baseline =
    guids.size > 0
      ? await baselineRecords(source, runtime, info, recordOwners, guids, write, places)
      : null`)
replace('packages/core/src/io/formats/fig/export/patch/index.ts', `    records,
    baselineWriter(info)
  )`, `    records,
    baselineWriter(info),
    setup.blobs
  )`)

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
insertAfter('packages/fig/src/document/load-transaction.ts', '      state.sources = sources',
  '      graph.prototypeOwners = undefined')

// Retain the record identity and actions of components, instance roots and owned slot content.
// A generated instance child only draws its component layer. It cannot own that layer's GUID.
const materialize = 'packages/fig/src/instance-overrides/materialize-instance.ts'
replace(materialize, '  const create = (current: InstanceOccurrence, parent: string, owner?: SceneNode): SceneNode => {',
  '  const create = (current: InstanceOccurrence, parent: string, owner?: SceneNode, hasRecord = true): SceneNode => {')
replace(materialize, '    const metadata = occurrenceMetadata(current, converted)',
  `    const metadata = occurrenceMetadata(current, converted)
    if (hasRecord) {
      metadata.id = current.sourceId
      const record: Record<string, unknown> = current.properties
      for (const field of ['prototypeInteractions', 'prototypeStartingPoint']) {
        if (record[field] !== undefined) metadata.fig.rawNodeFields[field] = structuredClone(record[field])
      }
    }`)
replace(materialize, "      (child) => create(child, node.id, node.type === 'INSTANCE' ? node : owner).id",
  `      (child) => create(
        child, node.id, node.type === 'INSTANCE' ? node : owner,
        !!current.slotContentId || (hasRecord && node.type !== 'INSTANCE')
      ).id`)

// Collect every cloned subtree before resolving links across selected roots. Other references
// keep the editor's per-tree semantics, including duplication of a component as an instance.
const copied = `${scene}/transfer/copied.ts`
insertAfter(copied, "import { remapInstanceOverrideState } from '../instances/overrides'",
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
    const ids = new Map<string, string>()`, `    overrides: Partial<SceneNode> = {},
    prototypeIds?: Map<string, string>
  ): SceneNode | null {
    const ids = new Map<string, string>()`)
replace(graph, '    remapCopiedReferences(this, ids)', '    remapCopiedReferences(this, ids, { prototypeIds })')

const clipboard = `${core}/editor/clipboard.ts`
insertAfter(clipboard, "import { uniq } from 'es-toolkit'",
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
replace(clipboard, '      const subtree = snapshotSubtree(ctx.graph, clone.id)',
  `      prototypeIds.set(node.id, clone.id)
    }
    remapCopiedPrototypeLinks(ctx.graph, prototypeIds)
    for (const rootId of newRootIds) {
      const subtree = snapshotSubtree(ctx.graph, rootId)`)

// Both clipboard formats start with references resolved against the live document.
const snapshot = `${core}/editor/clipboard/snapshot.ts`
insertAfter(snapshot, "import { copyImages } from '@open-pencil/scene-graph/images'",
  "import { capturePrototypeLinks } from '@open-pencil/scene-graph'")
replace(snapshot, '    return { ...structuredClone(node), children: graph.getChildren(node.id).map(capture) }',
  `    const copy = structuredClone(node)
    copies.push(copy)
    return Object.assign(copy, { children: graph.getChildren(node.id).map(capture) })`)
insertAfter(snapshot, '  const capturedNodes: SceneNode[] = []', '  const copies: SceneNode[] = []')
insertAfter(snapshot, '  for (const node of nodes) visitReferences(node)', '  capturePrototypeLinks(graph, copies)')
replace(clipboard, `      const node = ctx.graph.createNode(source.type, parentId, {
        ...structuredClone(rest),
        childIds: []`,
  `      const props = structuredClone(rest)
      props.source.id = null
      props.source.orderKey = null
      const node = ctx.graph.createNode(source.type, parentId, {
        ...props,
        childIds: []`)
replace(clipboard, '    if (dependencyRootIds.length > 0) {',
  '    remapCopiedPrototypeLinks(ctx.graph, copiedIds, true)\n    if (dependencyRootIds.length > 0) {')

const transfer = `${scene}/transfer/plan.ts`
insertAfter(transfer, "import { prepareNodeTransfer } from './nodes'",
  "import { transferPrototypeLinks } from '../prototype'")
replace(transfer, `    nodes: ordered.map((node) => ({
      id: mapped(node.id),
      type: node.type,
      parentId: destinationParent(node),
      props: withStyleId(node, prepareNodeTransfer(node, references), styles)
    })),`, `    nodes: ordered.map((node) => {
      const props = withStyleId(node, prepareNodeTransfer(node, references), styles)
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
replace(exportNode, '  applyRawFigmaNodeFields(context, node, nc)\n  applyVariableModes(context, node, nc)\n',
  '  applyRawFigmaNodeFields(context, node, nc)\n  remapPrototypeInteractions(context, node, nc, localIdCounter)\n  applyVariableModes(context, node, nc)\n')

// A frame's flow starting point is kept with the layer's other raw fields, as its links are.
replace('packages/fig/src/node-change/convert.ts', "  'prototypeInteractions',\n",
  "  'prototypeInteractions',\n  'prototypeStartingPoint',\n")
