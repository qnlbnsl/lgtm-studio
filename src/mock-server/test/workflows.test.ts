import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clone, create, fromJson, type JsonValue } from '@bufbuild/protobuf';
import { Code, ConnectError, createClient, createRouterTransport } from '@connectrpc/connect';
import { SessionService } from '@lgtm/api/session';
import { ProjectService } from '@lgtm/api/projects';
import { AgentRole } from '@lgtm/api/agents';
import { PhaseScope, WorkflowBlockSchema, WorkflowPhaseSchema, WorkflowSchema, type Workflow } from '@lgtm/api/work';
import { WorkflowScope, WorkflowService } from '@lgtm/api/workflows';
import shippedFile from '../../server/internal/workflow/build-loop.json' with { type: 'json' };
import { createEngine } from '../src/engine.ts';

const service = { scope: WorkflowScope.SERVICE };
const billing = { scope: WorkflowScope.REPOSITORY, repositoryId: 'billing-api' };
const shipped = () => fromJson(WorkflowSchema, shippedFile as JsonValue);
const client = (options = {}) => createClient(WorkflowService, createRouterTransport(createEngine({ inPage: true, signedIn: true, pace: 0, ...options }).routes));
const refuses = (code: Code) => (error: unknown) => error instanceof ConnectError && error.code === code;

test('lists sample names and counts, reads kept versions, and isolates returned drafts', async () => {
  const api = client();
  const list = await api.listWorkflows({});
  assert.deepEqual(list.entries.map((e) => [e.name, e.projects]), [['Build loop', 0], ['Build loop (Acme)', 4], ['', 0], ['Payments loop', 1]]);
  const latest = await api.getWorkflowDefinition(service);
  assert.equal(latest.version, 4);
  assert.deepEqual(latest.versions.map((v) => v.version), [4, 3, 2, 1]);
  assert.equal((await api.getWorkflowDefinition({ ...service, version: 1 })).workflow!.settings!.planReview, true);
  latest.workflow!.name = 'Unsaved';
  assert.equal((await api.getWorkflowDefinition(service)).workflow!.name, 'Build loop (Acme)');
  const payments = await api.getWorkflowDefinition(billing);
  assert.equal(payments.workflow!.phases.find((p) => p.id === 'security')!.blocks.length, 2);
  assert.equal((await api.validateWorkflow({ workflow: payments.workflow })).problems.length, 1);
  assert.equal((await api.validateWorkflow({ workflow: (await api.getWorkflowDefinition({ ...billing, version: 1 })).workflow })).problems.length, 0);
  await assert.rejects(api.getWorkflowDefinition({ scope: WorkflowScope.REPOSITORY, repositoryId: 'atlas-docs' }), refuses(Code.FailedPrecondition));
});

test('saves the next version, rejects conflicts and invalid drafts, and retains twenty versions', async () => {
  const api = client();
  const workflow = shipped();
  assert.equal((await api.saveWorkflow({ ...service, baseVersion: 4, workflow })).version, 5);
  await assert.rejects(api.saveWorkflow({ ...service, baseVersion: 4, workflow }), refuses(Code.Aborted));
  await assert.rejects(api.saveWorkflow({ scope: WorkflowScope.SHIPPED, workflow }), refuses(Code.InvalidArgument));
  await assert.rejects(api.saveWorkflow({ ...service, baseVersion: 5, workflow: { ...workflow, name: '' } }), refuses(Code.InvalidArgument));
  await assert.rejects(api.saveWorkflow({ ...service, baseVersion: 5 }), refuses(Code.InvalidArgument));
  for (let baseVersion = 5; baseVersion < 25; baseVersion++) await api.saveWorkflow({ ...service, baseVersion, workflow });
  const latest = await api.getWorkflowDefinition(service);
  assert.equal(latest.version, 25);
  assert.equal(latest.versions.length, 20);
  await assert.rejects(api.getWorkflowDefinition({ ...service, version: 5 }), refuses(Code.NotFound));
  assert.equal((await api.getWorkflowDefinition({ ...service, version: 6 })).version, 6);
});

test('delete recomputes precedence and removes versions, including broken files', async () => {
  const api = client();
  await api.deleteWorkflow(billing);
  await api.deleteWorkflow({ scope: WorkflowScope.REPOSITORY, repositoryId: 'atlas-docs' });
  assert.deepEqual((await api.listWorkflows({})).entries.map((e) => e.projects), [0, 5]);
  await assert.rejects(api.getWorkflowDefinition(billing), refuses(Code.NotFound));
  await api.deleteWorkflow(billing);
  await api.deleteWorkflow(service);
  assert.deepEqual((await api.listWorkflows({})).entries.map((e) => e.projects), [5]);
  await assert.rejects(api.deleteWorkflow({ scope: WorkflowScope.SHIPPED }), refuses(Code.InvalidArgument));
});

