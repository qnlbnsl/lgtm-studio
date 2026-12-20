import assert from 'node:assert/strict'
import test from 'node:test'
import { Budget, nextJob } from './scheduling.mjs'

const MiB = 2 ** 20
const idle = { memory: 200 * MiB, limit: 4096 * MiB, tasks: 60, taskLimit: 512, available: 8192 * MiB }

test('admission learns from the burst and backs off for memory or thread pressure', () => {
  const budget = new Budget()
  assert.equal(budget.slots({}, 0), 2)
  assert.equal(budget.slots(idle, 0), 12)
  budget.begin(idle)
  budget.sample({ ...idle, memory: 3000 * MiB, tasks: 320 }, 5)
  budget.finish()
  assert.equal(budget.samples, 1)
  assert.ok(budget.slots(idle, 0) < 8)
  assert.equal(budget.slots({ ...idle, tasks: 490 }, 0), 0)
  assert.equal(budget.slots({ ...idle, memory: 3900 * MiB }, 0), 0)
  assert.equal(budget.slots({ ...idle, available: 120 * MiB }, 0), 0)
  assert.ok(budget.slots(idle, 0) > 0)
})

test('the queue rotates between callers and respects live capacity and tab ownership', () => {
  const live = { id: 'a', owner: 'a', live: true }
  const active = new Map([['a', live]])
  const saved = { id: Symbol(), owner: 'a' }
  const other = { id: 'b', owner: 'b', live: true }
  assert.equal(nextJob([live, saved, other], active, 4), 2)
  assert.equal(nextJob([live, saved, other], active, 1), 1)
  assert.equal(nextJob([live], active, 4), -1)
})

test('a past spike cannot wedge a healthy idle browser', () => {
  const budget = new Budget()
  budget.bytes = idle.limit
  assert.equal(budget.slots(idle, 0), 1)
  assert.equal(budget.slots({ ...idle, tasks: 490 }, 0), 0)
})

test('a burst reserves host memory before a renderer appears in the counters', () => {
  const budget = new Budget()
  for (const machine of [idle, {}]) {
    const now = { ...machine, available: 500 * MiB }
    budget.begin(now)
    let active = 0
    for (let i = 0; i < 12; i++) {
      if (active < budget.slots(now, active)) active++
    }
    assert.equal(active, 1)
    assert.equal(budget.slots({ ...now, available: 300 * MiB }, 0), 0)
    assert.ok(budget.slots({ ...now, available: 900 * MiB }, active) >= 2)
  }
})
