import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { finishFirst } from './stopping.mjs';
import { describeWork, finishLocalWork, stopLocalWork, watch } from './work.mjs';

const local = '00000000-0000-7000-8000-000000000001';
const other = '00000000-0000-7000-8000-000000000002';
const job = '00000000-0000-7000-8000-000000000003';

async function enrolled(t) {
  const dir = await mkdtemp(join(tmpdir(), 'studio quit '));
  t.after(() => rm(dir, { recursive: true, force: true }));
  await writeFile(join(dir, 'identity.json'), JSON.stringify({ version: 1, machineId: local }));
  return dir;
}

function frame(data) {
  const body = Buffer.from(JSON.stringify(data));
  const header = Buffer.alloc(5);
  header.writeUInt32BE(body.length, 1);
  return Buffer.concat([header, body]);
}

test('a watch reads one fragmented Connect snapshot and cancels the stream', async () => {
  let cancelled = false;
  const reply = { all:{runners: [{ id: local, name: 'Office' }] } };
  const bytes = Buffer.concat([frame(reply), frame({ saved: {} })]);
  const fetch = async (path, options) => {
    assert.equal(path, '/lgtm.v1.RunnerService/WatchRunners');
    assert.deepEqual(options.body, frame({}));
    assert.equal(options.headers['content-type'], 'application/connect+json');
    assert.equal(options.headers['connect-protocol-version'], '1');
    assert.equal(options.method, 'POST');
    assert.equal(options.redirect, 'error');
    return new Response(new ReadableStream({
      start(controller) {
        controller.enqueue(bytes.subarray(0, 2));
        controller.enqueue(bytes.subarray(2, 8));
        controller.enqueue(bytes.subarray(8));
      },
      cancel() { cancelled = true; },
    }));
  };
  assert.deepEqual(await watch(fetch, '/lgtm.v1.RunnerService/WatchRunners'), reply);
  assert.ok(cancelled);
});

test('invalid, truncated, oversized and error envelopes are never treated as empty snapshots', async () => {
  for (const bytes of [
    frame({ saved: {} }), frame({ all: {} }).subarray(0, 8), Buffer.from([0, 255, 255, 255, 255]),
    Buffer.from([2, 0, 0, 0, 2, 123, 125]), Buffer.from([1, 0, 0, 0, 2, 123, 125]),
  ]) {
    await assert.rejects(watch(async () => new Response(bytes), '/watch'));
  }
  await assert.rejects(watch(async () => new Response('private', { status: 401 }), '/watch'), /server status/);
});

function run(id, ...machines) {
  const parts = machines.map(runnerId => ({ runnerId, id: job, state: 'TEST_PART_STATE_RUNNING' }));
  return { id, state: 'TEST_RUN_STATE_RUNNING', legs: [{ state: 'TEST_LEG_STATE_RUNNING', parts }] };
}

function fixture() {
  const replies = {
    'RunnerService/WatchRunners': { runners: [
      { id: local, name: 'Laptop', state: 'RUNNER_STATE_ONLINE' },
      { id: other, name: 'Builder', state: 'RUNNER_STATE_ONLINE' },
      { id: 'asleep', name: 'Lab', state: 'RUNNER_STATE_OFFLINE' },
      { id: 'pending', name: 'Waiting', state: 'RUNNER_STATE_WAITING_FOR_APPROVAL' },
    ] },
    'AgentService/WatchAgents': { agents: [
      { id: 'writer', runnerId: local, name: 'Writer', state: 'AGENT_STATE_WORKING' },
      { id: 'assistant', runnerId: local, name: 'Assistant', state: 'AGENT_STATE_IDLE' },
      { id: 'reader', runnerId: other, name: 'Reader', state: 'AGENT_STATE_STARTING' },
      { id: 'finished', runnerId: local, name: 'Finished', state: 'AGENT_STATE_STOPPED' },
    ] },
    'TerminalService/WatchTerminals': { terminals: [
      { id: 'one', runnerId: local, name: 'Shell', state: 'TERMINAL_STATE_OPEN' },
      { id: 'two', runnerId: other, name: 'Remote', state: 'TERMINAL_STATE_OPEN' },
    ] },
    'ProjectService/WatchRepositories': { repositories: [{ id: 'repo', name: 'Library' }] },
    'TestService/WatchTestRuns': { runs: [run('only', local)] },
  };
  const writes = [], reads = [];
  async function fetch(path, options) {
    const method = path.replace(/^\/lgtm\.v1\./, '');
    if (method.includes('/Watch')) {
      reads.push(method);
      if (method === 'TestService/WatchTestRuns') assert.deepEqual(options.body, frame({ repositoryId: 'repo' }));
      if (!replies[method]) throw new Error('private fixture error');
      return new Response(frame({ all: replies[method] }));
    }
    const body = JSON.parse(options.body);
    writes.push({ method, body, key: options.headers['lgtm-request-key'] });
    if (body.agentId) replies['AgentService/WatchAgents'].agents.find(a => a.id === body.agentId).state = 'AGENT_STATE_STOPPED';
    if (body.runId) replies['TestService/WatchTestRuns'].runs.find(r => r.id === body.runId).finishedAt = '2026-12-12T12:00:00Z';
    return new Response('{}');
  }
  return { fetch, replies, reads, writes };
}

