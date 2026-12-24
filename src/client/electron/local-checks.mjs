// Only a single-computer desktop runs these checks. Use its management
// session so reopening a hidden window never signs the user back in.
import { randomUUID } from 'node:crypto';
import { watch } from './work.mjs';
import { getGitStatus, recheckLocalAccounts, watchRepositories } from './calls.mjs';

async function call(request, path, body, signal, key) {
  const response = await request(path, {
    method: 'POST', redirect: 'error', signal,
    headers: { 'content-type': 'application/json', 'connect-protocol-version': '1',
      ...(key && { 'Lgtm-Request-Key': key }) },
    body: JSON.stringify(body),
  });
  // Status and provider responses may contain private data. Only count results.
  await response.body?.cancel();
  return response.ok;
}

export async function checkLocalGit({ request, id, signal, enabled, report }) {
  const { all } = await watch(request, watchRepositories, {},
    AbortSignal.any([signal, AbortSignal.timeout(10000)]));
  const folders = new Set();
  for (const repo of all.repositories ?? []) {
    for (const folder of repo.folders ?? []) {
      if (folder.runnerId === id && folder.id) folders.add(folder.id);
    }
  }
  let failed = 0;
  // A single Git process at a time leaves room for interactive work.
  for (const folderId of folders) {
    if (signal.aborted || !enabled()) return;
    try {
      const check = AbortSignal.any([signal, AbortSignal.timeout(15000)]);
      if (!await call(request, getGitStatus, { checkout: { folderId } }, check)) failed++;
    } catch {
      if (signal.aborted) return;
      failed++;
    }
  }
  report('local_git_checked', folders.size);
  if (failed) report('local_git_check_failed', failed, 'warn');
}

// No interval performs network I/O. Poll only Electron's connectivity flag.
// Run offline Git checks immediately and defer provider checks until online.
export function startLocalChecks({ request, id, signal, enabled, online, power, diagnostic,
  tickMs = 5000, settleMs = 2000, retryMs = 5000 }) {
  if (!id || signal.aborted) return;
  const report = (msg, count, level = 'info') => diagnostic?.('desktop', JSON.stringify({ msg, count, level }), 'stdout');
  let connected = online(), git, timer, outstanding, pending = false;
  const active = () => !signal.aborted && enabled();

  function schedule(delay = settleMs, key = randomUUID(), attempt = 0) {
    clearTimeout(timer);
    if (!active() || !connected) return;
    timer = setTimeout(async () => {
      if (!active() || !online()) { connected = false; return; }
      if (outstanding) { pending = true; return; }
      outstanding = true;
      let success = false;
      try {
        success = await call(request, recheckLocalAccounts, { id },
          AbortSignal.any([signal, AbortSignal.timeout(10000)]), key);
      } catch { /* Lost replies retry with the same request key. */ }
      outstanding = false;
      if (!active()) return;
      if (success) report('local_account_checks_requested');
      else if (attempt >= 2) report('local_account_checks_unavailable', undefined, 'warn');
      if (pending) { pending = false; schedule(); }
      else if (!success && attempt < 2) schedule(retryMs * (attempt + 1), key, attempt + 1);
    }, delay);
    timer.unref();
  }

  function refresh() {
    if (!active()) return;
    connected = online();
    git ??= checkLocalGit({ request, id, signal, enabled, report })
      .catch(() => { if (active()) report('local_git_snapshot_failed', undefined, 'warn'); })
      .finally(() => { git = undefined; });
    if (!connected) report('local_account_checks_offline');
    schedule();
  }

  const poll = setInterval(() => {
    const previous = connected;
    connected = online();
    if (!previous && connected) refresh();
    if (!connected) clearTimeout(timer);
  }, tickMs);
  poll.unref();
  power.on('resume', refresh);
  signal.addEventListener('abort', () => {
    power.off('resume', refresh);
    clearInterval(poll);
    clearTimeout(timer);
  }, { once: true });
  refresh();
}
