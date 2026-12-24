// A watch starts with a complete collection. Quit takes just that snapshot, even
// after closing the last window. The caller supplies the signed-in session.
import { randomUUID } from 'node:crypto';
import { lstat, readFile, readdir } from 'node:fs/promises';
import { join } from 'node:path';
import { setTimeout as sleep } from 'node:timers/promises';

const uuid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/;
const runners = '/lgtm.v1.RunnerService/WatchRunners';
const agents = '/lgtm.v1.AgentService/WatchAgents';
const terminals = '/lgtm.v1.TerminalService/WatchTerminals';
const repositories = '/lgtm.v1.ProjectService/WatchRepositories';
const tests = '/lgtm.v1.TestService/WatchTestRuns';
const hasRunner = role => ['single', 'both', 'client'].includes(role);
const liveAgent = agent => ['AGENT_STATE_STARTING', 'AGENT_STATE_WORKING', 'AGENT_STATE_IDLE'].includes(agent.state);
const livePart = part => ['TEST_PART_STATE_PREPARING', 'TEST_PART_STATE_RUNNING'].includes(part.state);

/** Read the first uncompressed Connect message. A stream can split even the five-byte header. */
export async function watch(fetch, path, body = {}, signal = AbortSignal.timeout(2000)) {
  const json = Buffer.from(JSON.stringify(body));
  const header = Buffer.alloc(5);
  header.writeUInt32BE(json.length, 1);
  const response = await fetch(path, {
    method: 'POST', signal, redirect: 'error',
    headers: { 'content-type': 'application/connect+json', 'connect-protocol-version': '1' },
    body: Buffer.concat([header, json]),
  });
  const reader = response.body?.getReader();
  try {
    if (!response.ok || !reader) throw new Error('Studio could not read the server status.');
    let chunk = Buffer.alloc(0);
    async function read(size) {
      const bytes = Buffer.alloc(size);
      for (let offset = 0; offset < size;) {
        if (!chunk.length) {
          const { done, value } = await reader.read();
          if (done) throw new Error('The status stream ended early.');
          chunk = value;
        }
        const n = Math.min(size - offset, chunk.length);
        bytes.set(chunk.subarray(0, n), offset);
        chunk = chunk.subarray(n);
        offset += n;
      }
      return bytes;
    }
    const prefix = await read(5);
    const size = prefix.readUInt32BE(1);
    if (prefix[0] !== 0 || !size || size > 8 * 1024 * 1024) throw new Error('The status snapshot is unavailable.');
    const bytes = await read(size);
    let message;
    try { message = JSON.parse(bytes.toString('utf8')); }
    catch { throw new Error('The status snapshot is unreadable.'); }
    if (!message?.all || typeof message.all !== 'object' || Array.isArray(message.all)) {
      throw new Error('The server did not send a status snapshot.');
    }
    return message;
  } finally {
    if (reader) void reader.cancel().catch(() => {});
  }
}

async function readRecord(path, limit = 64 * 1024) {
  const info = await lstat(path);
  if (!info.isFile() || info.size > limit) throw new Error('Unexpected runner record.');
  return JSON.parse(await readFile(path, 'utf8'));
}

async function machineId(dir, workerId) {
  // The Windows worker keeps its identity inside Linux. Its verified status
  // supplied the public machine identifier before the runner took its lock.
  if (workerId !== undefined) {
    if (uuid.test(workerId)) return workerId;
    throw new Error('Studio could not identify the Linux worker.');
  }
  try {
    const { machineId } = await readRecord(join(dir, 'identity.json'), 4096);
    if (typeof machineId === 'string' && uuid.test(machineId)) return machineId;
  } catch { /* Do not expose enrollment details in an error. */ }
  throw new Error('Studio could not identify this runner.');
}

// Keep the number of simultaneous watches small even for large workspaces.
async function each(items, signal, visit) {
  let next = 0;
  const workers = Array.from({ length: Math.min(4, items.length) }, async () => {
    while (next < items.length) {
      signal.throwIfAborted();
      await visit(items[next++]);
    }
  });
  await Promise.all(workers);
}

