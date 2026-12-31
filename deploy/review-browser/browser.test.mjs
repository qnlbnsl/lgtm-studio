// Run in the review browser image with the test mounted beside browser.mjs.
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { createServer } from 'node:http'
import test from 'node:test'
import { setTimeout as wait } from 'node:timers/promises'

const host = '127.0.0.1'
const path = '/lgtm-frame/' + 'a'.repeat(52) + '/'
const base = 'http://' + host + ':8090'

async function fixture(t, handler) {
  const frames = createServer(handler)
  frames.listen(0, host)
  await once(frames, 'listening')
  t.after(() => {
    frames.close()
    frames.closeAllConnections()
  })
  const server = spawn(process.execPath, ['browser.mjs'], {
    env: { ...process.env, STUDIO_FRAME_HOST: host, STUDIO_BROWSER_BIND: host, STUDIO_BROWSER_IDLE_MS: '1000' },
    stdio: 'inherit',
  })
  t.after(async () => {
    if (server.exitCode !== null || server.signalCode !== null) return
    const exited = once(server, 'exit')
    server.kill('SIGTERM')
    await exited
  })
  for (let n = 0; n < 50; n++) {
    assert.equal(server.exitCode, null)
    if ((await fetch(base + '/health').catch(() => null))?.ok) break
    await wait(50)
  }
  const port = frames.address().port
  function request(entry, options, signal) {
    return fetch(base + '/inspect', {
      method: 'POST', signal,
      body: JSON.stringify({ path: path + entry, port, viewport: 'desktop', ...options }),
    })
  }
  async function inspect(entry, clicks = [], options = {}) {
    const response = await request(entry, { clicks, ...options })
    assert.equal(response.status, 200, entry)
    return response.json()
  }
  return { inspect, request }
}

test('inspect waits for a named mockup state before observing or clicking', async t => {
  const { inspect } = await fixture(t, (req, res) => {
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
  assert.equal(broken.blockedRequest, undefined)
  assert.equal(broken.completed, 0)
  const empty = await inspect('empty', [])
  assert.equal(empty.loadFailure, undefined)
  assert.equal(empty.before.elements, 0)
  const stuck = await inspect('stuck', ['button'])
  assert.equal(stuck.completed, 0)
  assert.equal(stuck.after, undefined)
  assert.match(stuck.errors.join(' '), /incomplete/)
})

const first = { agent: '1'.repeat(64), session: '2'.repeat(64) }
const second = { ...first, agent: '3'.repeat(64) }

test('live inspections load root-relative assets and keep storage private until the assignment expires', async t => {
  const requests = []
  const { inspect } = await fixture(t, (req, res) => {
    requests.push({ url: req.url, cookie: req.headers.cookie })
    if (req.url === path + 'app.js?build=7') {
      res.setHeader('Content-Type', 'text/javascript')
      return res.end(`
        const button = document.querySelector('button')
        const value = localStorage.demo
        button.textContent = document.cookie === (value ? 'demo=' + value : '') ? value || 'fresh' : 'wrong cookie'
        button.onclick = () => {
          localStorage.demo = button.textContent = location.search.slice(1)
          document.cookie = 'demo=' + localStorage.demo
        }
      `)
    }
    if (req.url === path + 'icon.svg') {
      res.setHeader('Content-Type', 'image/svg+xml')
      return res.end('<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="10"/></svg>')
    }
    res.setHeader('Content-Type', 'text/html')
    res.end('<button></button><img src="/icon.svg"><script type="module" src="/app.js?build=7"></script>')
  })
  const [builder, reviewer] = await Promise.all([
    inspect('demo?builder', ['button'], { ...first, screenshot: true }),
    inspect('demo?reviewer', ['button'], second),
  ])
  for (const report of [builder, reviewer]) {
    assert.equal(report.before.text, 'fresh')
    assert.deepEqual(report.errors, [])
    assert.deepEqual(report.changes, [true])
  }
  assert.equal(builder.after.text, 'builder')
  assert.equal(reviewer.after.text, 'reviewer')
  const jpeg = Buffer.from(builder.screenshot, 'base64')
  assert.equal(jpeg.readUInt16BE(), 0xffd8)
  assert.ok(jpeg.length <= 32 * 1024)
  assert.equal(reviewer.screenshot, undefined)
  const [again, independent] = await Promise.all([inspect('demo', [], first), inspect('demo', [], second)])
  assert.equal(again.before.text, 'builder')
  assert.equal(independent.before.text, 'reviewer')
  assert.equal(requests.filter(r => r.url === path + 'icon.svg').length, 4)
  assert.ok(requests.every(r => r.url.startsWith(path) && !r.cookie))
  const replaced = await inspect('demo', [], { ...first, session: '4'.repeat(64) })
  assert.equal(replaced.before.text, 'fresh')
  await wait(1200)
  assert.equal((await inspect('demo', [], second)).before.text, 'fresh')
})

test('a second live request waits for the agent’s tab and a disconnected client releases its tab', { timeout: 15000 }, async t => {
  const held = new Map()
  const started = []
  const { inspect, request } = await fixture(t, (req, res) => {
    const name = req.url.slice(path.length)
    started.push(name)
    res.setHeader('Content-Type', 'text/html')
    if (name.startsWith('hold')) held.set(name, res)
    else res.end('<body>Ready</body>')
  })
  const canceled = new AbortController()
  const firstCheck = assert.rejects(request('hold1', first, canceled.signal), { name: 'AbortError' })
  const other = inspect('hold2', [], second)
  for (let n = 0; n < 300 && held.size !== 2; n++) await wait(20)
  assert.equal(held.size, 2)
  const queued = new AbortController()
  const waiting = assert.rejects(request('abandoned', second, queued.signal), { name: 'AbortError' })
  const third = inspect('third', [], first)
  // A running check survives the idle deadline. A canceled waiter never opens a tab.
  await wait(1100)
  queued.abort()
  await waiting
  assert.equal(started.length, 2)
  const closed = once(held.get('hold1'), 'close')
  canceled.abort()
  await Promise.all([closed, firstCheck])
  assert.equal((await third).before.text, 'Ready')
  held.get('hold2').end('<body>Finished</body>')
  assert.equal((await other).before.text, 'Finished')
  assert.equal((await inspect('retry', [], first)).before.text, 'Ready')
  assert.ok(!started.includes('abandoned'))
})

test('inspection rejects redirected scripts and requests outside the keyed frame', async t => {
  const outside = []
  const { inspect, request } = await fixture(t, (req, res) => {
    const target = 'http://' + host + ':' + req.socket.localPort + '/outside'
    if (req.url === path + 'redirect.js') return res.writeHead(302, { location: target }).end()
    if (req.url === path + 'demo') {
      res.setHeader('Content-Type', 'text/html')
      return res.end(`<body>Demo<script src="redirect.js"></script><img src="${target}"></body>`)
    }
    outside.push(req.url)
    res.end()
  })
  assert.equal((await request('../outside', first)).status, 400)
  for (const options of [first, {}]) {
    const report = await inspect('demo', [], options)
    assert.deepEqual(outside, [])
    assert.equal(report.before.text, 'Demo')
    assert.equal(report.loadFailure?.type, options.session ? undefined : 'script')
    if (!options.session) assert.equal(report.blockedRequest, true)
    assert.match(report.errors.join(' '), /Blocked request/)
  }
})

test('saved previews report a policy denial even before a request reaches the frame handler', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.setHeader('Content-Security-Policy', "default-src 'none'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; sandbox allow-scripts allow-popups allow-forms")
    const src = 'https://outside.invalid/missing.js'
    if (req.url.endsWith('/initial')) return res.end(`<body>Page<script src="${src}"></script>`)
    res.end(`<button id="open">Open</button><script>
      document.querySelector('#open').onclick = () => {
        const script = document.createElement('script')
        script.src = '${src}'
        script.onerror = () => { throw Error('missing script') }
        document.body.appendChild(script)
      }
    </script>`)
  })
  for (const report of [await inspect('initial'), await inspect('click', ['#open'])]) {
    assert.equal(report.blockedRequest, true, JSON.stringify(report))
  }
})

