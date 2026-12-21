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

function addImport(path, existing, extra) {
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

addImport(files, "import { notificationMessages } from '@/app/i18n/notifications'",
  `import { designFiles, frameDesignFile } from '${binding}'`)
replace(files, '  await openFileInNewTab(file, undefined, url.href)', `  const design = frameDesignFile(url, response, window.location.origin)
  const tab = await openFileInNewTab(file, undefined, url.href)
  if (design && !designFiles.has(tab.state)) designFiles.set(tab.state, design)`)

addImport(source, "import { createDocumentChanges } from '@/app/document/io/changes'",
  `import { designFiles } from '${binding}'`)
addImport(source, "import { cacheRecentFileCover, drawHomeCardCover } from '@/app/recent-files'",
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
// A copy of a layer takes new link IDs, and a link to a layer copied with it goes to the copy.
replace('packages/scene-graph/src/transfer/copied.ts', "import { remapInstanceOverrideState } from '../instances/overrides'",
  "import { remapInstanceOverrideState } from '../instances/overrides'\nimport { remapCopiedPrototypeLinks } from '../prototype'")
replace('packages/scene-graph/src/transfer/copied.ts',
  "    if (Object.keys(changes).length > 0) graph.updateNode(node.id, changes)\n  }\n}",
  "    if (Object.keys(changes).length > 0) graph.updateNode(node.id, changes)\n  }\n  remapCopiedPrototypeLinks(graph, mappedIds)\n}")
// A layer rebuilt from an instance's records keeps the links its record holds.
replace('packages/fig/src/instance-overrides/materialize-instance.ts',
  "  metadata.fig.uniformScaleFactor = symbolDataOf(current.properties)?.uniformScaleFactor ?? null\n  return metadata",
  `  metadata.fig.uniformScaleFactor = symbolDataOf(current.properties)?.uniformScaleFactor ?? null
  const record: Record<string, unknown> = current.properties
  for (const field of ['prototypeInteractions', 'prototypeStartingPoint']) {
    if (record[field] !== undefined) metadata.fig.rawNodeFields[field] = structuredClone(record[field])
  }
  return metadata`)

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
