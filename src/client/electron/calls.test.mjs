import assert from 'node:assert/strict';
import { readdir, readFile } from 'node:fs/promises';
import test from 'node:test';
import * as calls from './calls.mjs';
import * as agents from '../../contracts/gen/lgtm/v1/agents_pb.js';
import * as forwards from '../../contracts/gen/lgtm/v1/browser_forward_pb.js';
import * as git from '../../contracts/gen/lgtm/v1/checkouts_pb.js';
import * as projects from '../../contracts/gen/lgtm/v1/projects_pb.js';
import * as runners from '../../contracts/gen/lgtm/v1/runners_pb.js';
import * as sessions from '../../contracts/gen/lgtm/v1/session_pb.js';
import * as terminals from '../../contracts/gen/lgtm/v1/terminals_pb.js';
import * as tests from '../../contracts/gen/lgtm/v1/tests_pb.js';

const parts = [agents, forwards, git, projects, runners, sessions, terminals, tests].flatMap(Object.values);
const services = new Map(parts.filter(part => part?.kind === 'service').map(part => [part.typeName, part]));
const enumNames = new Set(parts.filter(part => part?.kind === 'enum').flatMap(part => part.values.map(value => value.name)));

// The JSON fields that the desktop sends with each call, and the fields that it reads from the reply.
const fields = {
  getServer: [[], ['product', 'contract', 'signedIn', 'services']],
  signIn: [['password'], ['result']],
  signOut: [[], []],
  watchRunners: [[], ['all.runners.id', 'all.runners.name', 'all.runners.state']],
  approveRunner: [['id', 'name', 'runsAgents', 'runsTests'], []],
  recheckLocalAccounts: [['id'], []],
  watchAgents: [[], ['id', 'name', 'state', 'runnerId', 'stopping', 'threadRevision', 'handoff.state', 'handoff.requestId'].map(name => 'all.agents.' + name)],
  requestHandoff: [['agentId'], ['requestId']],
  stopAgent: [['agentId'], []],
  watchTerminals: [[], ['id', 'name', 'state', 'runnerId', 'agentId'].map(name => 'all.terminals.' + name)],
  watchRepositories: [[], ['id', 'name', 'folders.id', 'folders.runnerId'].map(name => 'all.repositories.' + name)],
  watchTestRuns: [['repositoryId'], ['id', 'state', 'finishedAt', 'legs.state', 'legs.parts.id', 'legs.parts.state', 'legs.parts.runnerId'].map(name => 'all.runs.' + name)],
  stopTestRun: [['runId'], []],
  getGitStatus: [['checkout.folderId'], []],
  readBrowserPage: [['agentId', 'url', 'grant', 'target'], ['status', 'grant', 'contentType', 'location', 'body']],
};

function hasField(message, path) {
  for (const name of path.split('.')) {
    const field = message?.fields.find(one => one.jsonName === name);
    if (!field) return false;
    message = field.message;
  }
  return true;
}

test('every call of the desktop is a call of the generated contract, with the fields that it uses', () => {
  const { projectService, voiceCall, ...rpcs } = calls;
  assert.ok(services.has(projectService));
  assert.equal(voiceCall, '/lgtm.v1.Voice/Call');
  assert.deepEqual(Object.keys(rpcs).sort(), Object.keys(fields).sort());
  for (const [name, path] of Object.entries(rpcs)) {
    const [, service, method] = path.split('/');
    const rpc = services.get(service)?.methods.find(one => one.name === method);
    assert.ok(rpc, path + ' is not a call of the contract.');
    assert.equal(rpc.methodKind, name.startsWith('watch') ? 'server_streaming' : 'unary', path);
    for (const [index, message] of [rpc.input, rpc.output].entries()) {
      for (const field of fields[name][index]) assert.ok(hasField(message, field), `${message.typeName} has no field ${field}.`);
    }
  }
});

test('the desktop names each call in one place, and every state that it names is a state of the contract', async () => {
  const here = new URL('.', import.meta.url);
  for (const file of await readdir(here)) {
    if (!/\.(mjs|cjs)$/.test(file) || file.endsWith('.test.mjs')) continue;
    const source = await readFile(new URL(file, here), 'utf8');
    if (file !== 'calls.mjs') assert.doesNotMatch(source, /lgtm\.v1\.\w+/, file + ' names a call itself.');
    for (const [name] of source.matchAll(/\b(?!LGTM_)(?:\w+_STATE|SIGN_IN_RESULT)_[A-Z_]+\b/g)) assert.ok(enumNames.has(name), `${file} names ${name}.`);
  }
});