test('live sandbox denials and page exceptions stay diagnostic while real load failures block', async t => {
  const requests = []
  const { inspect } = await fixture(t, (req, res) => {
    requests.push(req.url)
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('/missing.css')) return res.writeHead(404).end()
    if (req.url.endsWith('/missing.js')) return res.writeHead(502).end()
    if (req.url.endsWith('/missing')) return res.writeHead(404).end('Missing')
    const extra = req.url.endsWith('/style') ? '<link rel="stylesheet" href="/missing.css">'
      : req.url.endsWith('/script') ? '<script src="/missing.js"></script>' : ''
    res.end(`<body>Demo<script src="https://outside.invalid/script.js"></script>
      <link rel="stylesheet" href="https://outside.invalid/style.css">
      <iframe src="/nested"></iframe>
      <script>fetch('/write', {method:'POST'}).catch(() => {}); throw Error('sample exception')</script>${extra}`)
  })
  const report = await inspect('demo', [], first)
  assert.equal(report.runtimeFailure, true)
  assert.equal(report.loadFailure, undefined)
  assert.match(report.errors.join(' '), /Blocked request/)
  assert.deepEqual((await inspect('style', [], first)).loadFailure, { type: 'stylesheet', status: 404 })
  assert.deepEqual((await inspect('script', [], first)).loadFailure, { type: 'script', status: 502 })
  assert.deepEqual((await inspect('missing', [], first)).loadFailure, { type: 'document', status: 404 })
  assert.ok(!requests.some(url => url.endsWith('/write') || url.endsWith('/nested')))
})

test('style checks measure one element after clicks and isolate root profiles and media', async t => {
  const { inspect } = await fixture(t, (_req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<style>
      @font-face { font-family: Demo; src: url(demo.woff2) }
      @font-face { font-family: Demo; font-weight: bold; src: url(demo-bold.woff2) }
      :root { --scheme: light; --gap: 4px }
      @media (prefers-color-scheme: dark) { :root { --scheme: dark } }
      :root[data-density="regular"] { --gap: 12px }
      :root[data-theme="dark"][data-terminal-ligatures="true"][data-interface-font="system"] { --profile: dark-system-ligatures }
      button { padding: var(--gap); color: blue }
      button.selected { color: green }
    </style><button onclick="this.className='selected'">Select</button><button>Other</button>`)
  })
  const attrs = { 'data-theme': 'dark', 'data-density': 'regular', 'data-interface-font': 'system', 'data-terminal-ligatures': 'true' }
  const options = { color_scheme: 'dark', style_attributes: attrs, style_properties: ['--profile', '--scheme', '--gap'] }
  for (const target of [{}, first]) {
    const root = await inspect('style', [], { ...target, ...options })
    assert.deepEqual(root.computedStyles, { '--scheme': 'dark', '--gap': '12px', '--profile': 'dark-system-ligatures' })
    assert.deepEqual(root.styleAttributes, attrs)
    assert.deepEqual(root.fontFaces, [{ family: 'Demo', status: 'unloaded' }])
    assert.equal(root.colorScheme, 'dark')
    assert.equal(root.styleSelector, ':root')
    assert.deepEqual(root.errors, [])
    const clicked = await inspect('style', ['button:first-of-type'], { ...target, ...options,
      style_selector: 'button.selected', style_properties: ['color', 'padding-left'] })
    assert.deepEqual(clicked.computedStyles, { color: 'rgb(0, 128, 0)', 'padding-left': '12px' })
    const plain = await inspect('style', [], { ...target, style_properties: options.style_properties })
    assert.deepEqual(plain.computedStyles, { '--scheme': 'light', '--gap': '4px', '--profile': '' })
  }
})

test('style reads reject unsafe options and explain incomplete measurements', async t => {
  const { request, inspect } = await fixture(t, (_req, res) => {
    res.setHeader('Content-Type', 'text/html; charset=utf-8')
    res.end(`<style>:root { --long: ${'x'.repeat(4600)}; --wide: ${'漢'.repeat(1200)} }</style>
      <b>One</b><b>Two</b><button onclick="document.documentElement.removeAttribute('data-theme')">Reset</button>
      <p>${'漢'.repeat(1400)}</p>`)
  })
  for (const options of [
    { style_selector: ':root' }, { style_properties: [] }, { style_properties: ['color;'] },
    { style_properties: ['color', 'color'] }, { style_properties: ['c'.repeat(101)] }, { style_properties: Array(17).fill('color') },
    { color_scheme: 'auto' }, { style_attributes: { onclick: 'bad' } },
    { style_attributes: { 'data-theme': '<bad>' } }, { style_attributes: { 'data-theme': 1 } },
    { style_attributes: Object.fromEntries([1, 2, 3, 4, 5].map(n => ['data-' + n, 'x'])) },
  ]) assert.equal((await request('style', options)).status, 400)
  for (const [selector, error] of [['b', /multiple/], ['.missing', /no element/], ['[', /invalid/]]) {
    const result = await inspect('style', [], { style_selector: selector, style_properties: ['color'] })
    assert.equal(result.computedStyles, undefined)
    assert.match(result.styleError, error)
    assert.ok(result.errors.includes(result.styleError))
  }
  const changed = await inspect('style', ['button'], { style_attributes: { 'data-theme': 'dark' }, style_properties: ['color'] })
  assert.match(changed.styleError, /changed/)
  assert.equal(changed.computedStyles, undefined)
  const long = await inspect('style', [], { style_properties: ['--long'] })
  assert.equal(long.computedStyles, undefined)
  assert.match(long.styleError, /limit/)
  const bounded = await inspect('style', ['button'], { style_properties: ['--wide'] })
  assert.equal(bounded.truncated, true)
  assert.equal(bounded.computedStyles['--wide'], '漢'.repeat(1200))
  assert.ok(Buffer.byteLength(JSON.stringify(bounded)) <= 7400)
})

test('recovery starts a browser and a late mount can select a native option', async t => {
  const { inspect } = await fixture(t, (_, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<body><div id="app"></div><script>setTimeout(() => {
      document.querySelector('#app').innerHTML = '<select><option>Day</option><option id="dark">Night</option></select>'
      document.querySelector('select').onchange = () => document.body.append('Changed')
    }, 500)</script>`)
  })
  assert.equal((await fetch(base + '/ready')).status, 204)
  const report = await inspect('late', ['#dark'], first)
  assert.equal(report.completed, 1)
  assert.match(report.after.text, /Changed/)
  assert.deepEqual(report.errors, [])
})