async function snapshot(fetch, signal, stopping = false) {
  let incomplete = false;
  async function list(path, field, body) {
    try {
      const { all } = await watch(fetch, path, body, signal);
      const items = all[field] ?? [];
      if (Array.isArray(items) && items.every(item => typeof item?.id === 'string' && item.id)) return items;
    } catch { /* Keep the other collections if one service cannot answer. */ }
    incomplete = true;
    return null;
  }
  const runs = [];
  const readTests = async () => {
    const repos = await list(repositories, 'repositories');
    await each(repos ?? [], signal, async repo => {
      const latest = await list(tests, 'runs', { repositoryId: repo.id });
      for (const run of latest ?? []) {
        if (run.state !== 'TEST_RUN_STATE_RUNNING') continue;
        const valid = Array.isArray(run.legs ?? []) && (run.legs ?? []).every(leg =>
          leg && Array.isArray(leg.parts ?? []) && (leg.parts ?? []).every(part => part && typeof part === 'object'));
        if (valid) runs.push({ ...run, repo });
        else incomplete = true;
      }
    }).catch(() => { incomplete = true; });
  };
  const [machines, sessions, shells] = await Promise.all([
    stopping ? null : list(runners, 'runners'), list(agents, 'agents'),
    stopping ? null : list(terminals, 'terminals'), readTests(),
  ]);
  return { machines, agents: sessions, sessions: sessions?.filter(liveAgent), shells, runs, incomplete };
}

// Test list jobs do not expose their machine on the website. Runner recovery
// records can also outlive a crash, so describe them separately as unconfirmed.
async function localRecords(dir, known) {
  const records = [];
  async function scan(folder, match, visit) {
    try {
      const path = join(dir, folder);
      for (const file of await readdir(path, { withFileTypes: true })) {
        if (!file.isFile() || !match.test(file.name)) continue;
        try { await visit(join(path, file.name), file.name); }
        catch { /* A job can finish and remove its record while we read the directory. */ }
      }
    } catch { /* The directory may not exist yet. */ }
  }
  await scan('tests/jobs', uuid, async (path, id) => {
    if (!known.has(id) && (await lstat(path)).size === 0) records.push('Test job ' + id.slice(-8));
  });
  await scan('action-runs', /\.json$/, async (path, name) => {
    const id = name.slice(0, -5);
    if (uuid.test(id) && !(await readRecord(path)).ended) records.push('Action ' + id.slice(-8));
  });
  await scan('runner', /^[0-9a-f]{64}\.json$/, async path => {
    const { phase, group_gone, agent_id } = await readRecord(path);
    if (uuid.test(agent_id) && !known.has(agent_id) && !group_gone && ['pending_launch', 'guarded', 'kept'].includes(phase)) {
      records.push('Agent ' + agent_id.slice(-8));
    }
  });
  try {
    const previews = await readRecord(join(dir, 'previews.json'));
    for (const preview of previews) if (uuid.test(preview.id)) records.push('Preview ' + preview.id.slice(-8));
  } catch { /* The runner removes this file when the last preview stops. */ }
  return records;
}

function label(item) {
  const name = typeof item.name === 'string' ? item.name : '';
  return name.replace(/[\p{Cc}\p{Cf}\s]+/gu, ' ').trim().slice(0, 48) || item.id.slice(-8);
}

function summary(items) {
  return items.slice(0, 4).join(', ') + (items.length > 4 ? ` and ${items.length - 4} more` : '');
}

