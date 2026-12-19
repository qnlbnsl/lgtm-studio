// Run in the review browser image with the test mounted beside browser.mjs.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:http'
import test from 'node:test'
import { setTimeout as wait } from 'node:timers/promises'

test('inspect waits for a named mockup state before observing or clicking', async t => {
  const host = '127.0.0.1'
  const path = '/lgtm-frame/' + 'a'.repeat(52) + '/'
  const frames = createServer((req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('/offline')) return res.writeHead(502).end()
    if (req.url.endsWith('/broken')) return res.end('<button>Continue</button><script src="offline"></script>')
    if (req.url.endsWith('/dead')) return res.end('<button>Does nothing</button>')
    if (req.url.endsWith('/empty')) return res.end('<body></body>')
    if (req.url.endsWith('/plain')) return res.end('<body data-state="active">Ordinary screen</body>')
    res.end(`<body data-state="scan" data-state-how="controls">
      <button onclick="this.textContent='Wrong step'">Models</button>
      <script>
        if (location.pathname.endsWith('/slow')) setTimeout(() => {
          document.body.innerHTML = '<button onclick="this.textContent=1">Add folder</button>'
          document.body.dataset.stateReady = 'true'
        }, 750)
      </script></body>`)
  })
  frames.listen(0, host)
  await once(frames, 'listening')
  t.after(() => frames.close())
  const server = spawn(process.execPath, ['browser.mjs'], {
    env: { ...process.env, STUDIO_FRAME_HOST: host, STUDIO_BROWSER_BIND: host }, stdio: 'inherit',
  })
  t.after(() => { server.kill('SIGKILL') })
  const base = 'http://' + host + ':8090'
  for (let n = 0; n < 50; n++) {
    if ((await fetch(base + '/health').catch(() => null))?.ok) break
    await wait(50)
  }
  async function inspect(entry, clicks) {
    const response = await fetch(base + '/inspect', {
      method: 'POST', body: JSON.stringify({ path: path + entry, port: frames.address().port, viewport: 'desktop', clicks }),
    })
    assert.equal(response.status, 200)
    return response.json()
  }
  const slow = await inspect('slow', ['button'])
  assert.equal(slow.before.text, 'Add folder')
  assert.equal(slow.after.text, '1')
  assert.equal(slow.completed, 1)
  assert.deepEqual(slow.changes, [true])
  const dead = await inspect('dead', ['button'])
  assert.equal(dead.completed, 1)
  assert.deepEqual(dead.changes, [false])
  assert.deepEqual(slow.errors, [])
  const plain = await inspect('plain', [])
  assert.equal(plain.before.text, 'Ordinary screen')
  assert.deepEqual(plain.errors, [])
  const broken = await inspect('broken', ['button'])
  assert.deepEqual(broken.loadFailure, { type: 'script', status: 502 })
  assert.equal(broken.completed, 0)
  const empty = await inspect('empty', [])
  assert.equal(empty.loadFailure, undefined)
  assert.equal(empty.before.elements, 0)
  const stuck = await inspect('stuck', ['button'])
  assert.equal(stuck.completed, 0)
  assert.equal(stuck.after, undefined)
  assert.match(stuck.errors.join(' '), /incomplete/)
})