test('a local host checks actual dependants, including in the single profile, without changing work', async t => {
  const runnerDir = await enrolled(t);
  for (const role of ['single', 'both']) {
    const { fetch, writes } = fixture();
    const detail = await describeWork({ role, fetch, runnerDir });
    assert.match(detail, /lose their connection.*\nBuilder/);
    assert.match(detail, /offline machines.*\nLab/);
    assert.match(detail, /Work on this computer\nAgent Writer, Agent Assistant \(idle\), Tests in Library, Terminal Shell/);
    assert.match(detail, /depends on this server\nAgent Reader, Terminal Remote/);
    assert.doesNotMatch(detail, /Laptop|Waiting|Finished/);
    assert.deepEqual(writes, []);
  }
});

test('a runner sees its own work and a server-only host treats every runner as dependent', async t => {
  const runnerDir = await enrolled(t);
  const { fetch, writes } = fixture();
  const client = await describeWork({ role: 'client', fetch, runnerDir });
  assert.match(client, /Writer.*Tests in Library/);
  assert.doesNotMatch(client, /Reader|Remote|Builder|Lab|lose their connection/);
  const server = await describeWork({ role: 'server', fetch, runnerDir });
  assert.match(server, /Laptop, Builder/);
  assert.doesNotMatch(server, /Work on this computer/);
  await stopLocalWork({ role: 'server', fetch, runnerDir });
  assert.deepEqual(writes, []);
  const viewer = fixture();
  await describeWork({ role: 'viewer', fetch: viewer.fetch });
  await stopLocalWork({ role: 'viewer', fetch: viewer.fetch });
  assert.deepEqual(viewer.reads, []);
  assert.deepEqual(viewer.writes, []);
});

test('an unavailable server leaves an explicit warning and local records without private details', async t => {
  const runnerDir = await enrolled(t);
  await mkdir(join(runnerDir, 'tests/jobs'), { recursive: true });
  await writeFile(join(runnerDir, 'tests/jobs', job), '');
  await writeFile(join(runnerDir, 'tests/jobs', other), 'kept');
  await mkdir(join(runnerDir, 'runner'));
  await writeFile(join(runnerDir, 'runner', 'a'.repeat(64) + '.json'),
    JSON.stringify({ phase: 'kept', agent_id: local, keeper_secret: 'private' }));
  await mkdir(join(runnerDir, 'action-runs'));
  await writeFile(join(runnerDir, 'action-runs', local + '.json'), JSON.stringify({ run_id: local }));
  await writeFile(join(runnerDir, 'action-runs', other + '.json'), JSON.stringify({ run_id: other, ended: 'private' }));
  await writeFile(join(runnerDir, 'previews.json'), JSON.stringify([{ id: local }]));
  const fetch = async () => { throw new Error('private'); };
  const detail = await describeWork({ role: 'both', fetch, runnerDir });
  assert.match(detail, /machines may depend/);
  assert.match(detail, /Test job 00000003, Action 00000001, Agent 00000001, Preview 00000001/);
  assert.match(detail, /could not check/);
  assert.doesNotMatch(detail, /private|00000002/);
  await assert.rejects(stopLocalWork({ role: 'client', fetch, runnerDir }), /could not verify/);
});

test('confirmed Quit stops local live agents and local tests, waits for status, and leaves shared runs alone', async t => {
  const runnerDir = await enrolled(t);
  const { fetch, replies, writes, reads } = fixture();
  const listing = run('listing', local);
  listing.legs.push({ state: 'TEST_LEG_STATE_LISTING' });
  replies['TestService/WatchTestRuns'].runs.push(run('mixed', local, other), run('away', other), listing);
  await stopLocalWork({ role: 'client', fetch, runnerDir });
  assert.deepEqual(writes.map(w => [w.method, w.body]), [
    ['AgentService/StopAgent', { agentId: 'writer' }],
    ['AgentService/StopAgent', { agentId: 'assistant' }],
    ['TestService/StopTestRun', { runId: 'only' }],
  ]);
  assert.ok(writes.every(w => w.key));
  assert.equal(new Set(writes.map(w => w.key)).size, writes.length);
  for (const method of ['AgentService/WatchAgents', 'TestService/WatchTestRuns']) {
    assert.equal(reads.filter(read => read === method).length, 2);
  }
});

