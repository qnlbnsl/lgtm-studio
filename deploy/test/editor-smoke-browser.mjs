import assert from 'node:assert/strict'
import { createHash, randomBytes } from 'node:crypto'
import { execFileSync } from 'node:child_process'
import { readFile, writeFile } from 'node:fs/promises'
import { createServer as createHTTPServer, get } from 'node:http'
import { createServer as createHTTPSServer } from 'node:https'
import { join } from 'node:path'
import { chromium, expect } from '@playwright/test'

const [upstream, scratch] = process.argv.slice(2)
const [cert, key] = await Promise.all(['cert.pem', 'key.pem'].map((name) => readFile(join(scratch, name))))
const secret = randomBytes(32).toString('hex')
const checkout = join(scratch, 'smoke-design.fig')
const designPath = '/files/smoke-design.fig'
const frameCookie = 'lgtm_frame_smoke=' + secret
const tag = (bytes) => '"' + createHash('sha256').update(bytes).digest('hex') + '"'
const demo = await fetch(new URL('/demo.fig', upstream), { signal: AbortSignal.timeout(15000) })
assert.equal(demo.status, 200)
const original = Buffer.from(await demo.arrayBuffer())
assert.ok(original.length > 0)
await writeFile(checkout, original)

const reads = []
const writes = []
let committed = false
async function design(request, response, address) {
  if (address.searchParams.get('lgtm_frame') !== secret) {
    response.writeHead(404).end()
    return
  }
  if (request.method === 'GET') {
    reads.push({ cookie: request.headers.cookie })
    response.writeHead(200, {
      'Content-Type': 'application/octet-stream',
      'Lgtm-Design-File': '1',
      ...(committed ? { 'Lgtm-Design-Read-Only': '1' } : {}),
      ETag: tag(original)
    }).end(original)
    return
  }
  assert.equal(request.method, 'PUT')
  const chunks = []
  for await (const chunk of request) chunks.push(chunk)
  const body = Buffer.concat(chunks)
  const base = request.headers['if-match']
  const requestKey = request.headers['lgtm-request-key']
  const cookie = request.headers.cookie
  const current = await readFile(checkout)
  if (!requestKey || base !== tag(current)) {
    writes.push({ status: 412, base, requestKey, cookie })
    response.writeHead(412).end()
    return
  }
  await writeFile(checkout, body)
  const etag = tag(body)
  writes.push({ status: 204, base, etag, requestKey, cookie })
  response.writeHead(204, { ETag: etag }).end()
}

function frameRequest(request, response) {
  const address = new URL(request.url, 'https://127.0.0.1')
  response.setHeader('Referrer-Policy', 'no-referrer')
  if (address.pathname === designPath) {
    void design(request, response, address).catch((error) => {
      console.error(error.message)
      response.writeHead(500).end()
    })
    return
  }
  if (address.searchParams.get('lgtm_frame') === secret) {
    response.setHeader('Set-Cookie', frameCookie + '; Path=/; HttpOnly; Secure; SameSite=None; Partitioned')
  } else if (!request.headers.cookie?.split('; ').includes(frameCookie)) {
    response.writeHead(404).end()
    return
  }
  const assetURL = new URL(upstream)
  assetURL.pathname = address.pathname
  get(assetURL, (asset) => {
    response.writeHead(asset.statusCode, asset.headers)
    asset.pipe(response)
  }).on('error', () => response.writeHead(502).end())
}

async function listen(server, scheme) {
  await new Promise((resolve, reject) => {
    server.once('error', reject)
    server.listen(0, '127.0.0.1', resolve)
  })
  return { server, origin: scheme + '://127.0.0.1:' + server.address().port }
}

