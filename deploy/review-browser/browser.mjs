// Only Studio can reach this service. Never accept a caller-supplied host,
// arbitrary URL, script, browser profile or path outside one keyed frame.
import { createHash } from 'node:crypto'
import { createServer } from 'node:http'
import { Budget, nextJob, resources } from './scheduling.mjs'
import { chromium } from 'playwright-core'

const serverHost = process.env.STUDIO_FRAME_HOST || 'server'
// Only the service owns Chromium. A context never crosses an assignment.
// The idle tab sits on about:blank, without access to a live capability.
let launching
let idleBrowser
const tabs = new Map()
const waiting = []
const busy = new Map()
const idle = Math.max(1000, Math.min(120_000, Number(process.env.STUDIO_BROWSER_IDLE_MS) || 120_000))
let measuredLive = false
const capacity = 12
const budget = new Budget()
let tick

function pump() {
  const now = resources()
  if (busy.size) budget.sample(now, busy.size)
  const limit = budget.slots(now, busy.size)
  if (limit <= busy.size && waiting.length) {
    for (const tab of tabs.values()) {
      if (!busy.has(tab.id)) void retire(tab)
    }
  }
  while (waiting.length && busy.size < limit) {
    const index = nextJob(waiting, busy, measuredLive ? capacity : 4)
    if (index < 0) break
    const [job] = waiting.splice(index, 1)
    if (!busy.size) budget.begin(now)
    busy.set(job.id, job)
    job.complete(true)
  }
  if (busy.size || waiting.length) {
    tick ??= setInterval(pump, 150)
  } else {
    clearInterval(tick)
    tick = undefined
  }
}

function reserve(id, owner, live, res) {
  if (waiting.length >= 64 || res.destroyed) return false
  return new Promise(resolve => {
    const job = { id, owner, live, complete }
    function complete(accepted) {
      clearTimeout(timer)
      res.off('close', cancel)
      resolve(accepted)
    }
    function cancel() {
      const index = waiting.indexOf(job)
      if (index < 0) return
      waiting.splice(index, 1)
      complete(false)
    }
    const timer = setTimeout(cancel, 15000)
    res.once('close', cancel)
    waiting.push(job)
    pump()
  })
}

function chromiumInstance() {
  clearTimeout(idleBrowser)
  if (!launching) {
    const attempt = chromium.launch({ timeout: 4500, handleSIGINT: false, handleSIGTERM: false })
    launching = attempt
    const reset = () => {
      if (launching !== attempt) return
      launching = undefined
      for (const tab of tabs.values()) clearTimeout(tab.timer)
      tabs.clear()
    }
    attempt.then(browser => browser.once('disconnected', reset), reset)
  }
  return launching
}

function retire(tab) {
  clearTimeout(tab.timer)
  if (tabs.get(tab.id) === tab) tabs.delete(tab.id)
  return tab.context.close().catch(() => {})
}

async function acquire(browser, id, scope, size, colorScheme) {
  const previous = tabs.get(id)
  if (previous) {
    clearTimeout(previous.timer)
    if (previous.scope === scope && !previous.page.isClosed()) return previous
    await retire(previous)
  }
  if (tabs.size >= capacity) {
    const oldest = [...tabs.values()].find(tab => !busy.has(tab.id))
    if (oldest) await retire(oldest)
  }
  const context = await browser.newContext({ viewport: size, colorScheme, serviceWorkers: 'block', acceptDownloads: false })
  try {
    const page = await context.newPage()
    const tab = { id, scope, context, page }
    context.on('page', other => { if (other !== page) void other.close().catch(() => {}) })
    // The deny rule stays installed while the tab is idle or changing jobs.
    await context.route('**/*', async route => {
      try {
        if (tab.handle) return await tab.handle(route)
        await route.abort()
      } catch { await route.abort().catch(() => {}) }
    })
    await context.routeWebSocket('**/*', socket => socket.close())
    tabs.set(id, tab)
    return tab
  } catch (error) {
    await context.close().catch(() => {})
    throw error
  }
}

// Every resource in a live or saved preview takes one of the machine's 64 call
// slots. Share half the budget between concurrent inspections. Keep the
// queue local to the inspection so a reused tab never inherits its work.
// Bound the sum even when the scheduler grows past four live tabs.
const resourceLimit = 8
let inFlight = 0
const relayQueue = []
async function withRelaySlot(signal, work) {
  if (inFlight >= 32) await new Promise(resolve => relayQueue.push(resolve))
  else inFlight++
  try {
    if (!signal.aborted) return await work()
  } finally {
    if (relayQueue.length) relayQueue.shift()()
    else inFlight--
  }
}
function inspectionRelay(signal) {
  let active = 0
  const pending = []
  signal.addEventListener('abort', () => {
    for (const release of pending.splice(0)) release()
  }, { once: true })
  return async (route, work) => {
    if (active >= resourceLimit) {
      if (pending.length >= 512 || signal.aborted) return route.abort()
      await new Promise(resolve => pending.push(resolve))
    } else {
      active++
    }
    try {
      if (signal.aborted) return await route.abort()
      return await withRelaySlot(signal, work)
    } finally {
      // Hand the slot directly to the oldest waiting request.
      if (pending.length) pending.shift()()
      else active--
    }
  }
}

// Root-relative module imports, styles and fetches see a virtual origin.
// Only this service knows the actual frame address. Never forward cookies,
// redirects, requests from popups, or arbitrary headers to the machine.
const virtual = 'http://preview.invalid'
async function relay(route, dest, base, signal, deny) {
  const upstream = await fetch(base + dest.pathname.slice(1) + dest.search, { signal, redirect: 'manual' })
  if (upstream.status >= 300 && upstream.status < 400) {
    await upstream.body?.cancel()
    return deny('Studio blocked a preview redirect')
  }
  const chunks = []
  let bytes = 0
  for await (const chunk of upstream.body ?? []) {
    bytes += chunk.length
    if (bytes > 16 * 1024 * 1024) return deny('The preview resource exceeds the size limit')
    chunks.push(chunk)
  }
  return route.fulfill({ status: upstream.status, body: Buffer.concat(chunks),
    contentType: upstream.headers.get('content-type') || 'application/octet-stream',
    headers: { 'cache-control': 'no-store', 'content-security-policy': "connect-src 'self'; frame-src blob: data:; form-action 'none'; object-src 'none'; base-uri 'self'; worker-src 'none'" } })
}