test('a missing identity never causes Quit to stop unrelated work', async t => {
  const runnerDir = await enrolled(t);
  await writeFile(join(runnerDir, 'identity.json'), 'private');
  const { fetch, writes } = fixture();
  const detail = await describeWork({ role: 'client', fetch, runnerDir });
  assert.doesNotMatch(detail, /private|Writer|Reader/);
  assert.match(detail, /could not check/);
  await assert.rejects(stopLocalWork({ role: 'both', runnerDir, fetch }), /could not identify/);
  assert.deepEqual(writes, []);
});

test('a pending stop is verified from the final report even if the first response still shows work', async t => {
  const runnerDir = await enrolled(t);
  const fixtureServer = fixture();
  const agent = fixtureServer.replies['AgentService/WatchAgents'].agents[0];
  agent.stopping = true;
  fixtureServer.replies['AgentService/WatchAgents'].agents = [agent];
  fixtureServer.replies['ProjectService/WatchRepositories'] = {};
  let snapshots = 0;
  const fetch = (path, options) => {
    if (path.endsWith('/WatchAgents') && ++snapshots === 3) agent.state = 'AGENT_STATE_STOPPED';
    return fixtureServer.fetch(path, options);
  };
  await stopLocalWork({ role: 'both', fetch, runnerDir });
  assert.equal(snapshots, 3);
  assert.deepEqual(fixtureServer.writes, []);
});

test('a damaged test collection preserves agent warnings and cannot authorize a test stop', async t => {
  const runnerDir = await enrolled(t);
  const { replies, fetch, writes } = fixture();
  const damaged = run('broken', local);
  damaged.legs.push(null);
  replies['TestService/WatchTestRuns'].runs = [damaged];
  replies['AgentService/WatchAgents'].agents[0].name = 'Writer\n\u202eon laptop';
  const detail = await describeWork({ role: 'client', runnerDir, fetch });
  assert.match(detail, /Writer on laptop/);
  assert.match(detail, /could not check/);
  await assert.rejects(stopLocalWork({ role: 'single', runnerDir, fetch }), /could not verify/);
  assert.equal(writes.length, 2);
  assert.ok(writes.every(write => write.method === 'AgentService/StopAgent'));
});

test('the Windows worker uses its verified guest identity without a second client on the host', async () => {
  const { fetch, writes } = fixture();
  const work = { role: 'both', fetch, workerId: local };
  const detail = await describeWork(work);
  assert.match(detail, /Work on this computer\nAgent Writer/);
  assert.match(detail, /lose their connection.*\nBuilder/);
  await stopLocalWork(work);
  assert.deepEqual(writes.map(row => row.body), [{agentId: 'writer'}, {agentId: 'assistant'}, {runId: 'only'}]);
});

/**
 * A server that keeps handoffs like the real one: a request opens one, and `save` binds it to the
 * agent's last turn. `step(looks, agents)` runs before each look at the agents.
 */
function handoffs(step, refuses = () => false) {
  const f = fixture(), list = f.replies['AgentService/WatchAgents'], asks = [];
  let looks = 0;
  for (const agent of list.agents) agent.threadRevision = '1';
  const by = id => list.agents.find(agent => agent.id === id);
  const turn = (id, state = 'WORKING') => {
    const agent = by(id);
    agent.threadRevision = String(+agent.threadRevision + 1);
    agent.state = 'AGENT_STATE_' + state;
    if (state === 'WORKING' && agent.handoff) agent.handoff.state = 'HANDOFF_STATE_OUTDATED';
  };
  const save = (id, state = 'IDLE') => { by(id).handoff.state = 'HANDOFF_STATE_SAVED'; turn(id, state); };
  const fetch = async (path, options) => {
    if (path.endsWith('/RequestHandoff')) {
      const { agentId } = JSON.parse(options.body);
      assert.ok(options.headers['lgtm-request-key']);
      if (refuses(agentId, looks)) return new Response('{}', { status: 400 });
      asks.push(agentId);
      if (by(agentId).state === 'AGENT_STATE_IDLE') turn(agentId);
      by(agentId).handoff = { requestId: 'ask-' + asks.length, state: 'HANDOFF_STATE_REQUESTED' };
      return Response.json({ requestId: 'ask-' + asks.length });
    }
    if (path.endsWith('/WatchAgents')) step(++looks, { list, by, turn, save, endTests: () => { f.replies['TestService/WatchTestRuns'].runs = []; } });
    return f.fetch(path, options);
  };
  return { ...f, fetch, asks, looks: () => looks };
}
const finishing = (t, server, options) => enrolled(t).then(runnerDir =>
  finishLocalWork({ role: 'client', fetch: server.fetch, runnerDir }, { signal: AbortSignal.timeout(5000), every: 1, ...options }));