test('two live module graphs share the machine without filling its 64 call slots', async t => {
  let active = 0
  let peak = 0
  let rejected = 0
  let served = 0
  const { inspect } = await fixture(t, (req, res) => {
    if (req.url.endsWith('/entry')) {
      const modules = Array.from({ length: 128 }, (_, i) => 'import "/module-' + i + '.js";').join('\n')
      res.setHeader('Content-Type', 'text/html')
      return res.end('<body><script type="module">' + modules + 'document.body.textContent = "Loaded " + window.count</script>')
    }
    if (!req.url.endsWith('.js')) return res.writeHead(204).end()
    if (active >= 64) {
      rejected++
      return res.writeHead(502).end()
    }
    peak = Math.max(peak, ++active)
    res.once('close', () => { active-- })
    setTimeout(() => {
      served++
      res.setHeader('Content-Type', 'text/javascript')
      res.end('window.count = (window.count || 0) + 1')
    }, 45)
  })
  const reports = await Promise.all([first, second].map(profile => inspect('entry', [], profile)))
  assert.equal(rejected, 0)
  assert.ok(peak > 1 && peak <= 32, 'peak concurrent machine requests: ' + peak)
  assert.equal(served, 256)
  for (const report of reports) {
    assert.equal(report.loadFailure, undefined)
    assert.equal(report.before.text, 'Loaded 128')
  }
})

test('twenty live requests share one browser without leaking contexts or exceeding the machine budget', { timeout: 45000 }, async t => {
  let active = 0, peak = 0
  const { inspect } = await fixture(t, (req, res) => {
    if (req.url.endsWith('.js')) {
      peak = Math.max(peak, ++active)
      res.once('close', () => active--)
      res.setHeader('Content-Type', 'text/javascript')
      return setTimeout(() => res.end('window.count = (window.count || 0) + 1'), 40)
    }
    const modules = Array.from({ length: 12 }, (_, i) => 'import "/' + i + '.js";').join('\n')
    res.setHeader('Content-Type', 'text/html')
    res.end('<body><script type="module">' + modules + 'document.body.textContent = (localStorage.getItem("other") || "fresh") + window.count; localStorage.setItem("other","leak")</script>')
  })
  const calls = Array.from({ length: 20 }, (_, i) => inspect('entry', [], {
    agent: (i + 100).toString(16).padStart(64, '0'), session: first.session,
  }))
  for (const report of await Promise.all(calls)) assert.equal(report.before.text, 'fresh12')
  assert.ok(peak > 1 && peak <= 32, 'peak ' + peak)
  const status = await (await fetch(base + '/capacity')).json()
  assert.equal(status.queued, 0)
  assert.equal(status.relayRequests, 0)
})

test('concurrent saved demos share the machine request budget', async t => {
  let active = 0, peak = 0, rejected = 0
  const { inspect } = await fixture(t, (req, res) => {
    if (!req.url.endsWith('.js')) {
      res.setHeader('Content-Type', 'text/html')
      return res.end('<body>saved' + Array.from({ length: 18 }, (_, i) =>
        '<script defer src="script-' + i + '.js"></script>').join('') + '</body>')
    }
    if (active >= 64) {
      rejected++
      return res.writeHead(502).end()
    }
    peak = Math.max(peak, ++active)
    res.once('close', () => active--)
    res.setHeader('Content-Type', 'text/javascript')
    setTimeout(() => res.end('void 0'), 150)
  })
  const results = await Promise.all(Array.from({ length: 12 }, (_, i) =>
    inspect('entry' + i + '.html', [], { agent: i.toString(16).padStart(64, '0') })))
  assert.equal(rejected, 0)
  assert.ok(peak > 0 && peak <= 32, 'peak requests ' + peak)
  for (const result of results) assert.ok(!result.loadFailure)
})

