import type { StudioServer } from '../host/runtime';
import { importWorkspace, productsQuestion } from '../../../client/ui/e2e/support/studio/import-projects';
import { estimateImport } from '../../../client/ui/e2e/support/studio/import-estimate';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { AgentService, AgentState } from '@lgtm/api/agents';
import { ArchitectureService, ArchitectureItemKind as Kind, ArchitectureJobState, ImportDiscoveryDecision } from '@lgtm/api/architecture';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing, ImportStatus, ProjectKind, ProjectService } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { PreviewService, PreviewState, PreviewFailureReason } from '@lgtm/api/preview';
import { WorkService, PhaseScope, SprintLane, TaskKind, TaskState, ImportProgressPart_TestingStage as TestingStage } from '@lgtm/api/work';

export const importId = 'importlgtm';
const ids = ['importbilling', 'importatlas', importId];
const ago = (minutes: number) => timestampFromMs(Date.now() - minutes * 60000);
const hold = (signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) resolve(); else signal.addEventListener('abort', () => resolve(), { once: true });
});
const own = (id: string) => ids.includes(id);
const requireImport = (id: string) => { if (!own(id)) throw new ConnectError('This project has no sample import handler.', Code.Unimplemented); };
const names = { importbilling: 'sample-invoices', importatlas: 'sample-handbook', importlgtm: 'sample-console' };
const options = [
  { label: 'Web app', description: 'The project interface and its reusable controls.', componentPaths: ['apps/web', 'packages/ui'] },
  { label: 'Service', description: 'The local project records and their queries.', componentPaths: ['services/api'] },
];
const components = [
  { name: 'apps/web', tests: 24, screens: 8, examples: ['apps/web/sign-in.tsx'], dependencies: [] },
  { name: 'services/api', tests: 18, screens: 0, examples: ['services/api/main.go'], dependencies: ['postgres'] },
  { name: 'packages/ui', tests: 12, screens: 4, examples: [], dependencies: [] },
];
const inventory = () => ({ inventory: { repositoryGuide: 'A guide to the sample products and their entry points.', components, estimates: estimateImport(420, components) }, componentPaths: components.map(c => c.name), sharedPaths: ['packages/ui'], allowedParts: [ImportPart.TESTS, ImportPart.INTERFACE], testSuites: [] });
const extras = () => ({ agents: 4, suites: [], cells: [
  { component: 'apps/web', part: ImportPart.INTERFACE, timing: Timing.NOW },
  { component: 'packages/ui', part: ImportPart.INTERFACE, timing: Timing.NOW },
  { component: 'services/api', part: ImportPart.TESTS, timing: Timing.NOW },
  { component: 'apps/web', part: ImportPart.TESTS, timing: Timing.SKIP },
  { component: 'packages/ui', part: ImportPart.TESTS, timing: Timing.SKIP },
] });
const graph = (id: string) => ({ id: 'sample-graph-' + id, jobId: 'sample-job-' + id, rootId: 'sample-system-' + id, repositoryId: id, title: names[id as keyof typeof names] });
const discovery = (id: string) => ['products', 'dependencies', 'interface', 'tests', 'architecture'].map((part, index) => ({
  part, state: part === 'architecture' ? 'mapped' : 'reported', detail: part === 'products' ? 'Found two products' : 'The sample report is ready.',
  ...(part === 'architecture' ? { jobId: graph(id).jobId } : { workerId: id + '-s' + (index % 3 + 1) }),
}));
const result = (agreed = false) => ({ revision: 2, goal: 'Make the sample repository easy to explore and maintain.', agreed,
  ...(agreed && { agreedRevision: 2, agreedAt: ago(20), agreedByExtras: true }),
  statements: [
    { number: 1, text: 'The repository guide names the products, entry points and local commands.' },
    { number: 2, text: 'The selected interface pages and reusable controls have linked sample states.' },
    { number: 3, text: 'The service tests are mapped and their setup is documented. No baseline run is selected.' },
  ], nextSteps: 'The guide and interface teams work side by side.' });