test('folder changes select separate service histories and reject stale folder writes', async () => {
  const api = client();
  const { folder } = await api.listWorkflows({});
  await assert.rejects(api.setWorkflowFolder({ folder: '/sample/new', baseFolder: 'old' }), refuses(Code.Aborted));
  await assert.rejects(api.setWorkflowFolder({ folder: 'relative', baseFolder: folder }), refuses(Code.InvalidArgument));
  assert.equal((await api.setWorkflowFolder({ folder: '/sample/new', baseFolder: folder })).folder, '/sample/new');
  await assert.rejects(api.getWorkflowDefinition(service), refuses(Code.NotFound));
  await assert.rejects(api.saveWorkflow({ ...service, folder, workflow: shipped() }), refuses(Code.Aborted));
  await assert.rejects(api.deleteWorkflow({ ...service, folder }), refuses(Code.Aborted));
  assert.equal((await api.saveWorkflow({ ...service, folder: '/sample/new', workflow: shipped() })).version, 1);
  await api.setWorkflowFolder({ folder, baseFolder: '/sample/new' });
  assert.equal((await api.getWorkflowDefinition(service)).version, 4);
});

test('a new repository override wins precedence and is isolated from another engine', async () => {
  const api = client();
  const other = client();
  const place = { scope: WorkflowScope.REPOSITORY, repositoryId: 'lgtm' };
  assert.equal((await api.saveWorkflow({ ...place, workflow: shipped() })).version, 1);
  assert.deepEqual((await api.listWorkflows({})).entries.map((e) => e.projects), [0, 1, 0, 1, 3]);
  assert.equal((await other.listWorkflows({})).entries.length, 4);
  await assert.rejects(api.getWorkflowDefinition({ scope: WorkflowScope.SERVICE, repositoryId: 'lgtm' }), refuses(Code.InvalidArgument));
  await assert.rejects(api.getWorkflowDefinition({ scope: WorkflowScope.REPOSITORY, repositoryId: 'missing' }), refuses(Code.NotFound));
});

const cases: [string, (w: Workflow) => void, string][] = [
  ['unknown phase', (w) => { w.moves[0]!.toPhaseId = 'missing'; }, 'Move 1 names a phase that the workflow does not have.'],
  ['unknown block', (w) => { w.moves[0]!.fromBlockId = 'missing'; }, 'Move 1 names a block that its phase does not have.'],
  ['duplicate phase', (w) => { w.phases.push(clone(WorkflowPhaseSchema, w.phases[0]!)); }, 'Phase 10 repeats the identifier "define".'],
  ['duplicate block', (w) => { const b = create(WorkflowBlockSchema, { id: 'same', name: 'Same', role: AgentRole.BUILDER }); w.phases[0]!.blocks = [b, clone(WorkflowBlockSchema, b)]; }, 'Block 2 of the phase "define" repeats the identifier "same".'],
  ['gate scope', (w) => { const m = w.moves.find((m) => w.phases.find((p) => p.id === m.fromPhaseId)!.scope === PhaseScope.SPRINT)!; m.gate = 'end_result_agreed'; }, 'names a gate of the project on a move of a sprint.'],
  ['no first phase', (w) => { w.phases.forEach((p) => { if (p.scope === PhaseScope.SPRINT) p.first = false; }); }, 'The phases of a sprint must have exactly one first phase.'],
  ['two first phases', (w) => { w.phases.find((p) => p.id === 'build')!.first = true; }, 'The phases of a sprint must have exactly one first phase.'],
  ['combined instruction bytes', (w) => { w.phases[0]!.steps = 'é'.repeat(12 * 1024); w.phases[0]!.blocks = [create(WorkflowBlockSchema, { id: 'extra', name: 'Extra', role: AgentRole.BUILDER, steps: 'x' })]; }, 'The steps of the phase "define" and its blocks are longer than 24576 bytes together.'],
  ['invalid identifier', (w) => { w.phases[0]!.id = 'Bad ID'; }, 'Phase 1 has an identifier that is not valid.'],
  ['invalid block identifier', (w) => { w.phases[0]!.blocks = [create(WorkflowBlockSchema, { id: 'Bad ID' })]; }, 'Block 1 of the phase "define" has an identifier that is not valid.'],
  ['instruction limit', (w) => { w.phases[0]!.steps = 'x'.repeat(24577); }, 'The steps of the phase "define" are longer than 24576 bytes or not valid text.'],
  ['file limit', (w) => { w.phases.forEach((p) => { p.steps = 'x'.repeat(24000); }); }, 'The workflow file is larger than 196608 bytes.'],
  ['block limit', (w) => { w.phases[0]!.blocks = Array.from({ length: 33 }, (_, i) => create(WorkflowBlockSchema, { id: `b-${i}`, name: 'Block', role: AgentRole.BUILDER })); }, 'The phase "define" has more than 32 blocks.'],
];
for (const [name, edit, reason] of cases) test(`validation reports ${name} and prevents saving it`, async () => {
  const api = client();
  const workflow = shipped();
  edit(workflow);
  assert.ok((await api.validateWorkflow({ workflow })).problems.some((p) => p.reason.includes(reason)));
  await assert.rejects(api.saveWorkflow({ ...service, baseVersion: 4, workflow }), refuses(Code.InvalidArgument));
});