test('a noisy console cannot hide exceptions, denied requests or a dead control', async t => {
  const { inspect } = await fixture(t, (_, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<body><button id="add" onclick="this.outerHTML='<input autofocus>';document.querySelector('input').focus()">Add</button>
    <button id="dead">Dead</button>
    <button id="noise" onclick="for(let i=0;i<20;i++)console.error('WebGL diagnostic '+i);this.textContent='Opened'">Open</button>
    <button id="fail" onclick="console.error('noise'); throw Error('real failure')">Fail</button>
    <button id="network" onclick="console.error('noise'); fetch('https://external.invalid/')">Connect</button>`)
  })
  const add = await inspect('demo', ['#add'])
  assert.deepEqual(add.changes, [true])
  assert.deepEqual(add.errors, [])
  assert.equal(add.recoveredAutofocus, true)
  const noisy = await inspect('demo', ['#noise', '#dead'])
  assert.deepEqual(noisy.changes, [true, false])
  assert.equal(noisy.consoleError, true)
  assert.equal(noisy.diagnostics.length, 4)
  assert.deepEqual(noisy.errors, [])
  const exception = await inspect('demo', ['#fail'])
  assert.equal(exception.runtimeFailure, true)
  assert.match(exception.errors.join(' '), /real failure/)
  const denied = await inspect('demo', ['#network'])
  assert.equal(denied.runtimeFailure, true)
  assert.match(denied.errors.join(' '), /Blocked request/)
})

test('a canvas action is visible without a text change and ambient animation cannot prove a click', async t => {
  const { inspect } = await fixture(t, (_, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<body><canvas width="160" height="120"></canvas><button>Draw</button><button id="dead">Dead</button>
    <script>
    const c = document.querySelector('canvas').getContext('2d')
    function paint(color) { c.fillStyle=color; c.fillRect(0,0,160,120) }
    paint('red')
    document.querySelector('button').onclick=()=>paint('blue')
    if(location.href.endsWith('moving')) setInterval(()=>paint('hsl('+Math.random()*360+',90%,50%)'),10)
    </script>`)
  })
  const still = await inspect('still', ['button:first-of-type', '#dead'])
  assert.deepEqual(still.changes, [true, false])
  assert.equal(still.before.media.kind, 'canvas')
  const animated = await inspect('moving', ['#dead'])
  assert.equal(animated.before.media.progressing, true)
  assert.deepEqual(animated.changes, [false])
})

test('a playing stream provides progression evidence separately from a pause control', async t => {
  const { inspect } = await fixture(t, (_, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end(`<body data-state-ready="false"><video muted playsinline autoplay width="160" height="100"></video>
    <button id="pause">Pause</button><button id="dead">Dead</button>
    <script>
    const video = document.querySelector('video')
    const canvas = document.createElement('canvas')
    const ctx = canvas.getContext('2d')
    let n = 0
    video.onplaying = () => { document.body.dataset.stateReady = 'true' }
    video.srcObject = canvas.captureStream(20)
    setInterval(() => {
      ctx.fillStyle = 'hsl(' + (n++ * 15) + ',90%,50%)'
      ctx.fillRect(0,0,300,150)
    }, 50)
    document.querySelector('#pause').onclick = () => video.pause()
    </script>`)
  })
  const view = await inspect('video', ['#dead', '#pause'])
  assert.deepEqual(view.errors, [])
  assert.equal(view.before.media.kind, 'video')
  assert.equal(view.before.media.progressing, true)
  assert.equal(view.after.media.playing, false)
  assert.deepEqual(view.changes, [false, true])
})

test('a blocked frame survives a second click that closes it or opens another page', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.setHeader('Content-Security-Policy', "frame-src blob: data:")
    if (req.url.endsWith('/next')) return res.end('<p>Next page</p>')
    res.end(`<button onclick="toggle()">Preview</button><a href="next">Next</a>
      <script>
        function toggle() {
          const frame = document.querySelector('iframe')
          if (frame) return frame.remove()
          const preview = document.createElement('iframe')
          preview.src = 'https://external.invalid/frame?private'
          document.body.append(preview)
        }
      </script>`)
  })
  for (const second of ['button', 'a']) {
    const report = await inspect('demo', ['button', second])
    assert.deepEqual(report.changes, [true, true])
    assert.equal(report.before.frames, undefined)
    assert.equal(report.after.frames, undefined)
    assert.equal(report.after.text, second === 'button' ? report.before.text : 'Next page')
    assert.deepEqual(report.frames.blocked, [1])
    assert.equal(report.runtimeFailure, undefined)
    assert.deepEqual(report.errors, [])
    assert.doesNotMatch(JSON.stringify(report), /external\.invalid|private/)
  }
})

test('managed and saved previews inspect local frames without trusting a rendered toolbar', async t => {
  const requests = []
  const { inspect } = await fixture(t, (req, res) => {
    requests.push(req.url)
    res.setHeader('Content-Type', 'text/html')
    if (req.url.includes('saved')) {
      res.setHeader('Content-Security-Policy', "default-src 'none'; script-src 'self' 'unsafe-inline'; frame-src blob: data:; connect-src 'none'; sandbox allow-scripts allow-forms")
    }
    if (req.url.includes('nested')) {
      return res.end(`<iframe srcdoc="<iframe src='data:text/html,Loaded'></iframe>"></iframe>
        <button onclick="document.querySelector('iframe').srcdoc = ''">Clear</button>`)
    }
    res.end(`<header>Plan toolbar</header><iframe hidden></iframe>
      <iframe id="plan"></iframe><iframe src="data:text/html,%3Cp%3ERequests%3C/p%3E"></iframe>
      <script>
        const plan = document.getElementById('plan')
        if (location.pathname.includes('empty')) console.error('Framing a page violates the following Content Security Policy directive')
        plan.src = ${req.url.includes('blocked') ? "'https://external.invalid/frame?private'" :
          req.url.includes('empty') ? "'data:text/html,%3Cp%3E%3C/p%3E'" :
            "URL.createObjectURL(new Blob(['<h1>Sidebar</h1>'], { type: 'text/html' }))"}
      </script>`)
  })
  for (const [entry, options] of [['managed', first], ['saved', {}]]) {
    const good = await inspect(entry, [], options)
    assert.deepEqual(good.errors, [])
    assert.equal(good.before.frames.visible, 2)
    assert.equal(good.before.frames.populated, 2)
    assert.deepEqual(good.before.frames.samples.sort(), ['Requests', 'Sidebar'])
    const empty = await inspect(entry + '-empty', [], options)
    assert.equal(empty.before.text, 'Plan toolbar')
    assert.equal(empty.before.frames.populated, 1)
    assert.equal(empty.before.frames.blocked, undefined)
    assert.equal(empty.runtimeFailure, true)
    const blocked = await inspect(entry + '-blocked', [], options)
    assert.deepEqual(blocked.before.frames.blocked, [2])
    assert.equal(blocked.runtimeFailure, undefined)
    assert.deepEqual(blocked.errors, [])
    assert.doesNotMatch(JSON.stringify(blocked), /external\.invalid|private/)
  }
  const nested = await inspect('nested', ['button'], first)
  assert.deepEqual(nested.before.frames, { visible: 2, populated: 2, samples: ['Loaded'] })
  assert.equal(nested.completed, 1)
  assert.equal(nested.after.frames.populated, 0)
  assert.equal(nested.runtimeFailure, true)
  assert.equal(requests.length, 7)
})