const measure = (count: number, total: number) => ({ count, total, totalKnown: true });
function progress(complete = false) {
  return { parts: [
    { sprintId: 'sample-import-web', capability: ImportPart.INTERFACE, component: 'apps/web', directory: 'apps/web', screensBuilt: measure(complete ? 8 : 4, 8), screensRecorded: measure(complete ? 8 : 3, 8), screensVerified: measure(complete ? 8 : 2, 8) },
    { sprintId: 'sample-import-web', capability: ImportPart.INTERFACE, component: 'packages/ui', directory: 'packages/ui', componentsBuilt: measure(4, 4), componentsRecorded: measure(complete ? 4 : 3, 4), componentsVerified: measure(complete ? 4 : 2, 4) },
    { sprintId: 'sample-import-tests', capability: ImportPart.TESTS, component: 'services/api', directory: 'services/api', testingStage: complete ? TestingStage.DOCUMENTED : TestingStage.DOCUMENTATION },
  ] };
}
function architecture(server: StudioServer, id: string, running = false) {
  const records = server.list<any>(ArchitectureService.method.watchArchitecture).filter(record => record.repositoryId !== id);
  const info = graph(id);
  records.push(running ? { repositoryId: id, job: { id: info.jobId, repositoryId: id, state: ArchitectureJobState.RUNNING, filesDone: 138, filesTotal: 420, activity: 'Reading the product entry points', preview: { files: [
    { path: 'apps/web/main.ts', imports: ['packages/ui'], entryPoint: true }, { path: 'services/api/main.go', imports: ['services/api/store'], entryPoint: true },
  ] } } } : { repositoryId: id, graph: info });
  server.set(ArchitectureService.method.watchArchitecture, records);
}
function board(server: StudioServer, complete = false, retry = false) {
  const sprints = [
    { id: 'sample-import-guide', number: 1, name: 'Repository guide', phaseId: retry ? 'paused' : 'done', lane: retry ? SprintLane.REVIEW : SprintLane.DONE, statements: [1], taskCounts: { done: 2 }, outputs: retry ? [{ phaseId: 'verify', text: 'The guide still needs the service setup instructions.' }] : [] },
    { id: 'sample-import-web', number: 2, name: 'Interface pages and controls', phaseId: complete ? 'done' : 'build', lane: complete ? SprintLane.DONE : SprintLane.IN_PROGRESS, statements: [2], taskCounts: complete ? { done: 4 } : { done: 2, claimed: 2 } },
    { id: 'sample-import-tests', number: 3, name: 'Service test documentation', phaseId: complete ? 'done' : 'build', lane: complete ? SprintLane.DONE : SprintLane.IN_PROGRESS, statements: [3], taskCounts: complete ? { done: 1 } : { claimed: 1 } },
  ];
  for (const sprint of sprints) server.save(WorkService.method.watchSprints, { ...sprint, projectId: importId, label: 'SC-I01-' + sprint.number, goal: sprint.name, createdAt: ago(80), phaseEnteredAt: ago(30) });
  let number = 0;
  for (const sprint of sprints) for (let i = 0; i < (sprint.number === 1 ? 2 : sprint.number === 2 ? 4 : 1); i++) {
    number++;
    server.save(WorkService.method.watchTasks, { id: 'sample-import-task-' + number, projectId: importId, sprintId: sprint.id, number, title: sprint.name + ' · ' + (i + 1), state: complete || sprint.number === 1 || sprint.number === 2 && i < 2 ? TaskState.DONE : TaskState.CLAIMED, kind: TaskKind.BUILD, label: 'SC-I01-' + number });
  }
}

