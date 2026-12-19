// Only Studio can reach this service. Never accept a caller-supplied host,
// arbitrary URL, script, browser profile or path outside one keyed frame.
import { createServer } from 'node:http'
import { chromium } from 'playwright-core'

const serverHost = process.env.STUDIO_FRAME_HOST || 'server'
let active = 0

async function snapshot(frame) {
  return frame.evaluate(() => {
    const root = document.body
    const css = getComputedStyle(root)
    const controls = [...document.querySelectorAll('button,input,select,textarea,a,[role="button"],[role="tab"],summary')]
      .filter(el => el.getClientRects().length).slice(0, 24)
    return {
      text: root.innerText.trim().slice(0, 1250),
      controls: controls.map(el => [
        el.localName, el.getAttribute('aria-label') || el.innerText || el.placeholder || el.id || el.type,
        el.disabled ? 'disabled' : '', el.checked ? 'checked' : '',
        ...['expanded','pressed','selected'].filter(name => el.getAttribute('aria-' + name) === 'true'),
      ].filter(Boolean).join(' ').trim().slice(0, 80)),
      elements: [...root.querySelectorAll('*')].filter(el => el.getClientRects().length).length,
      stylesheets: document.styleSheets.length,
      background: css.backgroundColor, font: css.fontFamily.slice(0, 96),
      width: innerWidth, contentWidth: root.scrollWidth, height: root.scrollHeight,
    }
  })
}

async function inspect({ port, path, clicks = [], viewport }, res) {
  const key = /^\/lgtm-frame\/[a-z2-7]{52}\//.exec(path)?.[0]
  if (!Number.isInteger(port) || port < 1 || port > 65535 || !key ||
      !Array.isArray(clicks) || clicks.length > 3 ||
      clicks.some(s => typeof s !== 'string' || !s || s.length > 200 || s.includes('>>'))) {
    return res.writeHead(400).end()
  }
  const origin = 'http://' + serverHost + ':' + port
  const url = new URL(path, origin)
  if (url.origin !== origin || !url.pathname.startsWith(key)) return res.writeHead(400).end()
  // Chromium startup is an infrastructure failure. No preview has run yet.
  const browser = await chromium.launch({ timeout: 4500 }).catch(() => null)
  if (!browser) return res.writeHead(503).end()
  const stop = () => browser.close().catch(() => {})
  res.once('close', stop)
  const timer = setTimeout(stop, 12000)
  try {
    const size = viewport === 'phone' ? { width: 390, height: 844 } : { width: 1440, height: 950 }
    const context = await browser.newContext({ viewport: size, serviceWorkers: 'block', acceptDownloads: false })
    const page = await context.newPage()
    const errors = new Set()
    let loadFailure
    function failedResource(req, status) {
      const type = req.resourceType()
      if (['document', 'script', 'stylesheet'].includes(type)) loadFailure ??= { type, status }
    }
    const issue = text => { if (errors.size < 6) errors.add(text.slice(0, 140)) }
    await context.routeWebSocket('**/*', socket => socket.close())
    await context.route('**/*', route => {
      const req = route.request()
      const dest = new URL(req.url())
      if (dest.origin === origin && dest.pathname.startsWith(key) &&
          req.method() === 'GET' && !req.redirectedFrom()) return route.continue()
      issue('Blocked request outside the recorded preview')
      return route.abort()
    })
    page.on('pageerror', error => issue(error.message))
    page.on('response', response => {
      if (response.status() >= 400) {
        failedResource(response.request(), response.status())
        issue(response.request().resourceType() + ' HTTP ' + response.status())
      }
    })
    page.on('requestfailed', req => {
      failedResource(req, 0)
      issue(req.resourceType() + ' failed to load')
    })
    page.on('console', msg => { if (msg.type() === 'error' && msg.text() !== "Unrecognized Content-Security-Policy directive 'webrtc'.") issue(msg.text()) })
    await page.setContent('<style>body{margin:0}iframe{border:0;width:100%;height:100%}</style><iframe sandbox="allow-scripts allow-forms"></iframe>')
    const loaded = page.waitForEvent('framenavigated', f => f.url() === url.href)
    await page.locator('iframe').evaluate((el, src) => { el.src = src }, url.href)
    const frame = await loaded
    await frame.waitForLoadState('load')
    // Named mockup states may drive several controls after the page loads.
    // Keep ordinary previews fast and never click through an unfinished state.
    await frame.waitForTimeout(200)
    const ready = await frame.waitForFunction(() => {
      const data = document.body?.dataset
      if (!data) return false
      const scripted = data.state && data.stateHow
      return data.stateReady === 'true' || (!scripted && data.stateReady !== 'false')
    }, null, { timeout: 4000 }).catch(error => {
      if (error.name !== 'TimeoutError') throw error
      if (errors.size >= 6) errors.delete(errors.values().next().value)
      issue('The requested preview state did not finish loading. This snapshot is incomplete. No controls were clicked.')
      return null
    })
    const before = await snapshot(frame)
    let completed = 0
    let after
    const changes = []
    for (const click of ready ? clicks : []) {
      if (loadFailure) break
      try {
        await frame.locator('css=' + click).click({ timeout: 1600 })
        completed++
        await frame.waitForTimeout(200)
        const previous = after ?? before
        after = await snapshot(frame)
        changes.push(JSON.stringify(previous) !== JSON.stringify(after))
      } catch {
        issue('Click ' + (completed + 1) + ' failed. Check that the selector matches one actionable control.')
        break
      }
    }
    // Bound the result even for multibyte content and hostile documents.
    const report = { before, completed, changes, after, errors: [...errors], loadFailure }
    const encode = () => JSON.stringify(report).replaceAll(key.split('/')[2], '[frame]')
    if (Buffer.byteLength(encode()) > 7400) {
      report.truncated = true
      for (const view of [before, after].filter(Boolean)) {
        view.text = view.text.slice(0, 300)
        view.controls = view.controls.slice(0, 4)
      }
    }
    res.writeHead(200, { 'Content-Type': 'application/json' }).end(encode())
  } finally {
    clearTimeout(timer)
    await stop()
  }
}

createServer({ requestTimeout: 5000 }, async (req, res) => {
  if (req.method === 'GET' && req.url === '/health') return res.writeHead(204).end()
  if (req.method !== 'POST' || req.url !== '/inspect') return res.writeHead(404).end()
  if (active >= 2) return res.writeHead(503).end()
  active++
  try {
    let data = ''
    req.setEncoding('utf8')
    for await (const chunk of req) {
      data += chunk
      if (data.length > 4096) return res.writeHead(413).end()
    }
    await inspect(JSON.parse(data), res)
  } catch {
    if (!res.headersSent) res.writeHead(502).end()
  } finally {
    active--
  }
}).listen(8090, process.env.STUDIO_BROWSER_BIND || '127.0.0.1')