test('a click that opens a slow page waits for its content and reports a page that never finishes', { timeout: 45000 }, async t => {
  const { inspect } = await fixture(t, async (req, res) => {
    if (req.url.endsWith('/late.js')) {
      await wait(1500)
      res.setHeader('Content-Type', 'text/javascript')
      return res.end(`setTimeout(() => { document.body.innerHTML = '<button onclick="this.textContent=1">Arrived</button>' }, 700)`)
    }
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('/slow')) {
      await wait(1200)
      return res.end('<body><script src="late.js"></script></body>')
    }
    if (req.url.endsWith('/forward')) return res.end('<body><script>location.replace("slow")</script></body>')
    if (req.url.endsWith('/never')) return res.end('<body></body>')
    res.end('<a id="slow" href="slow">Slow</a><a id="forward" href="forward">Forward</a><a id="never" href="never">Never</a><a id="hash" href="#part">Part</a>')
  })
  for (const link of ['#slow', '#forward']) {
    const report = await inspect('start', [link, 'button'])
    assert.equal(report.completed, 2, link)
    assert.deepEqual(report.changes, [true, true])
    assert.equal(report.after.text, '1')
    assert.deepEqual(report.errors, [])
  }
  const single = await inspect('start', ['#slow'])
  assert.equal(single.after.text, 'Arrived')
  const began = Date.now()
  const hash = await inspect('start', ['#hash'])
  assert.equal(hash.completed, 1)
  assert.deepEqual(hash.errors, [])
  assert.ok(Date.now() - began < 4000, 'a link inside the page must not wait for another page')
  const never = await inspect('start', ['#never', 'button'], { style_selector: 'body', style_properties: ['color'] })
  assert.equal(never.completed, 1)
  assert.match(never.errors.join(' '), /page that click 1 opened did not finish loading/)
  assert.match(never.styleError, /did not finish/)
})

test('an opened page counts only when it is visible, in saved and live previews', { timeout: 45000 }, async t => {
  const { inspect } = await fixture(t, async (req, res) => {
    const name = req.url.split('/').pop()
    if (name === 'stuck.js') return
    res.setHeader('Content-Type', 'text/html')
    if (name === 'answer') await wait(2300)
    if (name === 'forward') return res.end('<p>Between</p><script>setTimeout(() => location.replace("answer"), 350)</script>')
    if (name === 'stuck') return res.end('<html><head><script src="stuck.js"></script></head></html>')
    if (name === 'hidden') return res.end('<input type="hidden"><div role="main"></div><script>setTimeout(() => { document.querySelector("div").textContent = "Drawn" }, 1100)</script>')
    if (name === 'answer') return res.end('<p>Answered</p>')
    if (name === 'icon') return res.end('<div role="button" style="width:20px;height:20px;background:red"></div>')
    if (name === 'setup') return res.end(`<p>First</p><script>
      setTimeout(() => { document.body.dataset.stateReady = 'false'; document.body.innerHTML = '' }, 300)
      setTimeout(() => { document.body.innerHTML = '<p>Set up</p>'; document.body.dataset.stateReady = 'true' }, 1500)</script>`)
    res.end(`<a id="answer" href="answer">1</a><a id="hidden" href="hidden">2</a><a id="forward" href="forward">3</a><a id="stuck" href="stuck">4</a><a id="icon" href="icon">5</a><a id="setup" href="setup">6</a>
      <script>if (location.search) for (let n = 0; n < 8; n++) setTimeout(() => { throw new Error('fault ' + n) })</script>`)
  })
  const cases = [{}, { ...first, live: true }]
  for (const { live, ...options } of cases) {
    for (const [link, text] of [['#answer', 'Answered'], ['#hidden', 'Drawn'], ['#forward', 'Answered'], ['#setup', 'Set up'], ['#icon', '']]) {
      const report = await inspect('start', [link], options)
      assert.equal(report.completed, 1, link + ' ' + !!live)
      assert.equal(report.after.text, text)
      assert.deepEqual(report.errors, [])
    }
  }
  const stuck = await inspect('start?faults', ['#stuck'])
  assert.equal(stuck.completed, 1)
  assert.match(stuck.errors.join(' '), /page that click 1 opened did not finish loading/)
  assert.doesNotMatch(stuck.errors.join(' '), /Click 2 failed/)
})

test('the first page may take longer than four seconds, and one that never finishes is reported', { timeout: 45000 }, async t => {
  const { inspect } = await fixture(t, async (req, res) => {
    const name = req.url.split('/').pop()
    if (name === 'missing.js') return res.writeHead(502).end()
    res.setHeader('Content-Type', 'text/html')
    if (name === 'late') return res.end(`<body data-state="open" data-state-how="controls"><p>First</p><script>
      setTimeout(() => { document.body.innerHTML = '<button onclick="this.textContent=1">Ready</button>'; document.body.dataset.stateReady = 'true' }, 6000)</script>`)
    if (name === 'broken') return res.end('<body></body><script src="missing.js"></script>')
    res.end('<body></body>')
  })
  const late = await inspect('late', ['button'])
  assert.equal(late.before.text, 'Ready')
  assert.equal(late.completed, 1)
  assert.equal(late.after.text, '1')
  assert.deepEqual(late.errors, [])
  const never = await inspect('never', ['button'])
  assert.equal(never.completed, 0)
  assert.match(never.errors.join(' '), /requested preview state did not finish loading/)
  const began = Date.now()
  const broken = await inspect('broken')
  assert.equal(broken.loadFailure.type, 'script')
  assert.ok(Date.now() - began < 7000, 'a page whose files failed must not use the whole wait')
})