// Use the composited pixels, including WebGL with a discarded drawing
// buffer. Never give the application access to the enclosing document.
async function mediaSample(page, frame) {
  const rect = await frame.evaluate(() => {
    for (const el of document.querySelectorAll('canvas,video')) {
      const r = el.getBoundingClientRect()
      const x = Math.max(0, Math.ceil(r.left)), y = Math.max(0, Math.ceil(r.top))
      const width = Math.floor(Math.min(innerWidth, r.right) - x)
      const height = Math.floor(Math.min(innerHeight, r.bottom) - y)
      if (width < 2 || height < 2 || getComputedStyle(el).visibility !== 'visible') continue
      return { clip: { x, y, width, height }, kind: el.localName,
        time: el.localName === 'video' ? el.currentTime : undefined,
        playing: el.localName === 'video' ? !el.paused && el.readyState >= 2 : undefined }
    }
  })
  if (!rect) return
  // Both the saved frame and the live page fill the viewport at (0,0).
  const pixels = await page.screenshot({ clip: rect.clip, type: 'jpeg', quality: 60, timeout: 1200 })
  return { kind: rect.kind, playing: rect.playing, time: rect.time, pixels: createHash('sha256').update(pixels).digest('hex').slice(0, 16) }
}

// Inspect through Chromium so the saved page can keep its opaque sandbox.
// Never include a frame address (which can contain a full document) in the proof.
async function embeddedDocuments(root, frameDenied, documents) {
  let checked = 0
  const frames = { visible: 0, populated: 0, samples: [] }
  async function inspectChild(child) {
    if (++checked > 16) {
      frames.incomplete = true
      return false
    }
    const element = await child.frameElement()
    try {
      if (!await element.evaluate(el => el.clientWidth > 0 && el.clientHeight > 0 &&
          el.checkVisibility({ opacityProperty: true, visibilityProperty: true }))) return false
      frames.visible++
      // Both preview policies deny network frames. Require Chromium's error
      // document too. Identify the element by document order, never its URL.
      if (child.url().startsWith('chrome-error:')) {
        if (frameDenied && child.parentFrame() === root) {
          const number = await element.evaluate(el => !el.hasAttribute('srcdoc') && /^https?:/.test(el.src)
            ? [...document.querySelectorAll('iframe,frame')].indexOf(el) + 1 : 0)
          if (number) (frames.blocked ??= []).push(number)
        }
        return false
      }
    } finally {
      await element.dispose()
    }
    documents?.push(child)
    const sample = await child.evaluate(() => {
      const body = document.body
      if (!body || !body.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return ''
      const text = body.innerText.trim().slice(0, 96)
      if (text) return text
      const visual = [...body.querySelectorAll('img,svg,video,canvas,input,select,textarea')].find(el =>
        el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) &&
        el.getBoundingClientRect().width && el.getBoundingClientRect().height &&
        (el.tagName !== 'IMG' || el.naturalWidth) && (el.tagName !== 'VIDEO' || el.readyState >= 2))
      return visual?.localName || ''
    })
    if (sample && frames.samples.length < 2) frames.samples.push(sample)
    // A frame can itself be a wrapper. Count it only if a visible child
    // actually rendered. A blank sibling still fails independently.
    const populated = await inspectChildren(child) || !!sample
    if (populated) frames.populated++
    return populated
  }
  async function inspectChildren(parent) {
    let any = false
    for (const child of parent.childFrames()) {
      if (await inspectChild(child)) any = true
      if (frames.incomplete) break
    }
    return any
  }
  await inspectChildren(root)
  return frames
}

// The start of each page in document order. The report leads with the main
// area, so a change in the sidebar can fall outside the text it carries.
const documentStarts = new WeakMap()

async function snapshot(frame) {
  const { start, ...view } = await frame.evaluate(() => {
    const root = document.body
    const css = getComputedStyle(root)
    // An open dialog comes first, then the main area, then the rest. A later
    // dialog usually covers an earlier one.
    const shown = el => el.getClientRects().length && el.checkVisibility({ opacityProperty: true, visibilityProperty: true })
    const dialogs = [...root.querySelectorAll('dialog[open],[role="dialog"],[role="alertdialog"],[aria-modal="true"]')]
      .filter(el => shown(el) && !el.closest('[aria-hidden="true"],[inert]')).reverse()
    const areas = []
    for (const el of [...dialogs, ...[...root.querySelectorAll('main,[role="main"]')].filter(shown)]) {
      if (!areas.some(area => area.contains(el))) areas.push(el)
    }
    // Take whole lines out, so that a short text never cuts another word.
    function without(text, part) {
      const lines = '\n' + text + '\n'
      const at = part ? lines.indexOf('\n' + part + '\n') : -1
      return at < 0 ? text : (lines.slice(0, at) + '\n' + lines.slice(at + part.length + 2)).trim()
    }
    const whole = root.innerText.trim()
    const texts = []
    let rest = whole
    areas.forEach((area, i) => {
      let text = area.innerText.trim()
      areas.slice(0, i).forEach((inner, n) => { if (area.contains(inner)) text = without(text, texts[n]) })
      texts.push(text)
      rest = without(rest, text)
    })
    const describe = el => [
      el.localName, el.getAttribute('aria-label') || el.innerText || el.placeholder || el.id || el.type,
      el.disabled || el.closest('[aria-disabled=true],[inert]') ? 'disabled' : '', el.checked ? 'checked' : '',
      ...['expanded','pressed','selected'].filter(name => el.getAttribute('aria-' + name) === 'true'),
    ].filter(Boolean).join(' ').trim().slice(0, 80)
    const found = [...document.querySelectorAll('button,input,select,textarea,a,[role="button"],[role="tab"],summary')]
      .filter(el => el.getClientRects().length)
    const rank = el => (areas.findIndex(area => area.contains(el)) + 1) || areas.length + 1
    const controls = found.map(el => [rank(el), el]).sort((a, b) => a[0] - b[0]).map(([, el]) => describe(el))
    // Studio asks for a working interaction when the report names a button,
    // link or summary. Keep one of them within the shortest list.
    const usable = controls.findIndex(text => /^(button|summary|a) /.test(text) && !text.endsWith(' disabled'))
    if (areas.length && usable > 3) controls.splice(3, 0, ...controls.splice(usable, 1))
    return {
      start: [whole.slice(0, 1250), found.slice(0, 24).map(describe)],
      text: [...texts, rest].filter(Boolean).join('\n\n').slice(0, 1250),
      controls: controls.slice(0, 24),
      elements: [...root.querySelectorAll('*')].filter(el => el.getClientRects().length).length,
      stylesheets: document.styleSheets.length,
      background: css.backgroundColor, font: css.fontFamily.slice(0, 96),
      width: innerWidth, contentWidth: root.scrollWidth, height: root.scrollHeight,
    }
  })
  // Compare here. The page can replace its own JSON.stringify.
  documentStarts.set(view, JSON.stringify(start))
  return view
}

