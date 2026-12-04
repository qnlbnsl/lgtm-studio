// Install the checkout binding at the pinned editor's successful read and regular Save, and keep
// the editor's own first-run questions closed, since LGTM Studio embeds it in its design screen.
import { copyFileSync, readFileSync, rmSync, writeFileSync } from 'node:fs'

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

function addImport(path, existing, extra) {
  replace(path, existing, `${existing}\n${extra}`)
}

copyFileSync(new URL('./lgtm-design-file.ts', import.meta.url), 'src/app/document/io/lgtm-design-file.ts')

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