test('every engine mode advertises workflows and requires a session for each call', async () => {
  for (const options of [{}, { repositoryMode: true }, { interactive: true }]) {
    const transport = createRouterTransport(createEngine({ ...options, inPage: true, signedIn: true }).routes);
    assert.ok((await createClient(SessionService, transport).getServer({})).services.includes(WorkflowService.typeName));
    assert.ok((await createClient(WorkflowService, transport).listWorkflows({})).entries.length);
  }
  const api = client({ signedIn: false });
  for (const call of [() => api.listWorkflows({}), () => api.getWorkflowDefinition(service), () => api.validateWorkflow({ workflow: shipped() }),
    () => api.saveWorkflow({ ...service, workflow: shipped() }), () => api.deleteWorkflow(service), () => api.setWorkflowFolder({ folder: '/sample/new' })]) {
    await assert.rejects(call(), refuses(Code.Unauthenticated));
  }
});

test('the worst case reaches both workflow entries and repository discovery', async () => {
  const transport = createRouterTransport(createEngine({ inPage: true, signedIn: true, worst: true }).routes);
  const api = createClient(WorkflowService, transport);
  assert.equal((await api.listWorkflows({})).entries.filter((e) => e.scope === WorkflowScope.REPOSITORY).length, 60);
  const result = await api.getWorkflowDefinition(service);
  const w = result.workflow!;
  assert.equal(w.phases.length, 14);
  assert.ok(w.phases.some((p) => p.name.length === 82));
  assert.ok(w.phases.some((p) => p.blocks.length === 32 && p.blocks.some((b) => b.name === 'Q')));
  assert.equal(w.moves.length, 40);
  assert.ok(w.phases.some((p) => w.moves.filter((m) => m.fromPhaseId === p.id).length === 9));
  assert.ok(w.phases.some((p) => !w.moves.some((m) => m.fromPhaseId === p.id)));
  assert.ok(w.phases.some((p) => p.steps.length === Math.round(23.9 * 1024)));
  assert.ok(w.phases.some((p) => p.steps.length === Math.round(24.1 * 1024)));
  assert.equal(result.versions.length, 20);
  assert.equal((await api.validateWorkflow({ workflow: w })).problems.length, 1);
  const stream = createClient(ProjectService, transport).watchRepositories({});
  for await (const frame of stream) {
    assert.equal(frame.change.case, 'all');
    if (frame.change.case === 'all') assert.ok(frame.change.value.repositories.some((r) => r.name.length === 64));
    break;
  }
});

test('the in-page engine reads the worst query and an explicit option overrides it', async () => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'location');
  Object.defineProperty(globalThis, 'location', { configurable: true, value: new URL('https://sample.invalid/?data=worst#/settings/workflows') });
  try {
    assert.equal((await client().getWorkflowDefinition(service)).workflow!.phases.length, 14);
    assert.equal((await client({ worst: false }).getWorkflowDefinition(service)).workflow!.phases.length, 9);
    const transport = createRouterTransport(createEngine().routes);
    await assert.rejects(createClient(WorkflowService, transport).listWorkflows({}), refuses(Code.Unauthenticated));
  } finally {
    if (previous) Object.defineProperty(globalThis, 'location', previous);
    else Reflect.deleteProperty(globalThis, 'location');
  }
});