// Count the visible elements that say their content is still loading, in the
// page and in the documents that it embeds.
async function loadingElements(root) {
  const frames = [root]
  for (let i = 0; i < frames.length && frames.length < 16; i++) frames.push(...frames[i].childFrames())
  const counts = await Promise.all(frames.slice(0, 16).map(frame => frame.evaluate(() => {
    const body = document.body
    if (!body) return 0
    const found = [...document.querySelectorAll('[aria-busy="true"]')]
    if (body.textContent.includes('Loading')) {
      found.push(...[...body.querySelectorAll('*')].filter(el => /^Loading(…|\.\.\.)$/.test(el.textContent.trim())))
    }
    return found.filter(el => el.getClientRects().length && el.checkVisibility({ opacityProperty: true, visibilityProperty: true })).length
  }).catch(() => 0)))
  return counts.reduce((sum, n) => sum + n, 0)
}

// Fit the visible page into the link budget. Prefer a lower quality at full
// size, then the largest scale that fits.
const imageBytes = 32 * 1024
async function capture(page) {
  const qualities = [60, 30, 12]
  const full = {}
  for (const quality of qualities) {
    const jpeg = await page.screenshot({ type: 'jpeg', quality, timeout: 1800 })
    if (jpeg.length <= imageBytes) return { jpeg, scale: 1 }
    full[quality] = jpeg.length
  }
  const cdp = await page.context().newCDPSession(page)
  try {
    const { cssVisualViewport: view } = await cdp.send('Page.getLayoutMetrics')
    const clip = { x: view.pageX, y: view.pageY, width: view.clientWidth, height: view.clientHeight }
    for (const scale of [0.75, 0.5, 0.35, 0.25]) {
      for (const quality of qualities) {
        // A smaller picture holds more detail per pixel. Skip a step that
        // cannot fit, but always try the last one.
        if (full[quality] * scale * scale > imageBytes && (scale > 0.25 || quality > 12)) continue
        const { data } = await cdp.send('Page.captureScreenshot', { format: 'jpeg', quality, clip: { ...clip, scale } })
        const jpeg = Buffer.from(data, 'base64')
        if (jpeg.length <= imageBytes) return { jpeg, scale }
        full[quality] = jpeg.length / scale / scale
      }
    }
  } finally {
    await cdp.detach().catch(() => {})
  }
}

function validStyleOptions({ style_properties: properties, style_selector: selector, style_attributes: attributes, color_scheme: scheme }) {
  if (scheme !== undefined && scheme !== 'dark' && scheme !== 'light') return false
  if (attributes !== undefined && (!attributes || typeof attributes !== 'object' || Array.isArray(attributes) ||
      Object.keys(attributes).length > 4 || Object.entries(attributes).some(([key, value]) =>
        !/^data-[a-z0-9-]{1,48}$/.test(key) || typeof value !== 'string' || !/^[A-Za-z0-9_-]{1,48}$/.test(value)))) return false
  if (properties === undefined) return selector === undefined
  return Array.isArray(properties) && properties.length > 0 && properties.length <= 16 &&
    new Set(properties).size === properties.length &&
    properties.every(p => typeof p === 'string' && /^[a-zA-Z_-][a-zA-Z0-9_-]{0,99}$/.test(p)) &&
    (selector === undefined || (typeof selector === 'string' && selector.trim() && Buffer.byteLength(selector) <= 200 && !selector.includes('>>')))
}

// Go re-encodes the report with HTML escapes when forwarding a screenshot.
function reportBytes(encoded) {
  return Buffer.byteLength(encoded.replace(/[<>&\u2028\u2029]/g, 'xxxxxx'))
}

// Read literal CSS names in the rendered frame. A later navigation or app update
// must not silently substitute another profile for the one the reviewer requested.
async function measureStyles(frame, options) {
  const result = await frame.evaluate(({ attributes, selector, properties }) => {
    for (const [key, value] of Object.entries(attributes)) {
      if (document.documentElement.getAttribute(key) !== value) return { styleError: 'The preview changed the requested root attributes before inspection.' }
    }
    if (!properties) return {}
    let matches
    try { matches = document.querySelectorAll(selector) }
    catch { return { styleError: 'The style selector is invalid. Use one CSS selector.' } }
    if (!matches.length) return { styleError: 'The style selector matched no element.' }
    if (matches.length !== 1) return { styleError: 'The style selector matched multiple elements. Select exactly one.' }
    const css = getComputedStyle(matches[0])
    const entries = properties.map(name => [name, css.getPropertyValue(name).trim()])
    if (JSON.stringify(entries).length > 4096) return { styleError: 'Computed styles exceed the report limit. Request fewer properties.' }
    // Observe font use without triggering a network fetch for unused faces.
    const fontFaces = []
    let fontFacesTruncated = false
    for (const { family, status } of document.fonts) {
      if (fontFaces.some(f => f.family === family && f.status === status)) continue
      if (fontFaces.length === 8 || family.length > 96) {
        fontFacesTruncated = true
        continue
      }
      fontFaces.push({ family, status })
    }
    return { entries, fontFaces, fontFacesTruncated }
  }, options)
  if (!result.entries) return result
  const computedStyles = Object.fromEntries(result.entries)
  if (reportBytes(JSON.stringify(computedStyles)) > 4096) return { styleError: 'Computed styles exceed the report limit. Request fewer properties.' }
  return { computedStyles, fontFaces: result.fontFaces, fontFacesTruncated: result.fontFacesTruncated }
}

// Chromium measures the real module, including reads made during startup and
// clicks. Never infer an unused message from a missing function or script.
// The server independently parses the module and checks the source digest.
function messageReads(coverage, url) {
  const scripts = coverage.filter(s => s.url === url)
  if (scripts.length !== 1) return
  const { source, functions } = scripts[0]
  if (!source || source.length > 1 << 20 || !source.startsWith('const messages={__proto__:null,\n')) return
  const lines = source.split('\n')
  const count = lines.length - 4
  if (count < 1 || count > 16384 || lines.at(-3) !== '};' || lines.at(-1) !== '') return
  const ranges = new Map()
  for (const fn of functions) {
    const first = fn.ranges[0]
    if (!first || !Number.isSafeInteger(first.count) || first.count < 0 || ranges.has(first.startOffset)) return
    ranges.set(first.startOffset, first)
  }
  const top = ranges.get(0)
  if (top?.count !== 1 || top.endOffset !== source.length) return
  const bits = Buffer.alloc(Math.ceil(count / 8))
  let offset = lines[0].length + 1, read = 0, expected = 2
  // Both the VM and JavaScript string offsets count UTF-16 code units.
  for (let i = 0; i < count; i++) {
    const line = lines[i + 1], colon = line.indexOf(':')
    if (colon < 3) return
    if (line.startsWith('()=>', colon + 1)) {
      const range = ranges.get(offset + colon + 1)
      if (!range || range.endOffset !== offset + line.length - 1) return
      expected++
      if (range.count) {
        bits[i >> 3] |= 1 << (i & 7)
        read++
      }
    }
    offset += line.length + 1
  }
  const lookup = ranges.get(offset + '};\nexport default '.length)
  if (read === 0 || read > 2048 || !lookup?.count || ranges.size !== expected) return
  return { source: createHash('sha256').update(source).digest('hex'), bits: bits.toString('base64') }
}


