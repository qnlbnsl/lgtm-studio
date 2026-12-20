// Only the browser service reads its own control group. The host can be
// much larger than the container. Never size from host RAM alone.
import { readFileSync } from 'node:fs'
import { freemem } from 'node:os'

const MiB = 1024 ** 2
function counter(name) {
  try {
    const n = Number(readFileSync('/sys/fs/cgroup/' + name, 'utf8'))
    if (Number.isSafeInteger(n) && n >= 0) return n
  } catch {}
}

function availableMemory() {
  try {
    const available = /^MemAvailable:\s+(\d+) kB/m.exec(readFileSync('/proc/meminfo', 'utf8'))
    if (available) return Number(available[1]) * 1024
  } catch {}
  return freemem()
}

export function resources() {
  return {
    memory: counter('memory.current'), limit: counter('memory.max'),
    tasks: counter('pids.current'), taskLimit: counter('pids.max'),
    available: availableMemory(),
  }
}

// A renderer can share pages with Chromium and launch multiple processes.
// Measure a whole burst, including the cost of launching a cold browser.
// Use its busiest sample to estimate the cost of a concurrent inspection.
export class Budget {
  bytes = 192 * MiB
  tasks = 32
  samples = 0

  begin(now) {
    this.base = now
    this.peak = 0
    this.threads = 0
    this.width = 0
  }

  sample(now, width) {
    if (!this.base) return
    this.width = Math.max(this.width, width)
    this.peak = Math.max(this.peak, now.memory - this.base.memory || 0)
    this.threads = Math.max(this.threads, now.tasks - this.base.tasks || 0)
  }

  finish() {
    if (this.width && this.peak > 0) {
      // Increase quickly after a heavy batch, decrease slowly after light ones.
      const learn = (old, used, floor) => {
        const perCheck = Math.max(floor, used / this.width)
        return Math.ceil(old + (perCheck - old) * (perCheck > old ? 0.75 : 0.2))
      }
      this.bytes = learn(this.bytes, this.peak, 64 * MiB)
      if (this.threads) this.tasks = learn(this.tasks, this.threads, 16)
      this.samples++
    }
    this.base = undefined
  }

  slots(now, active) {
    const { memory, limit, tasks, taskLimit, available } = now
    // Newly admitted checks reserve memory before the next host sample.
    // Only credit growth observed inside this browser's control group.
    const observed = Math.max(0, memory - this.base?.memory || 0)
    const outstanding = Math.max(0, active * this.bytes - observed)
    const hostSlots = Number.isFinite(available)
      ? active + Math.floor((available - 256 * MiB - outstanding) / this.bytes)
      : Infinity
    if (![memory, limit, tasks, taskLimit].every(Number.isFinite)) {
      // Without hard limits avoid scaling out. Still honor known pressure.
      if (available < 256 * MiB || tasks + 32 > taskLimit || memory + 128 * MiB > limit) return 0
      return Math.max(0, Math.min(2, hostSlots))
    }
    // Charge outstanding reservations even while a tab is still opening.
    const fit = (used, max, initial, unit, reserve) => Math.min(
      Math.floor((max - reserve - initial) / unit),
      active + Math.floor((max - reserve - used) / unit))
    // A past outlier must not permanently lock out the next small check.
    // Permit a single probe only when the browser has ample room again.
    const probe = !active && memory < limit / 2 && tasks < taskLimit / 2 &&
      available > 768 * MiB && limit - memory > 512 * MiB && taskLimit - tasks > 96
    return Math.max(probe ? 1 : 0, Math.min(12,
      fit(memory, limit, this.base?.memory ?? memory, this.bytes, Math.max(limit * 0.15, 192 * MiB)),
      fit(tasks, taskLimit, this.base?.tasks ?? tasks, this.tasks, 48),
      hostSlots))
  }
}

// Prefer the least represented caller, in arrival order for ties.
// Live calls from the same agent must never race on a reused tab.
export function nextJob(waiting, active, liveLimit) {
  const counts = new Map()
  let live = 0
  for (const job of active.values()) {
    counts.set(job.owner, (counts.get(job.owner) ?? 0) + 1)
    if (job.live) live++
  }
  let best = -1, score = Infinity
  for (const [i, job] of waiting.entries()) {
    if (active.has(job.id) || (job.live && live >= liveLimit)) continue
    const n = counts.get(job.owner) ?? 0
    if (n < score) { best = i; score = n }
  }
  return best
}