// Read the size from the frame header of a baseline JPEG.
function jpegSize(data) {
  for (let at = 2; at < data.length; at += 2 + data.readUInt16BE(at + 2)) {
    if (data[at + 1] === 0xc0) return { width: data.readUInt16BE(at + 7), height: data.readUInt16BE(at + 5) }
  }
}

test('a page of many colours returns the same view at the largest scale that fits', { timeout: 45000 }, async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('/quiet')) return res.end('<p>Quiet</p>')
    if (req.url.endsWith('/map')) return res.end(`<style>
      body { margin: 0; display: grid; grid-template-columns: repeat(12, 1fr); gap: 4px; font: 14px sans-serif }
      div { height: 70px; color: white }
    </style><body>${Array.from({ length: 200 }, (_, i) => `<div style="background: linear-gradient(${i * 13}deg, hsl(${i * 37}, 80%, 40%), hsl(${i * 91}, 80%, 30%))">
      Module ${i} connects to ${i * 7 % 200} and holds ${i * 3} files</div>`).join('')}</body>`)
    res.end(`<style>body{margin:0}canvas{display:block}</style><canvas width="1440" height="950"></canvas><script>
      const c = document.querySelector('canvas').getContext('2d')
      const view = c.createImageData(1440, 950)
      let seed = 1
      for (let i = 0; i < view.data.length; i++) {
        seed = Math.imul(seed, 48271) + 11 | 0
        view.data[i] = i % 4 === 3 ? 255 : seed >>> 24
      }
      c.putImageData(view, 0, 0)
    </script>`)
  })
  const scales = {}
  for (const [entry, options] of [['map', {}], ['noise', {}], ['noise', first]]) {
    const report = await inspect(entry, [], { ...options, screenshot: true })
    assert.equal(report.screenshotOmitted, undefined)
    const jpeg = Buffer.from(report.screenshot, 'base64')
    assert.ok(jpeg.length <= 32 * 1024)
    assert.ok(report.screenshotScale > 0 && report.screenshotScale < 1)
    assert.deepEqual(jpegSize(jpeg), {
      width: Math.round(1440 * report.screenshotScale), height: Math.round(950 * report.screenshotScale),
    })
    scales[entry] = report.screenshotScale
  }
  assert.ok(scales.map > scales.noise, JSON.stringify(scales))
  const quiet = await inspect('quiet', [], { screenshot: true })
  assert.equal(quiet.screenshotScale, undefined)
  assert.equal(jpegSize(Buffer.from(quiet.screenshot, 'base64')).width, 1440)
})

test('the main area comes before a long sidebar, and an open dialog before both', { timeout: 45000 }, async t => {
  const { inspect } = await fixture(t, (req, res) => {
    const name = req.url.split('/').pop()
    const links = Array.from({ length: 60 }, (_, i) => `<div><a href="#${i}">Sidebar entry number ${i}</a></div>`).join('')
    const main = name === 'form'
      ? '<main><h1>Form</h1>' + '<input placeholder="Field">'.repeat(30) + '</main>'
      : `<${name === 'role' ? 'div role="main"' : 'main'}><h1>Orders</h1><p>${'Main text. '.repeat(name === 'long' ? 200 : 4)}</p>
        <button id="open" onclick="document.querySelector('dialog').showModal()">Open</button>
        <button id="side" onclick="document.querySelector('nav b').textContent = 'Changed'">Side</button>
        <button id="dead">Dead</button>
        ${name === 'long' ? '<script>let n = 0; JSON.stringify = () => String(n++)</script>' : ''}
        <dialog><p>Delete the order?</p><button>Confirm</button></dialog></${name === 'role' ? 'div' : 'main'}>`
    res.setHeader('Content-Type', 'text/html')
    res.end(`<nav><b>Projects</b><button>New</button>${links}</nav>${name === 'plain' ? '<h1>Orders</h1>' : main}
      <div role="dialog" aria-hidden="true">Closed drawer</div>`)
  })
  for (const name of ['main', 'role']) {
    const { before, after, changes } = await inspect(name, ['#open'])
    assert.match(before.text, /^Orders\s+Main text\./)
    assert.match(before.text, /Main text\.\s+Open Side Dead\s+Projects\s*New\s+Sidebar entry number 0\n/)
    assert.equal(before.text.length, 1250)
    assert.deepEqual(before.controls.slice(0, 5), ['button Open', 'button Side', 'button Dead', 'button New', 'a Sidebar entry number 0'])
    assert.equal(before.controls.length, 24)
    assert.match(after.text, /^Delete the order\?\s+Confirm\s+Orders/)
    assert.equal(after.text.match(/Delete the order/g).length, 1)
    assert.deepEqual(after.controls.slice(0, 2), ['button Confirm', 'button Open'])
    assert.deepEqual(changes, [true])
  }
  // The reported text is full of main text. The change is in the sidebar.
  const long = await inspect('long', ['#side', '#dead'])
  assert.doesNotMatch(long.after.text, /Changed/)
  assert.deepEqual(long.changes, [true, false])
  // Studio asks for a working interaction only if the report names a control.
  const form = await inspect('form')
  assert.match(form.before.text, /^Form/)
  assert.ok(form.before.controls.slice(0, 4).includes('button New'))
  const plain = await inspect('plain')
  assert.match(plain.before.text, /^Projects/)
  assert.equal(plain.before.controls[0], 'button New')
})