/** Describe the effects of Quit without changing any work. */
export async function describeWork({ role, fetch, runnerDir, workerId }) {
  if (role === 'viewer') return 'The server and its runners will keep running.';
  const client = hasRunner(role);
  const server = role !== 'client';
  const [id, status] = await Promise.all([
    client && machineId(runnerDir, workerId).catch(() => null),
    snapshot(fetch, AbortSignal.timeout(2000)),
  ]);
  const { machines, sessions, shells, runs, incomplete } = status;
  const lines = [];
  if (server) {
    if (machines) {
      const others = machines.filter(m => m.id !== id && m.state !== 'RUNNER_STATE_WAITING_FOR_APPROVAL');
      const online = others.filter(m => m.state === 'RUNNER_STATE_ONLINE' || m.state === 'RUNNER_STATE_JOINING');
      const offline = others.filter(m => m.state === 'RUNNER_STATE_OFFLINE');
      if (online.length) lines.push(`The following machines will lose their connection to this server.\n${summary(online.map(label))}`);
      if (offline.length) lines.push(`These offline machines also depend on this server.\n${summary(offline.map(label))}`);
    } else {
      lines.push('Other machines may depend on this server and lose their connection.');
    }
  }

  const local = [], coordinated = [], known = new Set();
  function add(machine, description) {
    if (id && machine === id) local.push(description);
    else if (server) coordinated.push(description);
  }
  for (const agent of sessions ?? []) {
    if (agent.runnerId === id) known.add(agent.id);
    const state = agent.state === 'AGENT_STATE_IDLE' ? ' (idle)' : '';
    add(agent.runnerId, 'Agent ' + label(agent) + state);
  }
  for (const run of runs) {
    const parts = (run.legs ?? []).flatMap(leg => leg.parts ?? []).filter(livePart);
    const here = parts.filter(part => part.runnerId === id);
    for (const part of here) known.add(part.id);
    const description = 'Tests in ' + label(run.repo);
    if (here.length) local.push(description);
    if (server && (!here.length || parts.length > here.length)) coordinated.push(description);
  }
  for (const shell of shells ?? []) {
    if (!shell.agentId && shell.state === 'TERMINAL_STATE_OPEN') add(shell.runnerId, 'Terminal ' + label(shell));
  }
  if (local.length) lines.push('Work on this computer\n' + summary(local));
  if (coordinated.length) lines.push('Work that depends on this server\n' + summary(coordinated));
  if (client && !workerId) {
    const pending = await localRecords(runnerDir, known);
    if (pending.length) lines.push('Local work that may still be running\n' + summary(pending));
  }
  if (incomplete || (client && !id)) lines.push('Studio could not check all running work. Other work may be interrupted.');
  else if (client && !machines.some(m => m.id === id && m.state === 'RUNNER_STATE_ONLINE')) {
    lines.push('The local runner is offline. Its reported work may have changed.');
  }
  if (!lines.length) lines.push('Studio found no active agents, test jobs or terminals.');
  return lines.join('\n\n');
}

const busyAgent = agent => ['AGENT_STATE_STARTING', 'AGENT_STATE_WORKING'].includes(agent.state) && !agent.stopping;
const savedHandoff = agent => agent?.handoff?.state === 'HANDOFF_STATE_SAVED';

/**
 * Asks every agent that works on this computer for a handoff, and returns once each has saved one
 * in its last turn and no test of this computer runs. An agent that wakes meanwhile is asked too.
 * `waiting` receives the names of what still runs. A turn that ends without a saved handoff leaves
 * it unconfirmed, however the turn ended, and then this throws after the other work has ended.
 */
export async function finishLocalWork({ role, fetch, runnerDir, workerId }, { signal, waiting = (_items) => {}, every = 2000 }) {
  if (!hasRunner(role)) return;
  const id = await machineId(runnerDir, workerId);
  // The thread revision of each idle agent at the first look, the agents that have worked since,
  // and the request that each of them received.
  let first;
  const worked = new Map(), asked = new Map();
  // Returns true when nothing works, no test runs and no agent was asked at this look.
  const look = async () => {
    const { agents, runs, incomplete } = await snapshot(fetch, AbortSignal.any([signal, AbortSignal.timeout(10000)]), true);
    signal.throwIfAborted();
    if (incomplete) throw new Error('Studio could not check all running work.');
    const here = new Map(agents.filter(agent => agent.runnerId === id).map(agent => [agent.id, agent]));
    first ??= new Map([...here].map(([key, agent]) => [key, agent.threadRevision]));
    for (const [key, agent] of here) {
      // A turn can begin and end between two looks, for example while the agent is signed out.
      if (busyAgent(agent) || worked.has(key) || (liveAgent(agent) && agent.threadRevision !== first.get(key))) worked.set(key, agent);
    }
    const requests = [...worked.values()].filter(agent => here.has(agent.id) && liveAgent(agent) && !agent.stopping
      && (agent.handoff?.requestId !== asked.get(agent.id) || !agent.handoff || agent.handoff.state === 'HANDOFF_STATE_OUTDATED'));
    let sent = 0;
    await each(requests, signal, async agent => {
      // An agent that still starts, or has no such tool, refuses. The next look asks again.
      try {
        const { requestId } = await call(fetch, signal, '/lgtm.v1.AgentService/RequestHandoff', { agentId: agent.id });
        asked.set(agent.id, requestId);
        sent++;
      } catch { signal.throwIfAborted(); }
    });
    const busy = [], lost = [];
    for (const [key, agent] of worked) {
      const now = here.get(key);
      if (now && busyAgent(now)) busy.push('Agent ' + label(agent));
      else if (!savedHandoff(now)) lost.push('Agent ' + label(agent) + ' (no confirmed handoff)');
    }
    const tests = runs.filter(run => run.legs?.some(leg => leg.parts?.some(part => livePart(part) && part.runnerId === id)));
    waiting([...busy, ...tests.map(run => 'Tests in ' + label(run.repo)), ...lost]);
    return { quiet: !busy.length && !tests.length && !sent, lost };
  };
  // One quiet look is not enough: a handoff can wake a lead right after its author ends the turn.
  for (let quiet = 0; ;) {
    const { quiet: now, lost } = await look();
    quiet = now ? quiet + 1 : 0;
    if (quiet === 2) {
      if (lost.length) throw new Error('Studio could not confirm every handoff.');
      return;
    }
    await sleep(every, undefined, { signal });
  }
}