const frame = await listen(createHTTPSServer({ cert, key }, frameRequest), 'https')
let website, browser
const outside = []
try {
  const frameEntry = new URL('/', frame.origin)
  frameEntry.searchParams.set('lgtm_frame', secret)
  frameEntry.searchParams.set('file', new URL(designPath + frameEntry.search, frame.origin).href)
  website = await listen(createHTTPServer((_request, response) => {
    response.writeHead(200, { 'Content-Type': 'text/html' }).end(
      '<!doctype html><iframe title="Design editor" sandbox="allow-scripts allow-popups allow-forms allow-same-origin allow-downloads" ' +
      'style="width:100%;height:95vh" src="' + frameEntry.href.replaceAll('&', '&amp;') + '"></iframe>'
    )
  }), 'http')
  browser = await chromium.launch()
  const context = await browser.newContext({ ignoreHTTPSErrors: true, viewport: { width: 1440, height: 900 } })
  const page = await context.newPage()
  await context.addCookies([{ name: 'test_cookie', value: 'must-not-send', url: frame.origin }])
  // Every request of the page and its frame must stay on the two origins of the stack. A request
  // anywhere else is refused here and listed, so that the smoke fails on it.
  await context.route('**/*', (route) => {
    const address = new URL(route.request().url())
    if ([website.origin, frame.origin].includes(address.origin)) return route.continue()
    outside.push(address.origin + address.pathname)
    return route.abort()
  })
  page.on('websocket', (socket) => {
    const address = new URL(socket.url())
    if (address.host !== new URL(frame.origin).host) outside.push(address.origin + address.pathname)
  })
  await page.addInitScript((origin) => {
    if (window !== window.top) return
    window.dirtyMessages = []
    window.addEventListener('message', (event) => {
      if (event.origin === origin && event.source === document.querySelector('iframe')?.contentWindow &&
          event.data?.type === 'lgtm-design-dirty') window.dirtyMessages.push(event.data)
    })
  }, frame.origin)
  const expectDirty = (dirty) => expect.poll(() => page.evaluate(() => window.dirtyMessages.at(-1)))
    .toEqual({ type: 'lgtm-design-dirty', dirty })
  await page.goto(website.origin)
  const editor = page.frameLocator('iframe[title="Design editor"]')
  await expect(editor.getByText('smoke-design', { exact: true }).first()).toBeVisible({ timeout: 60_000 })
  const canvas = editor.locator('canvas[data-test-id="canvas-element"]')
  await expect(canvas).toBeVisible()
  assert.deepEqual(reads, [{ cookie: undefined }])
  await expectDirty(false)

  await canvas.click({ position: { x: 220, y: 150 } })
  await page.keyboard.press('r')
  const box = await canvas.boundingBox()
  assert.ok(box)
  await page.mouse.move(box.x + 225, box.y + 160)
  await page.mouse.down()
  await page.mouse.move(box.x + 290, box.y + 216, { steps: 6 })
  await page.mouse.up()
  await expectDirty(true)

  const save = async (status) => {
    const done = page.waitForResponse((reply) => new URL(reply.url()).pathname === designPath &&
      reply.request().method() === 'PUT', { timeout: 20000 })
    await page.keyboard.press('Control+s')
    assert.equal((await done).status(), status)
  }
  await save(204)
  await expectDirty(false)
  const saved = await readFile(checkout)
  assert.notEqual(tag(saved), tag(original))
  assert.match(execFileSync('unzip', ['-Z1', checkout], { encoding: 'utf8' }), /^canvas\.fig$/m)
  await save(204)
  assert.equal(writes[0].base, tag(original))
  assert.equal(writes[1].base, writes[0].etag)
  assert.notEqual(writes[0].requestKey, writes[1].requestKey)
  assert.ok(writes.every(({ cookie }) => cookie === undefined))

  await writeFile(checkout, original)
  await page.keyboard.press('Control+z')
  await expectDirty(true)
  await save(412)
  await expect(editor.getByText('The file changed since you opened it.', { exact: true })).toBeVisible()
  await expectDirty(true)
  assert.deepEqual(await readFile(checkout), original)
  await editor.locator('[data-test-id="tabbar-tab"]').filter({ hasText: 'smoke-design' }).click({ button: 'middle' })
  await editor.getByRole('button', { name: 'Don’t Save' }).click()
  await expectDirty(false)
  // A kept revision should explain how to keep edits before the first Save.
  committed = true
  const preview = await context.newPage()
  await preview.goto(website.origin)
  const notice = preview.frameLocator('iframe[title="Design editor"]').getByText(
    'This revision is read-only. Use Save As to keep your edits in a copy.', { exact: true })
  await expect(notice.first()).toBeVisible({ timeout: 60_000 })
  assert.equal(writes.length, 3)
  await preview.close()
  assert.deepEqual(outside, [], 'The editor made requests outside the stack.')
  process.stdout.write('OpenPencil opened the design over HTTPS, saved twice, showed the stale save refusal and the read-only notice, and made no request outside the stack.\n')
} finally {
  if (outside.length > 0) console.error('Requests outside the stack:', [...new Set(outside)].join(' '))
  await browser?.close()
  for (const server of [frame.server, website?.server]) {
    if (server) await new Promise((resolve) => server.close(resolve))
  }
}