test('content that is still loading gets a short time, and a lasting loading state is a normal view', { timeout: 60000 }, async t => {
  const { inspect } = await fixture(t, (req, res) => {
    const name = req.url.split('/').pop()
    res.setHeader('Content-Type', 'text/html; charset=utf-8')
    if (name === 'busy') return res.end(`<main aria-busy="true">Shell</main><script>
      setTimeout(() => { const m = document.querySelector('main'); m.textContent = 'Loaded'; m.removeAttribute('aria-busy') }, 1500)</script>`)
    if (name === 'frame') return res.end(`<h1>Sample</h1><iframe srcdoc="<p>Loading…</p><script>
      setTimeout(() => { document.querySelector('p').textContent = 'Embedded sample' }, 1500)</script>"></iframe>`)
    if (name === 'click') return res.end(`<p hidden>Loading...</p><button>Show</button><div></div><script>
      document.querySelector('button').onclick = () => {
        document.querySelector('div').innerHTML = '<p><span>Loading</span>...</p>'
        setTimeout(() => { document.querySelector('div').textContent = 'Shown' }, 1500)
      }</script>`)
    if (name === 'moved') return res.end('<p>Loading…</p><script>setTimeout(() => location.replace("arrived"), 700)</script>')
    if (name === 'arrived') return res.end('<body><script>setTimeout(() => { document.body.innerHTML = "<p>Arrived</p>" }, 700)</script></body>')
    res.end('<p>Loading…</p><button onclick="this.textContent += 1">Count</button>')
  })
  for (const options of [{}, first]) {
    assert.equal((await inspect('busy', [], options)).before.text, 'Loaded')
    assert.deepEqual((await inspect('frame', [], options)).before.frames.samples, ['Embedded sample'])
    assert.match((await inspect('click', ['button'], options)).after.text, /Shown/)
    const moved = await inspect('moved', [], options)
    assert.equal(moved.before.text, 'Arrived')
    assert.deepEqual(moved.errors, [])
  }
  const began = Date.now()
  const lasting = await inspect('lasting', ['button', 'button', 'button'])
  assert.ok(Date.now() - began < 7000, 'known loading content must not hold every click')
  assert.match(lasting.before.text, /^Loading…/)
  assert.deepEqual(lasting.changes, [true, true, true])
  assert.deepEqual(lasting.errors, [])
  assert.equal(lasting.runtimeFailure, undefined)
})

test('saved reviews trace message reads across startup and clicks, with exact fallback for a second document', async t => {
  const catalog = [
    'const messages={__proto__:null,',
    '"startup":()=>"Ready 📖",',
    '"unused":()=>"Not shown",',
    '"clicked":()=>"Clicked",',
    '};',
    'export default function message(key){const value=messages[key];return typeof value==="function"?value():value}',
    '',
  ].join('\n')
  const { inspect } = await fixture(t, (req, res) => {
    if (req.url.endsWith('.messages.mjs')) {
      res.setHeader('Content-Type', 'text/javascript')
      res.setHeader('Access-Control-Allow-Origin', '*')
      return res.end(catalog)
    }
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('/next')) return res.end('<p>Another page</p>')
    const extra = req.url.endsWith('/second') ? 'await fetch("./copy.messages.mjs");' : ''
    res.end('<button id="open">Open</button><a href="next">Go</a><script type="module">' +
      'import m from "./copy.messages.mjs";const button=document.querySelector("button");' +
      'button.textContent=m("startup"); button.onclick=()=>button.textContent=m("clicked");' + extra + '</script>')
  })
  const trace = {traceMessages: true}
  const first = await inspect('one', [], trace)
  assert.deepEqual(first.errors, [])
  assert.equal(first.messageReads?.bits, 'AQ==')
  const clicked = await inspect('one', ['button'], trace)
  assert.deepEqual(clicked.errors, [])
  assert.equal(clicked.messageReads?.bits, 'BQ==')
  assert.equal(clicked.messageReads.source, first.messageReads.source)
  assert.equal((await inspect('one', ['a'], trace)).messageReads, undefined)
  assert.equal((await inspect('second', [], trace)).messageReads, undefined)
  assert.equal((await inspect('one')).messageReads, undefined)
})

test('review sweep opens each enabled link from the submitted state and reports failures', async t => {
  const visits = new Set()
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    const name = req.url.slice(path.length)
    visits.add(name)
    if (name === 'home') return res.end('<a href="one">One</a><a href="two">Two</a><a href="disabled" aria-disabled="true">Disabled</a>')
    if (name === 'broken') return res.end('<a href="one" onclick="return false">Dead</a><a href="blank">Empty</a><a href="throws">Crash</a>')
    if (name === 'blank') return res.end('<body></body>')
    if (name === 'throws') return res.end('<p>Problem</p><script>throw Error("broken destination")</script>')
    res.end('<p>' + name + '</p>')
  })
  const options = { screenshot: true, auditLinks: true }
  const ok = await inspect('home', [], options)
  assert.deepEqual(ok.audit, { total: 2, checked: 2, changed: true })
  assert.ok(ok.screenshot)
  assert.ok(visits.has('one') && visits.has('two') && !visits.has('disabled'))
  assert.deepEqual(ok.errors, [])
  const broken = await inspect('broken', [], options)
  assert.equal(broken.audit.total, 3)
  assert.ok(broken.audit.checked < 3)
  assert.match(broken.errors.join(' '), /Link 1/)
  assert.ok(visits.has('blank') && visits.has('throws'))
  assert.equal(broken.runtimeFailure, undefined)
  assert.match(broken.errors.join(' '), /broken destination/)
})

test('review sweep checks embedded links and rejects missing fragments and incorrect states', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    const name = req.url.slice(path.length)
    if (name === 'embedded') return res.end('<p>Parent</p><iframe src="child"></iframe>')
    if (name === 'child') return res.end('<a href="other">Open</a>')
    if (name === 'fragment') return res.end('<a href="#missing">Missing</a>')
    if (name === 'outside') return res.end('<a href="/wrong">Lost frame</a>')
    if (name === 'wrong') return res.end('<a href="other" onclick="location.href=\'child\';return false">Wrong</a>')
    res.end('<h1>Details</h1>')
  })
  const options = { screenshot: true, auditLinks: true }
  const embedded = await inspect('embedded', [], options)
  assert.deepEqual(embedded.audit, { total: 1, checked: 1, changed: true })
  for (const name of ['fragment', 'wrong', 'outside']) {
    const result = await inspect(name, [], options)
    assert.equal(result.audit.checked, 0, name)
    assert.match(result.errors.join(' '), /Link 1/)
  }
})