// StopTestRun cancels the whole run. A waiting or listing leg can involve a
// machine that has no visible part yet. Leave those jobs and shared runs to
// the runner's shutdown so no other machine receives a stop request.
function localRun(run, id) {
  return run.legs?.some(leg => leg.parts?.some(livePart))
    && run.legs.every(leg => leg.state === 'TEST_LEG_STATE_RUNNING'
      && leg.parts?.length && leg.parts.every(part => part.runnerId === id));
}

async function call(fetch, signal, path, body) {
  const response = await fetch(path, {
    method: 'POST', signal, redirect: 'error',
    headers: { 'content-type': 'application/json', 'connect-protocol-version': '1', 'lgtm-request-key': randomUUID() },
    body: JSON.stringify(body),
  });
  if (!response.ok) {
    await response.body?.cancel();
    throw new Error('Studio could not reach this work.');
  }
  return response.json();
}

/** Only call after Quit is confirmed, while the runner can still report its final status. */
export async function stopLocalWork({ role, fetch, runnerDir, workerId }) {
  if (!hasRunner(role)) return;
  const id = await machineId(runnerDir, workerId);
  const signal = AbortSignal.timeout(6000);
  const { sessions, runs, incomplete } = await snapshot(fetch, AbortSignal.timeout(2000), true);
  const localAgents = (sessions ?? []).filter(agent => agent.runnerId === id);
  const localRuns = runs.filter(run => localRun(run, id));
  const requests = [
    ...localAgents.filter(agent => !agent.stopping).map(agent => ['/lgtm.v1.AgentService/StopAgent', { agentId: agent.id }]),
    ...localRuns.map(run => ['/lgtm.v1.TestService/StopTestRun', { runId: run.id }]),
  ];
  await each(requests, signal, async ([path, body]) => {
    // A turn can end between the snapshot and this request. Verify the result
    // below, even if the server already considers that agent stopped.
    try { await call(fetch, signal, path, body); } catch { /* Check the next snapshot. */ }
  });
  const pending = new Set(localAgents.map(agent => agent.id));
  const repos = new Set(localRuns.map(run => run.repo.id));
  let delay = 150;
  while (pending.size || repos.size) {
    await sleep(delay, undefined, { signal });
    delay = Math.min(1000, delay * 2);
    if (pending.size) {
      const { all } = await watch(fetch, agents, {}, signal);
      for (const agent of all.agents ?? []) {
        if (agent.runnerId === id && ['AGENT_STATE_STOPPED', 'AGENT_STATE_FAILED'].includes(agent.state)) pending.delete(agent.id);
      }
    }
    await each([...repos], signal, async repositoryId => {
      const { all } = await watch(fetch, tests, { repositoryId }, signal);
      const requested = localRuns.filter(run => run.repo.id === repositoryId);
      if (requested.every(run => all.runs?.some(item => item.id === run.id && item.finishedAt))) repos.delete(repositoryId);
    });
  }
  if (incomplete) throw new Error('Studio could not verify that all local work stopped.');
}
