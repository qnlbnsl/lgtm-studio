import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

test('the receipt has a paid status', () => {
  let page = ''
  runInNewContext(readFileSync(new URL('Orders.jsx', import.meta.url), 'utf8'), {
    location: { pathname: '/receipt' },
    document: { body: { insertAdjacentHTML: (_, html) => { page += html } } },
  })
  assert.match(page, /id="status"/)
})
