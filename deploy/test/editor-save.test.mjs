import assert from 'node:assert/strict'
import { test } from 'node:test'

import { frameDesignFile } from '../editor/lgtm-design-file.ts'

const origin = 'https://127.0.0.1:8790'
const file = new URL('/files/design.fig?lgtm_frame=frame-key', origin)
const tag = (digit) => '"' + digit.repeat(64) + '"'
const read = new Response(null, { headers: { ETag: tag('a'), 'Lgtm-Design-File': '1' } })

test('a save retries the same bytes and key, then uses the acknowledged tag for later edits', async (t) => {
  const calls = []
  const answers = [
    new Response(null, { status: 502 }),
    new Response(null, { status: 204, headers: { ETag: tag('b') } }),
    new Response(null, { status: 204, headers: { ETag: tag('c') } }),
    new Response(null, { status: 412 }),
  ]
  t.mock.method(globalThis, 'fetch', async (url, request) => {
    calls.push({ url: String(url), ...request })
    return answers.shift()
  })
  const binding = frameDesignFile(file, read, origin)
  assert.ok(binding)
  const build = (byte) => () => Uint8Array.of(byte)
  await assert.rejects(binding.save(1, build(1)), /could not be saved/)
  assert.equal(await binding.save(2, build(2)), true)
  await assert.rejects(binding.save(3, build(3)), /file changed since you opened it/i)
  assert.deepEqual(calls.map(({ body }) => [...body]), [[1], [1], [2], [3]])
  assert.deepEqual(calls.map(({ headers }) => headers['If-Match']), [tag('a'), tag('a'), tag('b'), tag('c')])
  assert.ok(calls[0].headers['Lgtm-Request-Key'])
  assert.equal(calls[0].headers['Lgtm-Request-Key'], calls[1].headers['Lgtm-Request-Key'])
  assert.notEqual(calls[1].headers['Lgtm-Request-Key'], calls[2].headers['Lgtm-Request-Key'])
  for (const { url, method, credentials, redirect } of calls) {
    assert.equal(url, file.href)
    assert.deepEqual({ method, credentials, redirect }, { method: 'PUT', credentials: 'omit', redirect: 'error' })
  }
})

test('an unrelated remote document receives no checkout binding', () => {
  assert.equal(frameDesignFile(file, read, 'https://localhost:8790'), null)
  assert.equal(frameDesignFile(new URL('/files/design.fig', origin), read, origin), null)
  assert.equal(frameDesignFile(file, new Response(null, { headers: { ETag: tag('a') } }), origin), null)
})

test('a Pencil import reports the missing output format without sending a write', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 500 }))
  const binding = frameDesignFile(new URL(file.href.replace('.fig', '.pen')), read, origin)
  assert.ok(binding)
  await assert.rejects(binding.save(1, () => Uint8Array.of(1)), /cannot save .pen files/)
  assert.equal(fetch.mock.callCount(), 0)
})