test('a clean exit asks each working agent, also one that wakes later, and waits for two quiet looks', async t => {
  const names = [];
  // The handoff of the writer wakes the assistant for one turn.
  const server = handoffs((look, { turn, save, endTests }) => {
    if (look === 3) { save('writer'); endTests(); }
    if (look === 4) turn('assistant');
    if (look === 5) save('assistant');
  });
  await finishing(t, server, { waiting: next => names.push(next) });
  assert.deepEqual(server.asks, ['writer', 'assistant']);
  assert.deepEqual(server.writes, []);
  assert.deepEqual(names, [['Agent Writer', 'Tests in Library'], ['Agent Writer', 'Tests in Library'], [], ['Agent Assistant'], [], []]);
});

test('a saved handoff does not cover a later turn', async t => {
  const server = handoffs((look, { turn, save, endTests }) => {
    if (look === 2) { save('writer'); endTests(); }
    // The later turn begins and ends between two looks.
    if (look === 3) { turn('writer'); turn('writer', 'IDLE'); }
    if (look === 5) save('writer');
  });
  await finishing(t, server);
  assert.deepEqual(server.asks, ['writer', 'writer']);
});

test('an agent whose whole turn falls between two looks is asked for its handoff', async t => {
  const server = handoffs((look, { turn, save, endTests }) => {
    if (look === 2) { save('writer'); endTests(); turn('assistant'); turn('assistant', 'IDLE'); }
    if (look === 4) save('assistant');
  });
  await finishing(t, server);
  assert.deepEqual(server.asks, ['writer', 'assistant']);
});

test('an agent that cannot take the request yet is asked again', async t => {
  const server = handoffs((look, { save, endTests }) => { if (look === 4) { save('writer'); endTests(); } }, (_agent, look) => look < 3);
  await finishing(t, server);
  assert.deepEqual(server.asks, ['writer']);
});

test('an agent that leaves after it saved its handoff has confirmed it', async t => {
  const server = handoffs((look, { save, endTests }) => { if (look === 2) { endTests(); save('writer', 'STOPPED'); } });
  await finishing(t, server);
});

test('a clean exit never reports work as finished when the server does not answer', async t => {
  const runnerDir = await enrolled(t);
  const { fetch, replies, writes } = fixture();
  replies['AgentService/WatchAgents'] = undefined;
  await assert.rejects(finishLocalWork({ role: 'client', fetch, runnerDir }, { signal: AbortSignal.timeout(5000), every: 1 }));
  assert.deepEqual(writes, []);
});

// Each change happens after the server accepted the request for a handoff.
for (const [situation, change] of Object.entries({
  fails: ({ turn }) => turn('writer', 'FAILED'),
  'is stopped': ({ turn }) => turn('writer', 'STOPPED'),
  disappears: ({ list, by }) => { list.agents = list.agents.filter(one => one !== by('writer')); },
  'has no usage left': ({ turn, by }) => { turn('writer', 'IDLE'); by('writer').hasUsageHeldMessages = true; },
  // A cancelled or refused turn and an expired sign-in look the same: idle, without a saved handoff.
  'ends its turn': ({ turn }) => turn('writer', 'IDLE'),
})) {
  test(`a clean exit asks again when an agent ${situation} before its handoff`, { timeout: 4000 }, async t => {
    const boxes = [];
    const server = handoffs((look, tools) => {
      if (look === 1) tools.turn('assistant');
      if (look === 2) change(tools);
      // The other work still gets its time.
      if (look === 4) { tools.save('assistant'); tools.endTests(); }
    });
    const dialog = { async showMessageBox({ signal, type, detail }) {
      if (type === 'warning') boxes.push(detail);
      if (signal && !signal.aborted) await new Promise(resolve => signal.addEventListener('abort', resolve, { once: true }));
      return { response: 0 };
    } };
    const stop = await finishFirst({ dialog, title: 'Studio', finish: options => finishing(t, server, options) });
    assert.deepEqual({ stop, boxes }, { stop: false, boxes: ['Agent Writer (no confirmed handoff)'] });
    assert.ok(server.looks() >= 5);
  });
}