async function inspect(options, res) {
  const { port, path, clicks = [], viewport, agent, session, screenshot, color_scheme: colorScheme,
    style_properties: properties, style_selector: selector = ':root', style_attributes: attributes = {} } = options
  const key = /^\/lgtm-frame\/[a-z2-7]{52}\//.exec(path)?.[0]
  if (!validStyleOptions(options) || !Number.isInteger(port) || port < 1 || port > 65535 || !key ||
      !Array.isArray(clicks) || clicks.length > 3 ||
      clicks.some(s => typeof s !== 'string' || !s || s.length > 200 || s.includes('>>'))) {
    return res.writeHead(400).end()
  }
  const origin = 'http://' + serverHost + ':' + port
  const url = new URL(path, origin)
  if (url.origin !== origin || !url.pathname.startsWith(key)) return res.writeHead(400).end()
  const live = session !== undefined
  const sweep = options.auditLinks === true
  const offset = options.auditOffset ?? 0
  const scroll = options.auditScroll ?? 0
  const pane = options.auditPane ?? 0
  if (![offset, scroll, pane].every(n => Number.isSafeInteger(n) && n >= 0)) return res.writeHead(400).end()
  if (sweep && (live || screenshot !== true || clicks.length || properties || colorScheme || Object.keys(attributes).length)) {
    return res.writeHead(400).end()
  }
  if (live && (![agent, session].every(value => typeof value === 'string' && /^[a-f0-9]{64}$/.test(value)))) return res.writeHead(400).end()
  const id = live ? agent : Symbol()
  if (!await reserve(id, agent ?? id, live, res)) return res.writeHead(429).end()
  let tab, timer, reusable = false
  const abort = new AbortController()
  const stop = () => {
    abort.abort()
    if (tab) void retire(tab)
  }
  res.once('close', stop)
  try {
    const browser = await chromiumInstance().catch(() => null)
    if (!browser) return res.writeHead(503).end()
    const size = viewport === 'phone' ? { width: 390, height: 844 } : { width: 1440, height: 950 }
    const scope = JSON.stringify([session, viewport, colorScheme, Object.entries(attributes).sort()])
    tab = await acquire(browser, id, scope, size, colorScheme)
    if (res.destroyed) return
    // The queue holds a call for up to 15 seconds and the server gives up
    // after 34, so a slow destination may use the time in between.
    timer = setTimeout(stop, sweep ? 90000 : 17000)
    const arrivalLimit = Date.now() + (sweep ? 85000 : 13500)
    const { page } = tab
    page.once('crash', stop)
    let hotReloadBlocked = false, frameDenied = false
    const errors = new Set()
    const diagnostics = new Set()
    let autofocus = false, otherConsole = false, runtimeFailure = false
    let loadFailure, blockedRequest, linkFailure, sweepStep = 0
    const startedAt = new WeakMap()
    const downloads = new WeakSet()
    if (sweep) page.on('request', req => startedAt.set(req, sweepStep))
    // Chromium also emits requestfailed for requests denied by our own
    // sandbox. Only a request forwarded to the live app can fail its load.
    const forwarded = new WeakSet()
    function failedResource(req, status) {
      if (linkFailure) {
        linkFailure.message ??= req.resourceType() + (status ? ' HTTP ' + status : ' failed to load')
        return
      }
      if (live && !forwarded.has(req)) return
      const type = req.resourceType()
      if (['document', 'script', 'stylesheet'].includes(type)) loadFailure ??= { type, status }
    }
    const issue = text => {
      if (linkFailure) linkFailure.message ??= text
      else if (errors.size < 6) errors.add(text.slice(0, 140))
    }
    // The reason for an incomplete snapshot must not drown in other errors.
    function keyIssue(text) {
      if (errors.size >= 6) errors.delete(errors.values().next().value)
      issue(text)
    }
    function runtimeIssue(text) {
      if (!linkFailure) runtimeFailure = true
      issue(text)
    }
    // A second document or execution context could read the catalog
    // outside this trace. Keep the original file-level check in that case.
    let traceURL, documents = 0, tracing = false
    let ambiguous = live || options.traceMessages !== true
    if (!ambiguous) {
      page.on('worker', () => { ambiguous = true })
      page.on('frameattached', () => { if (page.frames().length > 2) ambiguous = true })
      page.on('framedetached', () => { ambiguous = true })
      // A hash or history update keeps the same document and coverage.
      page.on('request', req => {
        if (req.isNavigationRequest() && ++documents > 1) ambiguous = true
      })
    }
    const forward = inspectionRelay(abort.signal)
    tab.handle = async route => {
      const req = route.request()
      const dest = new URL(req.url())
      if (live && dest.origin === virtual && req.method() === 'GET' && !req.redirectedFrom() &&
          !abort.signal.aborted && req.frame() === page.mainFrame()) {
        try {
          return await forward(route, () => {
            forwarded.add(req)
            return relay(route, dest, origin + key, abort.signal, message => {
              forwarded.delete(req)
              runtimeIssue(message)
              return route.abort()
            })
          })
        } catch { return route.abort().catch(() => {}) }
      }
      if (!live && dest.origin === origin && dest.pathname.startsWith(key) &&
          req.method() === 'GET' && !req.redirectedFrom()) {
        try {
          return await forward(route, async () => {
            forwarded.add(req)
            if (!ambiguous && dest.pathname.endsWith('.messages.mjs')) {
              if (traceURL || req.resourceType() !== 'script' || dest.search || dest.hash) ambiguous = true
              else {
                traceURL = req.url()
                try {
                  await page.coverage.startJSCoverage({ resetOnNavigation: false })
                  tracing = true
                } catch { ambiguous = true }
              }
            }
            const response = await route.fetch({ maxRedirects: 0, timeout: 10_000 })
            // Verify a download through the same restricted file handler.
            // Chromium must not save, open or execute the response.
            if (req.isNavigationRequest() && linkFailure?.download === dest.href) {
              downloads.add(req)
              linkFailure.status = response.status()
              return route.fulfill({ status: 204, body: '' })
            }
            if (response.status() < 300 || response.status() >= 400) return route.fulfill({ response })
            if (!linkFailure) blockedRequest = true
            runtimeIssue('Blocked request outside the recorded preview')
            return route.abort()
          })
        } catch { return route.abort().catch(() => {}) }
      }
      if (!linkFailure) blockedRequest = true
      runtimeIssue('Blocked request outside the recorded preview')
      return route.abort()
    }
    page.on('pageerror', error => runtimeIssue(error.message))
    page.on('response', response => {
      if (response.status() >= 400) {
        failedResource(response.request(), response.status())
        issue(response.request().resourceType() + ' HTTP ' + response.status())
      }
    })
    page.on('requestfailed', req => {
      if (downloads.has(req)) return
      // Leaving a document cancels its unfinished fetches. A failure
      // issued by the current page or its navigation still counts.
      if (sweep && !req.isNavigationRequest() && startedAt.get(req) < sweepStep &&
          req.failure()?.errorText === 'net::ERR_ABORTED') return
      // A saved page's content policy can refuse an external script or
      // stylesheet before Chromium asks the frame handler for it.
      if (!live && !forwarded.has(req) && ['script', 'stylesheet'].includes(req.resourceType())) {
        const dest = new URL(req.url())
        if (!linkFailure && (dest.origin !== origin || !dest.pathname.startsWith(key))) blockedRequest = true
      }
      failedResource(req, 0)
      issue(req.resourceType() + ' failed to load')
    })
    page.on('console', msg => {
      if (msg.type() !== 'error' || msg.text() === "Unrecognized Content-Security-Policy directive 'webrtc'.") return
      if (!msg.args().length && /^Framing .*violates the following Content Security Policy directive/.test(msg.text())) {
        frameDenied = true
        return
      }
      if (live && msg.text().startsWith('[vite] failed to connect to websocket.')) hotReloadBlocked = true
      else {
        // Keep page exceptions, load failures, denied requests and missed
        // clicks in errors, independently of the volume of console output.
        if (!live && /^Blocked autofocusing on a <input> element in a cross-origin subframe\.?$/.test(msg.text())) autofocus = true
        else otherConsole = true
        if (diagnostics.size < 4) diagnostics.add(msg.text().slice(0, 140))
      }
    })
    let frame
    if (live) {
      const target = new URL(virtual + '/' + url.pathname.slice(key.length) + url.search + url.hash)
      try {
        await page.goto(target.href, { waitUntil: 'load' })
      } catch (error) {
        if (loadFailure?.type !== 'document') throw error
        return res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({ loadFailure, blockedRequest }))
      }
      frame = page.mainFrame()
    } else {
      await page.setContent('<style>body{margin:0}iframe{border:0;width:100%;height:100%}</style><iframe sandbox="allow-scripts allow-forms"></iframe>')
      // Observe both rejections if Chromium closes mid-navigation.
      const [child] = await Promise.all([
        page.waitForEvent('framenavigated', f => f.url() === url.href),
        page.locator('iframe').evaluate((el, src) => { el.src = src }, url.href),
      ])
      frame = child
      await frame.waitForLoadState('load')
    }
    // Named mockup states may drive several controls after the page loads.
    // Keep ordinary previews fast and never click through an unfinished state.
    await frame.waitForTimeout(200)
    const settled = (timeout, seen = false) => frame.waitForFunction(seen => {
      const data = document.body?.dataset
      if (!data) return false
      // The load event can fire before the application mounts.
      if (!document.body.innerText.trim() && !document.body.querySelector('input,button,select,textarea,canvas,img,svg,video,iframe,[role],[contenteditable]')) return false
      // A page that a click opened may hold hidden fields or empty regions
      // before its first drawing.
      if (seen && !document.body.innerText.trim() && ![...document.body.querySelectorAll('input,button,select,textarea,canvas,img,svg,video,iframe,[contenteditable],[role=button],[role=link],[role=img],[role=tab],[role=menuitem],[role=checkbox],[role=switch],[role=radio]')].some(el => {
        const box = el.getBoundingClientRect()
        return box.width > 0 && box.height > 0 && el.checkVisibility({ visibilityProperty: true, opacityProperty: true })
      })) return false
      const scripted = data.state && data.stateHow
      return data.stateReady === 'true' || (!scripted && data.stateReady !== 'false')
    }, seen, { timeout }).catch(error => {
      if (error.name !== 'TimeoutError') throw error
      return null
    })
    // A busy machine can take longer to deliver a page. Leave time for the
    // clicks, and wait less for a page whose own files failed to load.
    const opened = Date.now()
    const readyLimit = Math.min(opened + 10_000, arrivalLimit - 1500)
    let ready
    do ready = await settled(Math.max(1, Math.min(1000, readyLimit - Date.now())))
    while (!ready && Date.now() < readyLimit && (!loadFailure || Date.now() < opened + 4000))
    if (!ready) {
      keyIssue('The requested preview state did not finish loading. This snapshot is incomplete. No controls were clicked.')
    }
    // A click may open another page. Follow that request, because the old
    // document stays loaded until the new one commits.
    let arrival
    const own = req => { try { return req.isNavigationRequest() && req.frame() === frame } catch { return false } }
    page.on('request', req => { if (own(req)) arrival = { req } })
    page.on('requestfailed', req => { if (arrival?.req === req) arrival.failed = true })
    page.on('framenavigated', f => {
      if (f === frame && arrival) arrival.committed = true
      if (linkFailure?.owner === f && f.url() === linkFailure.target) linkFailure.reached = true
    })
    async function arrived() {
      const until = Math.min(Date.now() + 10_000, arrivalLimit)
      const left = () => Math.max(1, until - Date.now())
      while (arrival) {
        const current = arrival
        while (!current.committed && !current.failed && arrival === current && !loadFailure && Date.now() < until) await frame.waitForTimeout(50)
        if (loadFailure || current.failed) break
        if (arrival !== current) continue
        if (!current.committed) return false
        const loaded = await frame.waitForLoadState('load', { timeout: left() }).then(() => true, error => {
          if (error.name !== 'TimeoutError') throw error
          return false
        })
        if (!loaded || !await settled(left(), true)) return false
        // The destination may forward to another page after its first drawing.
        await frame.waitForTimeout(Math.min(400, left()))
        // It may also have begun another setup step in that time.
        if (arrival === current && !await settled(left(), true)) return false
        if (arrival === current) break
      }
      arrival = undefined
      return true
    }
    if (ready && Object.keys(attributes).length) {
      await frame.evaluate(values => {
        for (const [key, value] of Object.entries(values)) document.documentElement.setAttribute(key, value)
      }, attributes)
      await frame.waitForTimeout(200)
    }
    // Give content that is still loading a short time. Do not wait again for
    // the content that outlasted it, because a page can be meant to stay so.
    let lasting = 0
    async function finishLoading(clicksLeft) {
      let count = await loadingElements(frame)
      if (count > lasting) {
        const until = Math.min(Date.now() + 3000, arrivalLimit - clicksLeft * 1500)
        let calm = 0
        while (calm < 2 && Date.now() < until) {
          await frame.waitForTimeout(100)
          count = await loadingElements(frame)
          calm = count > lasting ? 0 : calm + 1
        }
        lasting = count
        // The page can also have opened another one in that time.
        return arrived()
      }
      lasting = count
      return true
    }
    if (ready && !loadFailure && !await finishLoading(clicks.length)) {
      ready = null
      keyIssue('The requested preview state did not finish loading. This snapshot is incomplete. No controls were clicked.')
    }
    // Only the first and last snapshots travel with the report. Keep the
    // blocked frames even if a later click closes them or leaves the page.
    const blocked = new Set()
    async function observe() {
      const view = await snapshot(frame)
      if (!frame.childFrames().length) return view
      // Allow a late mount or navigation to settle, even when the toolbar
      // already passed the outer page's readiness check.
      const until = Date.now() + 1000
      let frames, complete
      do {
        frames = await embeddedDocuments(frame, frameDenied).catch(() => ({ incomplete: true }))
        complete = !frames.incomplete && frames.visible === frames.populated + (frames.blocked?.length ?? 0)
        if (complete) break
        await frame.waitForTimeout(100)
      } while (Date.now() < until)
      if (frames.visible || frames.incomplete) view.frames = frames
      for (const number of frames.blocked ?? []) blocked.add(number)
      if (frames.incomplete) issue('Studio could not verify all embedded documents. Check a smaller preview.')
      else if (!complete) runtimeIssue('A visible embedded document is empty or blocked. Check the frame content.')
      return view
    }
    const before = await observe()
    let media = ready && !loadFailure ? await mediaSample(page, frame) : undefined
    if (media) {
      // Report passive progression separately. It is never proof of a click.
      await frame.waitForTimeout(150)
      const sample = await mediaSample(page, frame)
      if (sample && sample.kind === media.kind) {
        sample.progressing = media.pixels !== sample.pixels || sample.time > media.time
        media = sample
      }
      before.media = media
    }
    // Photograph the submitted state before following links. Reopen that
    // same entry for every click, including after a broken destination.
    let original, audit, picture
    if (sweep && ready && !loadFailure) {
      picture = await frame.evaluate(({ scroll, pane }) => {
        const doc = document.scrollingElement
        const areas = [doc]
        for (const el of document.querySelectorAll('body *')) {
          if (el === doc || el.clientHeight <= 0 || el.scrollHeight <= el.clientHeight + 1 ||
              !['auto', 'scroll'].includes(getComputedStyle(el).overflowY) ||
              !el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) continue
          areas.push(el)
        }
        const area = areas[pane]
        if (!area) return null
        if (pane) area.scrollIntoView({ block: 'center', behavior: 'instant' })
        area.scrollTo({ top: scroll, behavior: 'instant' })
        const viewport = pane ? area.clientHeight : innerHeight
        return {
          pane, scroll: Math.round(area.scrollTop), height: area.scrollHeight, viewport,
          layout: JSON.stringify(areas.map(el => [el.tagName, el.id, el.clientHeight, el.scrollHeight])),
          panes: areas.length,
        }
      }, { scroll, pane })
      if (!picture) {
        issue('The submitted scroll panel disappeared. Restart this review.')
        picture = {}
      } else {
        picture.layout = createHash('sha256').update(picture.layout).digest('hex')
        if (options.auditLayout && picture.layout !== options.auditLayout) issue('The submitted scroll layout changed. Restart this review.')
        if (picture.viewport > size.height) issue('The scrolling panel is larger than the viewport. Inspect its contents separately.')
      }
      if (scroll || pane) await frame.waitForTimeout(150)
      original = await capture(page)
      picture.scale = original?.scale
      if (!original || original.scale < 0.5) issue('A readable screenshot could not fit. This state remains unverified.')
      if (picture.scroll + picture.viewport < picture.height - 1) {
        picture.next = Math.floor(picture.scroll + picture.viewport * 0.9)
        if (picture.next <= scroll) issue('The preview stopped scrolling before the bottom.')
      } else if (pane + 1 < picture.panes) picture.nextPane = pane + 1
    }
    if (sweep && ready && !loadFailure && !picture?.next && !picture?.nextPane) {
      async function linkList() {
        const documents = [frame]
        if (frame.childFrames().length) await embeddedDocuments(frame, frameDenied, documents)
        const list = []
        for (const owner of documents) {
          const links = owner.locator(':is(a[href],area[href],[role=link]):visible:not([aria-disabled=true] *,[aria-disabled=true],[disabled],[inert],[inert] *)')
          const labels = await links.evaluateAll(nodes => nodes.map(n => [
            n.getAttribute('href'), n.baseURI, n.getAttribute('aria-label') || n.innerText?.slice(0, 80),
          ]))
          for (const [index, label] of labels.entries()) list.push({ owner, control: links.nth(index), label })
        }
        return list
      }
      const labels = list => JSON.stringify(list.map(link => link.label)).replaceAll(origin + key, '/')
      let links = await linkList()
      const initial = labels(links)
      const controls = await frame.locator(':is(button,summary,[role=button]):visible:not([disabled],[aria-disabled=true],[inert] *)')
        .evaluateAll(nodes => nodes.slice(0, 10).map(n => (n.getAttribute('aria-label') || n.innerText || n.localName).slice(0, 48)))
      audit = { total: links.length, checked: 0, changed: false }
      if (controls.length) audit.controls = controls
      const manifest = createHash('sha256').update(initial).digest('hex')
      if (offset && (offset >= links.length || manifest !== options.auditManifest)) {
        issue('The submitted links changed during the sweep.')
      } else for (let i = offset; i < audit.total; i++) {
        // Leave time for a slow destination and for returning the partial
        // inspection. The server continues only with an identical link list.
        if (i > offset && (Date.now() > arrivalLimit - 40000 || i - offset >= 32)) {
          audit.next = i
          audit.manifest = manifest
          break
        }
        const [href, base, name] = links[i].label
        let target
        try {
          if (href !== null) target = new URL(href, base)
        } catch {
          issue('Link ' + (i + 1) + ' has an invalid address.')
          continue
        }
        if (target && target.origin !== origin) {
          audit.external = (audit.external ?? 0) + 1
          if ((audit.addresses ??= []).length < 6) audit.addresses.push((target.host || target.protocol).slice(0, 80))
          continue
        }
        if (target && !target.pathname.startsWith(key)) {
          issue('Link ' + (i + 1) + ' ' + (name || '').slice(0, 32) + ' leaves the recorded preview. Use a relative path.')
          continue
        }
        const destination = target?.pathname.slice(key.length) || href || 'control'
        const label = 'Link ' + (i + 1) + ' ' + (name || '').slice(0, 32) + ' (' + destination.slice(0, 42) + ')'
        linkFailure = {}
        try {
          if (i > offset) {
            sweepStep++
            arrival = undefined
            lasting = 0
            await frame.goto(url.href, { waitUntil: 'load', timeout: 5000 })
            await frame.waitForTimeout(200)
            if (!await settled(5000, true) || !await finishLoading(0)) throw Error()
            links = await linkList()
            if (initial !== labels(links)) {
              issue('The submitted state changed while reopening.')
              break
            }
          }
          const { owner, control } = links[i]
          await control.scrollIntoViewIfNeeded({ timeout: 1200 })
          const hit = await control.evaluate(el => {
            if (!el.checkVisibility({ opacityProperty: true, visibilityProperty: true })) return
            el.scrollIntoView({ block: 'center', behavior: 'instant' })
            const box = el.getBoundingClientRect()
            for (const rect of el.getClientRects()) {
              for (const portion of [0.5, 0.15, 0.85]) {
                const x = rect.left + rect.width * portion
                const y = rect.top + rect.height / 2
                const found = el.getRootNode().elementFromPoint(x, y)
                if (found && el.contains(found)) {
                  return { x: x - box.left - el.clientLeft, y: y - box.top - el.clientTop }
                }
              }
            }
          })
          if (!hit) {
            audit.covered = (audit.covered ?? 0) + 1
            if ((audit.unavailable ??= []).length < 6) audit.unavailable.push(label)
            continue
          }
          // New windows are forbidden by the sandbox. Keep their internal
          // targets in this disposable frame and perform the real click.
          const download = target && await control.evaluate(el => {
            el.setAttribute('target', '_self')
            const download = el.hasAttribute('download')
            el.removeAttribute('download')
            return download
          })
          if (download) linkFailure.download = target.href.split('#')[0]
          const source = owner.url()
          const scrolled = href === '#' && await owner.evaluate(() => scrollY > 0)
          linkFailure.owner = owner
          linkFailure.target = target?.href
          sweepStep++
          arrival = undefined
          await control.click({ timeout: 1600, noWaitAfter: true, position: hit })
          await frame.waitForTimeout(200)
          if (download) {
            const until = Date.now() + 10_000
            while (!linkFailure.status && !linkFailure.message && Date.now() < until) await frame.waitForTimeout(50)
            if (linkFailure.status === 200 && !linkFailure.message) {
              audit.checked++
              audit.downloads = (audit.downloads ?? 0) + 1
            } else issue('Download failed' + (linkFailure.status ? ' HTTP ' + linkFailure.status : ''))
            continue
          }
          const navigated = !!arrival
          if (!await arrived() || !await settled(1600, true) || !await finishLoading(0)) {
            issue('The destination did not render.')
            continue
          }
          const view = await observe()
          const changed = JSON.stringify({ ...before, media: undefined }) !== JSON.stringify(view)
          const anchor = target?.hash && await owner.evaluate(hash =>
            !!document.getElementById(hash) || document.getElementsByName(hash).length > 0, decodeURIComponent(target.hash.slice(1)))
          const ordinary = target && href !== '#'
          const self = ordinary && target.href === source && (navigated || target.hash)
          const top = scrolled && await owner.evaluate(() => scrollY === 0)
          const moved = ordinary && !target.hash && target.href !== source && navigated
          if ((ordinary && owner.url() !== target.href && !linkFailure.reached) || (!changed && !self && !moved && !anchor && !top)) {
            issue('The link did not open its destination.')
            continue
          }
          if (!linkFailure.message) {
            audit.checked++
            if (changed) audit.changed = true
          }
        } catch {
          issue('The link could not be activated or inspected.')
        } finally {
          const message = linkFailure.message
          linkFailure = undefined
          if (message) issue(label + ': ' + message)
        }
      }
    }
    let linkOnly = clicks.length > 0
    let completed = 0, incomplete = false
    let after
    const changes = []
    for (const click of ready ? clicks : []) {
      if (loadFailure) break
      arrival = undefined
      try {
        const control = frame.locator('css=' + click)
        // Ignore ambient animation when judging an otherwise dead control.
        const stable = media && !media.progressing && (await mediaSample(page, frame))?.pixels === media.pixels
        if (completed === 0) {
          // Once a link leaves the source, buttons at the destination
          // cannot demonstrate a working interaction on that source.
          linkOnly = await control.evaluate(el => {
            const action = el.closest('button,summary,[role=button],a[href],area[href],[role=link]')
            return !!action && !action.matches('button,summary,[role=button]')
          }, null, { timeout: 1600 })
        }
        const option = await control.evaluate(el => el.tagName === 'OPTION' ? el.index : null, null, { timeout: 1600 })
        if (option === null) await control.click({ timeout: 1600, noWaitAfter: true })
        else await control.locator('xpath=ancestor::select[1]').selectOption({ index: option }, { timeout: 1600 })
        completed++
        await frame.waitForTimeout(200)
        incomplete = !await arrived() || (!loadFailure && !await finishLoading(clicks.length - completed))
        if (incomplete) keyIssue('The page that click ' + completed + ' opened did not finish loading. This snapshot is incomplete.')
        const previous = after ?? before
        // A page without a body has no snapshot. The reason is already named.
        const view = await observe().catch(error => { if (!incomplete) throw error })
        if (!view) break
        after = view
        const previousDOM = { ...previous, media: undefined }
        const next = await mediaSample(page, frame)
        const visualChange = media && next && (media.playing !== next.playing || (stable && media.pixels !== next.pixels))
        changes.push(JSON.stringify(previousDOM) !== JSON.stringify(after) ||
          documentStarts.get(previous) !== documentStarts.get(after) || !!visualChange)
        if (next) {
          if (media?.progressing && (next.kind !== 'video' || next.playing)) next.progressing = true
          after.media = next
        }
        media = next
        if (incomplete) break
      } catch {
        issue('Click ' + (completed + 1) + ' failed. Check that the selector matches one actionable control.')
        break
      }
    }
    // Bound the result even for multibyte content and hostile documents.
    if (frameDenied && !blocked.size) runtimeIssue('Studio blocked a frame. Embed a self-contained document in the preview.')
    const report = { before, completed, changes, after, audit, picture, errors: [...errors], loadFailure, blockedRequest }
    if (linkOnly) report.linkOnly = true
    if (blocked.size) report.frames = { blocked: [...blocked] }
    if (runtimeFailure) report.runtimeFailure = true
    if (autofocus || otherConsole) {
      report.diagnostics = [...diagnostics]
      report.consoleError = true
      if (autofocus && !otherConsole && completed > 0 && await frame.evaluate(() =>
        document.activeElement?.matches('input[autofocus]') && document.activeElement.getClientRects().length > 0)) {
        report.recoveredAutofocus = true
      }
    }
    if (colorScheme) report.colorScheme = colorScheme
    if (properties || Object.keys(attributes).length) {
      if (properties) report.styleSelector = selector
      if (!ready || loadFailure || incomplete || completed !== clicks.length) {
        report.styleError = 'The preview or its clicks did not finish. No styles were verified.'
      } else {
        Object.assign(report, await measureStyles(frame, { attributes, selector, properties }))
        if (!report.styleError && Object.keys(attributes).length) report.styleAttributes = attributes
      }
      if (report.styleError) report.errors.unshift(report.styleError)
    }
    if (hotReloadBlocked) report.hotReload = 'Vite cannot reload automatically. Studio blocks WebSockets.'
    const encode = () => JSON.stringify(report).replaceAll(key.split('/')[2], '[frame]')
    if (reportBytes(encode()) > 7400) {
      report.truncated = true
      if (audit?.controls) audit.controls = audit.controls.slice(0, 3)
      if (audit?.unavailable) audit.unavailable = audit.unavailable.slice(0, 2)
      if (audit?.addresses) audit.addresses = audit.addresses.slice(0, 2)
      if (report.diagnostics) report.diagnostics = report.diagnostics.slice(0, 1).map(text => text.slice(0, 80))
      for (const view of [before, after].filter(Boolean)) {
        if (view.frames) delete view.frames.samples
        view.text = view.text.slice(0, 300)
        view.controls = view.controls.slice(0, 4)
      }
    }
    // Prefer the requested measurements over verbose page text and console
    // messages. Keep the non-image report within the service's byte budget.
    if (reportBytes(encode()) > 7400) {
      for (const view of [before, after].filter(Boolean)) {
        view.text = view.text.slice(0, 40)
        view.controls = []
        view.font = view.font.slice(0, 32)
      }
      report.errors = report.errors.slice(0, 2).map(message => message.slice(0, 80))
    }
    if (reportBytes(encode()) > 7400 && report.fontFaces?.length) {
      report.fontFacesTruncated = true
      while (report.fontFaces.length && reportBytes(encode()) > 7400) report.fontFaces.pop()
    }
    if (reportBytes(encode()) > 7400 && report.computedStyles) {
      delete report.computedStyles
      report.styleError = 'Computed styles exceed the report limit. Request fewer properties.'
      report.errors.unshift(report.styleError)
    }
    if (screenshot === true) {
      const picture = sweep ? original : await capture(page)
      if (picture) {
        report.screenshot = picture.jpeg.toString('base64')
        if (picture.scale < 1) report.screenshotScale = picture.scale
      } else report.screenshotOmitted = 'The image exceeds the link budget.'
    }
    if (tracing && !ambiguous && documents === 1 && !errors.size && !loadFailure) {
      try {
        const reads = messageReads(await page.coverage.stopJSCoverage(), traceURL)
        if (reads && !ambiguous && documents === 1) report.messageReads = reads
      } catch { /* Missing coverage only costs a future check. */ }
    }
    if (live) {
      await page.goto('about:blank')
      page.off('crash', stop)
      tab.handle = undefined
      for (const event of ['pageerror', 'request', 'response', 'requestfailed', 'framenavigated', 'console']) page.removeAllListeners(event)
      reusable = !abort.signal.aborted
    }
    res.off('close', stop)
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(encode())
  } finally {
    clearTimeout(timer)
    abort.abort()
    budget.sample(resources(), busy.size)
    if (tab && reusable) tab.timer = setTimeout(() => void retire(tab), idle)
    else if (tab) await retire(tab)
    budget.sample(resources(), busy.size)
    busy.delete(id)
    // A long queue might never drain. Use the first live observation to
    // open more slots within this burst if the measured headroom permits.
    if (live && reusable && !measuredLive && budget.peak > 0) {
      measuredLive = true
      budget.finish()
      if (busy.size) budget.begin(resources())
    } else if (!busy.size) budget.finish()
    pump()
    scheduleRetirement()
  }
}