test('review classifies navigation separately from buttons and unavailable links', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    const name = req.url.slice(path.length)
    if (name !== 'home') return res.end('<p>Destination</p>')
    res.end(`<a href="home">Logo</a>
      <a href="https://example.com">External</a>
      <a href="mailto:help@example.com">Contact</a>
      <a href="help" target="_blank">Help</a>
      <a href="javascript:document.body.textContent='Done';void 0">Done</a>
      <a href="hidden" style="position:absolute;left:-9999px">Skip</a>
      <a href="covered" style="position:absolute;left:200px;top:150px">Behind</a>
      <div style="position:absolute;left:200px;top:150px;width:180px;height:60px;background:white"></div>
      <button>Save</button>
      <span aria-busy="true">Loading…</span>
      <script>setTimeout(()=>document.querySelector('span').outerHTML='<a href="late">Loaded</a>',450)</script>`)
  })
  const report = await inspect('home', [], { screenshot: true, auditLinks: true })
  assert.ok(report.screenshot)
  assert.deepEqual(report.errors, [])
  assert.equal(report.runtimeFailure, undefined)
  assert.equal(report.audit.external, 3)
  assert.equal(report.audit.covered, 2)
  assert.equal(report.audit.checked, 3)
  assert.ok(report.audit.controls.includes('Save'))
  const clicked = await inspect('home', ['a[href=late]'])
  assert.equal(clicked.linkOnly, true)
})

test('review reports broken destinations separately and continues with the submitted picture', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('missing')) return res.writeHead(404).end('<h1>Missing</h1>')
    if (req.url.endsWith('destination')) return res.end('<p>Destination</p>')
    res.end('<a href="missing">Missing page</a><a href="destination">Works</a>')
  })
  const report = await inspect('home', [], { screenshot: true, auditLinks: true })
  assert.ok(report.screenshot)
  assert.equal(report.loadFailure, undefined)
  assert.equal(report.runtimeFailure, undefined)
  assert.match(report.errors.join(' '), /Missing page.*missing.*404/)
  assert.equal(report.audit.checked, 1)
})

test('review returns readable vertical slices and can resume a large navigation menu', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('menu')) return res.end('<p>Menu</p>' + '<a href="https://example.com">External</a>'.repeat(33))
    res.end('<div style="height:1200px">Top</div><h1>Bottom</h1>')
  })
  const options = { screenshot: true, auditLinks: true }
  const top = await inspect('long', [], options)
  assert.ok(top.picture.scale >= 0.5 && top.picture.next > 0)
  const end = await inspect('long', [], { ...options, auditScroll: top.picture.next })
  assert.equal(end.picture.next, undefined)
  assert.notEqual(top.screenshot, end.screenshot)
  const menu = await inspect('menu', [], options)
  assert.equal(menu.audit.next, 32)
  const last = await inspect('menu', [], { ...options, auditOffset: menu.audit.next, auditManifest: menu.audit.manifest })
  assert.equal(last.audit.external, 1)
  assert.deepEqual(last.errors, [])
  const changed = await inspect('menu', [], { ...options, auditOffset: menu.audit.next, auditManifest: 'changed' })
  assert.match(changed.errors.join(' '), /links changed/)
})

test('review retains console diagnostics on reopens and on followed links without turning them into exceptions', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('bad')) return res.end('<a href="http://">Malformed</a>')
    if (req.url.endsWith('home')) return res.end('<a href="one">One</a><a href="two">Two</a><script>console.error("source warning")</script>')
    res.end('<p>Reached</p><script>console.error("destination warning")</script>')
  })
  const options = { screenshot: true, auditLinks: true }
  const result = await inspect('home', [], options)
  assert.equal(result.audit.checked, 2)
  assert.deepEqual(result.errors, [])
  assert.ok(result.consoleError)
  assert.match(result.diagnostics.join(' '), /destination warning/)
  const bad = await inspect('bad', [], options)
  assert.ok(bad.screenshot)
  assert.match(bad.errors.join(' '), /invalid address/)
})

test('only a source control can prove an interaction, including a button presented as a link', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('one')) return res.end('<button onclick="this.textContent=1">Finish</button>')
    res.end('<a href="one">Next</a><a role="button" href="#" onclick="this.textContent=1;return false">Save</a><a href="#"><button onclick="this.textContent=1">Another</button></a>')
  })
  assert.equal((await inspect('home', ['a[href=one]', 'button'])).linkOnly, true)
  assert.equal((await inspect('home', ['[role=button]'])).linkOnly, undefined)
  assert.equal((await inspect('home', ['button'])).linkOnly, undefined)
})

test('review pictures include inner scrolling panels', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    res.end('<div style="height:280px;overflow:auto"><div style="height:480px">First</div>Last</div>')
  })
  const options = { screenshot: true, auditLinks: true }
  const top = await inspect('menu', [], options)
  assert.equal(top.picture.nextPane, 1)
  const pane = await inspect('menu', [], { ...options, auditPane: 1, auditLayout: top.picture.layout })
  assert.ok(pane.picture.next > 0)
  const end = await inspect('menu', [], { ...options, auditPane: 1, auditLayout: top.picture.layout, auditScroll: pane.picture.next })
  assert.equal(end.picture.next, undefined)
  assert.notEqual(end.screenshot, pane.screenshot)
  assert.deepEqual(end.errors, [])
})

test('review accepts forwarding destinations, wrapped links and top navigation after a scroll', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('forward')) return res.end('<script>location.replace("reached")</script>Opening')
    if (req.url.endsWith('reached')) return res.end('Reached')
    res.end('<div style="position:fixed;top:0;left:0;width:100%;height:90px;z-index:10">Header</div><div style="padding-top:120px;width:70px"><a href="forward">A long wrapped link</a></div><div style="height:1000px"></div><a href="#">Back to top</a>')
  })
  const options = { screenshot: true, auditLinks: true }
  const first = await inspect('home', [], options)
  const last = await inspect('home', [], { ...options, auditScroll:first.picture.next, auditLayout:first.picture.layout })
  assert.deepEqual(last.errors, [])
  assert.equal(last.audit.checked, 2)
})

test('review leaves pending background work behind and checks local downloads without saving files', async t => {
  const { inspect } = await fixture(t, (req, res) => {
    if (req.url.endsWith('slow')) return
    if (req.url.endsWith('asset')) return res.writeHead(200, { 'Content-Type': 'application/octet-stream' }).end('example')
    res.setHeader('Content-Type', 'text/html')
    if (req.url.endsWith('home')) return res.end('<a href="one">Next</a><a href="asset" download>Save file</a><script>fetch("slow",{mode:"no-cors"})</script>')
    res.end('Next page')
  })
  const report = await inspect('home', [], { screenshot: true, auditLinks: true })
  assert.deepEqual(report.errors, [])
  assert.equal(report.audit.checked, 2)
  assert.equal(report.audit.downloads, 1)
})