/** The reusable fixture supplies records, while this area's handlers stay scoped to its own samples. */
export function add(server: StudioServer) {
  const sample = importWorkspace();
  server.answer(WorkService.method.getWorkflow, ({ projectId }) => {
    requireImport(projectId);
    return { workflow: { id: 'import-sample', version: 1, name: 'Sample import', phases: [
      { id: 'define', name: 'Define', scope: PhaseScope.PROJECT, first: true },
      { id: 'import', name: 'Import', scope: PhaseScope.PROJECT },
      { id: 'handover', name: 'Hand over', scope: PhaseScope.PROJECT },
      { id: 'build', name: 'Build', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS, first: true },
      { id: 'execute', name: 'Parallel import', scope: PhaseScope.SPRINT, lane: SprintLane.IN_PROGRESS },
      { id: 'verify', name: 'Review', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
      { id: 'paused', name: 'Waiting for a retry decision', scope: PhaseScope.SPRINT, lane: SprintLane.REVIEW },
      { id: 'done', name: 'Done', scope: PhaseScope.SPRINT, lane: SprintLane.DONE },
    ] } };
  });
  for (const project of sample.list<any>(ProjectService.method.watchProjects).filter(p => p.kind === ProjectKind.IMPORT)) {
    const id = project.id;
    // Dedicated repositories prevent an import's map from leaking into console or /r/lgtm.
    server.save(ProjectService.method.watchRepositories, { id, name: names[id as keyof typeof names], letters: 'SC', mainBranch: 'main', tracked: true, folders: [{ id: id + '-studio', runnerId: 'studio', resolvedPath: '/sample/' + id }] });
    server.save(ProjectService.method.watchProjects, { ...project, repositoryId: id, runnerId: 'studio', folderId: id + '-studio', name: 'Import ' + names[id as keyof typeof names], branch: 'import/' + id, mergeTarget: 'main', importStatus: ImportStatus.IN_PROGRESS, importDiscovery: discovery(id).map(part => id === 'importbilling' && ['interface', 'tests', 'architecture'].includes(part.part) ? { ...part, state: 'working' } : part), importChoices: id === importId ? [{ kind: 'products', answered: true, productLabels: options.map(option => option.label) }] : [] });
    architecture(server, id, id === 'importbilling');
  }
  for (const agent of sample.list<any>(AgentService.method.watchAgents).filter(a => own(a.projectId))) server.save(AgentService.method.watchAgents, { ...agent, runnerId: 'studio', signInId: 'claude-work' });
  for (const stage of sample.list<any>(WorkService.method.watchProjectStages).filter(s => own(s.id))) server.save(WorkService.method.watchProjectStages, stage);
  server.save(RequestService.method.watchRequests, productsQuestion('importatlas', options));
  server.save(RequestService.method.watchRequests, productsQuestion(importId, options, [0, 1]));
  server.answer(ArchitectureService.method.getArchitectureGraph, ({ repositoryId, graphId }) => {
    requireImport(repositoryId);
    const id = ids.find(id => graph(id).id === graphId);
    if (!id) throw new ConnectError('The sample graph does not exist.', Code.NotFound);
    return { graph: { info: graph(id), packageCount: 3, toolchains: ['TypeScript', 'Go'], entryPoints: [{ itemId: id + ':apps', kind: 'program', label: 'Web application', path: 'apps/web/main.ts', line: 1 }, { itemId: id + ':services', kind: 'server', label: 'Sample service', path: 'services/api/main.go', line: 1 }] } };
  });
  server.answer(ArchitectureService.method.getArchitectureBoard, ({ graphId, componentPaths }) => {
    const id = ids.find(id => graph(id).id === graphId);
    if (!id) throw new ConnectError('This graph has no sample import handler.', Code.Unimplemented);
    const paths = componentPaths.length ? componentPaths : components.map(c => c.name);
    return { board: { graphId, focus: { id: graph(id).rootId, label: names[id as keyof typeof names], kind: Kind.SYSTEM }, pages: 1,
      cards: ['apps', 'services', 'packages'].map(path => ({ id: id + ':' + path, label: path, path, kind: Kind.AREA })),
      components: paths.map(path => ({ itemIds: [id + ':' + path.split('/')[0]], areaLabel: path.split('/')[0] })),
    } };
  });
  server.answer(ArchitectureService.method.decideImportDiscovery, ({ projectId, part, decision }) => {
    requireImport(projectId);
    const project = server.list<any>(ProjectService.method.watchProjects).find(p => p.id === projectId)!;
    const parts = project.importDiscovery.map((p: any) => p.part !== part ? p : decision === ImportDiscoveryDecision.GO_ON ? { ...p, waived: true } : { ...p, state: 'working', detail: '' });
    server.change(ProjectService.method.watchProjects, projectId, { importDiscovery: parts, importDiscoverySettled: parts.every((p: any) => p.waived || ['reported', 'mapped', 'reused'].includes(p.state)) });
    return {};
  });
  server.answer(RequestService.method.getImportExtrasInventory, ({ projectId }) => { requireImport(projectId); return inventory(); });
  server.answer(RequestService.method.finishImportExtras, ({ projectId, extras: saved }) => {
    requireImport(projectId);
    server.change(ProjectService.method.watchProjects, projectId, { settings: { importExtras: saved }, importScopeReady: true });
    server.save(WorkService.method.watchProjectStages, { id: projectId, phaseId: 'import', endResult: result(true) });
    return { extras: saved };
  });
  server.answer(RequestService.method.reopenImportChoice, ({ projectId }) => {
    requireImport(projectId); server.save(RequestService.method.watchRequests, productsQuestion(projectId as any, options)); return {};
  });
  server.answer(RequestService.method.answerRequest, ({ requestId, answer }) => {
    const request = server.list<any>(RequestService.method.watchRequests).find(r => r.id === requestId);
    if (request) requireImport(request.projectId);
    else {
      const importQuestion = ids.some(id => requestId.startsWith('q-' + id + '-')) || requestId.startsWith('sample-import-');
      throw new ConnectError('The sample question does not exist.', importQuestion ? Code.NotFound : Code.Unimplemented);
    }
    server.change(RequestService.method.watchRequests, requestId, { state: RequestState.CLOSED, outcome: RequestOutcome.ANSWERED, closedAt: ago(0), answer: { by: RequestAnswerer.OWNER, answer } });
    if (request.body?.case === 'question' && request.body.value.importChoice === 'products') server.change(ProjectService.method.watchProjects, request.projectId, { importChoices: [{ kind: 'products', answered: true, productLabels: options.map(o => o.label) }] });
    return {};
  });
  server.answer(WorkService.method.getImportProgress, ({ projectId }) => { requireImport(projectId); return {}; });
  server.answer(WorkService.method.endImport, ({ projectId, confirmation }) => {
    requireImport(projectId);
    if (!confirmation) {
      const project = server.list<any>(ProjectService.method.watchProjects).find(project => project.id === projectId)!;
      return { confirmation: 'sample-remainder', architecture: project.importDiscovery.some((part: any) => part.part === 'architecture' && !part.waived && !['mapped', 'reused'].includes(part.state)),
        interfaces: (project.settings?.importExtras?.cells ?? []).filter((cell: any) => cell.part === ImportPart.INTERFACE && cell.timing === Timing.NOW).map((cell: any) => cell.component),
        assignments: server.list<any>(WorkService.method.watchSprints).filter(sprint => sprint.projectId === projectId && sprint.lane !== SprintLane.DONE).map(sprint => sprint.name) };
    }
    server.change(ProjectService.method.watchProjects, projectId, { importEndRequested: true }); return {};
  });
  server.answer(WorkService.method.agreeEndResult, ({ projectId }) => {
    requireImport(projectId); server.save(WorkService.method.watchProjectStages, { id: projectId, phaseId: 'import', endResult: { ...result(true), agreedByExtras: false, agreedAt: ago(0) } }); return {};
  });
  server.answer(WorkService.method.moveSprint, ({ sprintId, toPhaseId }) => {
    const sprint = server.list<any>(WorkService.method.watchSprints).find(sprint => sprint.id === sprintId);
    if (!sprint) throw new ConnectError('The sample sprint does not exist.', sprintId.startsWith('sample-import-') ? Code.NotFound : Code.Unimplemented);
    requireImport(sprint.projectId);
    if (sprintId !== 'sample-import-guide' || sprint.phaseId !== 'paused' || toPhaseId !== 'execute') throw new ConnectError('Only the sample review retry is implemented.', Code.Unimplemented);
    server.change(WorkService.method.watchSprints, sprintId, { phaseId: toPhaseId, lane: SprintLane.IN_PROGRESS });
    return { sprint: server.list<any>(WorkService.method.watchSprints).find(sprint => sprint.id === sprintId) };
  });
}

export function importState(server: StudioServer, screen: string, state: string) {
  const id = importId;
  server.change(ProjectService.method.watchProjects, id, { importDiscovery: discovery(id), importDiscoverySettled: true, importChoices: [{ kind: 'products', answered: true, productLabels: options.map(o => o.label) }], importScopeReady: false, settings: {}, importStatus: ImportStatus.IN_PROGRESS, importEndRequested: false });
  server.save(RequestService.method.watchRequests, productsQuestion(id, options, [0, 1]));
  server.change(AgentService.method.watchAgents, id + '-lead', { state: AgentState.IDLE });
  server.save(WorkService.method.watchProjectStages, { id, phaseId: 'define' });
  if (screen === 'discover') {
    if (state !== 'done') {
      server.change(ProjectService.method.watchProjects, id, { importChoices: [] });
      server.remove(RequestService.method.watchRequests, 'q-' + id + '-products');
    }
    if (state === 'running' || state === 'lead-stopped') {
      server.change(ProjectService.method.watchProjects, id, { importDiscoverySettled: false, importDiscovery: discovery(id).map(p => ['architecture', 'interface', 'tests'].includes(p.part) ? { ...p, state: 'working' } : p) });
      architecture(server, id, true);
      for (const agent of server.list<any>(AgentService.method.watchAgents).filter(agent => agent.projectId === id && agent.id !== id + '-lead')) server.change(AgentService.method.watchAgents, agent.id, { state: AgentState.WORKING });
    }
    if (state === 'part-needs-decision' || state === 'incomplete') server.change(ProjectService.method.watchProjects, id, { importDiscoverySettled: false, importDiscovery: discovery(id).map(p => p.part === (state === 'incomplete' ? 'architecture' : 'tests') ? { ...p, state: state === 'incomplete' ? 'partial' : 'failed', detail: state === 'incomplete' ? 'Some packages still need a reviewed boundary.' : 'The explorer ended before saving its report.' } : p) });
    if (state === 'lead-stopped') server.change(AgentService.method.watchAgents, id + '-lead', { state: AgentState.STOPPED, canResume: true });
  }
  if (screen === 'products') {
    server.change(ProjectService.method.watchProjects, id, { importChoices: [{ kind: 'products', answered: false }] });
    server.save(RequestService.method.watchRequests, { ...productsQuestion(id, options), ...(state === 'closed' && { state: RequestState.CLOSED, outcome: RequestOutcome.WITHDRAWN, closedAt: ago(10) }) });
  }
  if (screen === 'extras') {
    if (state === 'reading') server.answer(RequestService.method.getImportExtrasInventory, async ({ projectId }, { signal }) => { requireImport(projectId); await hold(signal); return {}; });
    if (state === 'failed') server.answer(RequestService.method.getImportExtrasInventory, ({ projectId }) => { requireImport(projectId); throw new ConnectError('The sample scan could not be read.', Code.Internal); });
    if (state === 'settled' || state === 'preview-refused') {
      server.change(ProjectService.method.watchProjects, id, { settings: { importExtras: extras() }, importScopeReady: true });
      server.save(WorkService.method.watchProjectStages, { id, phaseId: 'import', endResult: result(true) });
      if (state === 'preview-refused') server.answer(WorkService.method.getImportProgress, ({ projectId }) => { requireImport(projectId); return projectId === id ? { leftOut: ['apps/web', 'packages/ui'].map(label => ({ kind: 'interface', label, answer: 'Skip previews' })) } : {}; });
    }
  }
  if (screen === 'progress' || screen === 'deliverables') {
    const complete = state === 'complete';
    server.change(ProjectService.method.watchProjects, id, { settings: { importExtras: extras() }, importScopeReady: true });
    server.save(WorkService.method.watchProjectStages, { id, phaseId: complete || state === 'needs-refresh' ? 'handover' : 'import', endResult: result(true) });
    board(server, complete || state === 'needs-refresh', state === 'retry-decision');
    server.answer(WorkService.method.getImportProgress, ({ projectId }) => { requireImport(projectId); return projectId === id ? progress(complete) : {}; });
    if (state === 'ending') server.change(ProjectService.method.watchProjects, id, { importEndRequested: true });
    if (state === 'complete' || state === 'partial' || state === 'needs-refresh') server.change(ProjectService.method.watchProjects, id, { importStatus: state === 'complete' ? ImportStatus.COMPLETE : state === 'partial' ? ImportStatus.PARTIAL : ImportStatus.NEEDS_REFRESH });
    if (state === 'needs-refresh') server.answer(WorkService.method.getImportProgress, ({ projectId }) => { requireImport(projectId); return { parts: progress(true).parts.map(part => ({ ...part, acceptanceStale: true })) }; });
    if (state === 'waiting-owner') server.save(RequestService.method.watchRequests, { id: 'sample-import-question', projectId: id, agentId: id + '-lead', runnerId: 'studio', state: RequestState.OPEN, askedAt: ago(4), body: { case: 'question', value: { message: 'Which sample sign-in page should the team use?', questions: [{ header: 'Sample data', text: 'Which sample sign-in page should the team use?', options: [{ label: 'Local fixture' }, { label: 'Static example' }] }] } } });
    if (state === 'preview-failure') server.save(PreviewService.method.watchPreviews, { id: 'sample-import-preview', projectId: id, name: 'Sample interface', state: PreviewState.FAILED, runnerId: 'studio', importFailure: { previewId: 'sample-import-preview', sprintId: 'sample-import-web', reason: PreviewFailureReason.PACKAGES, sentence: 'The preview package preparation did not finish.' } });
    if (state === 'loading' || state === 'empty') {
      server.change(ProjectService.method.watchProjects, id, { settings: {}, importDiscovery: [] });
      server.set(WorkService.method.watchSprints, server.list<any>(WorkService.method.watchSprints).filter(sp => sp.projectId !== id));
      server.set(WorkService.method.watchTasks, server.list<any>(WorkService.method.watchTasks).filter(task => task.projectId !== id));
      server.answer(RequestService.method.getImportExtrasInventory, ({ projectId }) => { requireImport(projectId); return { inventory: { components: [], estimates: [] }, allowedParts: [] }; });
      server.answer(WorkService.method.getImportProgress, async ({ projectId }, { signal }) => { requireImport(projectId); if (state === 'loading') await hold(signal); return {}; });
    }
    if (screen === 'deliverables' && state === 'waiting-approval') {
      server.save(WorkService.method.watchProjectStages, { id, phaseId: 'define', endResult: result(false) });
      // Approval starts the work. The draft has no assignments or measured work yet.
      server.set(WorkService.method.watchSprints, server.list<any>(WorkService.method.watchSprints).filter(sprint => sprint.projectId !== id));
      server.set(WorkService.method.watchTasks, server.list<any>(WorkService.method.watchTasks).filter(task => task.projectId !== id));
      server.answer(WorkService.method.getImportProgress, ({ projectId }) => { requireImport(projectId); return {}; });
    }
  }
}