function scheduleRetirement() {
  if (busy.size) return
  clearTimeout(idleBrowser)
  idleBrowser = setTimeout(async () => {
    const old = launching
    launching = undefined
    await old?.then(browser => browser.close()).catch(() => {})
  }, idle + 1000)
}

const server = createServer({ requestTimeout: 5000 }, async (req, res) => {
  if (req.method === 'GET' && req.url === '/health') return res.writeHead(204).end()
  if (req.method === 'GET' && req.url === '/capacity') {
    const now = resources()
    return res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({
      active: busy.size, queued: waiting.length, slots: budget.slots(now, busy.size),
      estimatedBytes: budget.bytes, estimatedTasks: budget.tasks, batches: budget.samples, relayRequests: inFlight,
      memoryBytes: now.memory, tasks: now.tasks,
    }))
  }
  // Only recovery probes launch Chrome. Routine liveness checks stay cheap.
  if (req.method === 'GET' && req.url === '/ready') {
    const browser = await chromiumInstance().catch(() => null)
    scheduleRetirement()
    return res.writeHead(browser?.isConnected() ? 204 : 503).end()
  }
  if (req.method !== 'POST' || req.url !== '/inspect') return res.writeHead(404).end()
  try {
    let data = ''
    req.setEncoding('utf8')
    for await (const chunk of req) {
      data += chunk
      if (data.length > 16384) return res.writeHead(413).end()
    }
    await inspect(JSON.parse(data), res)
  } catch {
    if (!res.headersSent) res.writeHead(502).end()
  }
}).listen(8090, process.env.STUDIO_BROWSER_BIND || '127.0.0.1')


async function shutdown() {
  server.close()
  server.closeAllConnections()
  clearTimeout(idleBrowser)
  const browser = await launching?.catch(() => null)
  await browser?.close().catch(() => {})
  process.exit(0)
}
process.once('SIGTERM', shutdown)
process.once('SIGINT', shutdown)
