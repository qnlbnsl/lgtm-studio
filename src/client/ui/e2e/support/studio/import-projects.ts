// Three import projects laid over the seeded workspace: billing-api while its scouts read, atlas-docs with the products
// question open, and lgtm-studio with the products chosen and the Extras choice still to make.
import { clone } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentRole, AgentService, AgentState, PermissionLevel } from '@lgtm/api/agents';
import { ArchitectureItemKind as Kind, ArchitectureJobState, ArchitectureService } from '@lgtm/api/architecture';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtrasSchema, ProjectKind, ProjectService, type Project } from '@lgtm/api/projects';
import { RequestAnswerer, RequestOutcome, RequestService, RequestState } from '@lgtm/api/requests';
import { RunnerService } from '@lgtm/api/runners';
import { WorkService } from '@lgtm/api/work';
import { estimateImport } from './import-estimate';
import { workspace } from './workspace';
import type { StudioServer } from './server';

const names = { importbilling: 'billing-api', importatlas: 'atlas-docs', importlgtm: 'lgtm-studio' } as const;
export type ImportId = keyof typeof names;

const scouts = {
  importbilling: [
    ['products', 'reported', 'Found 2 products', 'importbilling-s1'], ['dependencies', 'working', 'Reading lockfiles', 'importbilling-s2'],
    ['interface', 'pending', '', ''], ['tests', 'failed', 'The scout died before it reported', 'importbilling-s3'], ['architecture', 'working', '', ''],
  ],
  importatlas: [
    ['products', 'reported', 'Found 3 products', 'importatlas-s1'], ['dependencies', 'reused', 'Reused from the last import', ''],
    ['interface', 'reported', 'Found 12 screens', 'importatlas-s2'], ['tests', 'reported', 'Found 2 runners', 'importatlas-s3'],
    ['architecture', 'mapped', 'Mapped 640 files', ''],
  ],
  importlgtm: [
    ['products', 'reported', 'Found 4 products', 'importlgtm-s1'], ['dependencies', 'reported', 'Found 3 toolchains', 'importlgtm-s2'],
    ['interface', 'reported', 'Found 31 screens', 'importlgtm-s3'], ['tests', 'reported', 'Found 2 runners', 'importlgtm-s4'],
    ['architecture', 'mapped', 'Mapped 2,310 files', ''],
  ],
} as const;

const product = (label: string, description: string, componentPaths: string[]) => ({ label, description, componentPaths });
export const atlasProducts = [
  product('Documentation site', 'Built from docs/ and deployed on every merge.', ['docs/site', 'docs/guides']),
  product('SDK samples', 'Small apps under samples/.', ['samples']),
  product('API reference', 'Generated from openapi.yaml.', ['openapi.yaml', 'docs/guides']),
];
const lgtmProducts = [
  product('Web app', 'The website shows the work of each team.', ['apps/web', 'packages/ui', 'packages/sdk']),
  product('Server', 'The server stores project state.', ['services/api', 'packages/sdk']),
  product('Runner', 'The client runs agents on each machine.', ['packages/sdk']),
  product('Examples', 'Small programs that call the server.', ['services/examples', 'packages/ui']),
];
export const billingProducts = [
  product('Billing API', 'The invoices and their payments.', ['services/api']),
  product('Invoice worker', 'The jobs that write the invoices.', ['services/worker']),
];

export function productsQuestion(projectId: ImportId, options: ReturnType<typeof product>[], chosen?: number[]) {
  return {
    id: 'q-' + projectId + '-products', agentId: projectId + '-lead', projectId, runnerId: 'studio', turn: 1n, threadItem: 1n,
    state: chosen ? RequestState.CLOSED : RequestState.OPEN, askedAt: timestampFromMs(Date.now() - 90 * 60_000),
    body: { case: 'question' as const, value: { importChoice: 'products', suggestedOptions: options.map((_, i) => i), questions: [
      { header: 'Products', text: 'Which products should Studio import?', multiple: true, ownText: true, options },
    ] } },
    ...(chosen && { outcome: RequestOutcome.ANSWERED, closedAt: timestampFromMs(Date.now() - 80 * 60_000),
      answer: { by: RequestAnswerer.OWNER, answer: { case: 'answers' as const, value: { answers: [{ options: chosen }] } } } }),
  };
}

const components = [
  { name: 'apps/web', tests: 232, screens: 38, examples: ['apps/web/src/sign-in.tsx'], dependencies: [] },
  { name: 'services/api', tests: 162, screens: 0, examples: ['services/api/main.go'], dependencies: ['postgres'] },
  { name: 'packages/ui', tests: 61, screens: 14, examples: [], dependencies: [] },
  { name: 'packages/sdk', tests: 88, screens: 0, examples: [], dependencies: [] },
];

/** The areas of a saved map: one for each top folder of the offered paths, and one folder that no product holds. */
function savedBoard(graphId: string, label: string, paths: readonly string[]) {
  const tops = [...new Set(paths.map((path) => path.split('/')[0]!))];
  return {
    graphId, focus: { id: 'sys', label, kind: Kind.SYSTEM }, pages: 1,
    cards: [...tops.map((path) => ({ id: 'a:' + path, kind: Kind.AREA, label: path, path })),
      { id: 'a:archive', kind: Kind.FOLDER, label: 'Archive', path: 'docs/archive' }],
    components: paths.map((path) => ({ itemIds: ['a:' + path.split('/')[0]], areaLabel: path.split('/')[0]! })),
  };
}

const graph = (id: 'importatlas' | 'importlgtm', repositoryId: string) => ({
  id: 'graph-' + id, jobId: 'job-' + id, rootId: 'sys', repositoryId,
});

export function importWorkspace(): StudioServer {
  const server = workspace({ services: [ArchitectureService] });
  const places = { importbilling: ['billing-api', 'buildbox'], importatlas: ['atlas-docs', 'studio'], importlgtm: ['lgtm', 'studio'] } as const;
  let code = 2;
  for (const id of Object.keys(names) as ImportId[]) {
    const [repositoryId, runnerId] = places[id];
    server.save(ProjectService.method.watchProjects, {
      id, repositoryId, runnerId, name: 'Import ' + names[id], code: 'A0' + code++, goal: 'Import the repository into LGTM Studio.',
      folderId: `${repositoryId}-${runnerId}`, leadAgentId: id + '-lead', branch: 'import/' + names[id], mergeTarget: 'master',
      kind: ProjectKind.IMPORT, importRequestId: 'request-' + id, archived: false, settings: {},
      importDiscovery: scouts[id].map(([part, state, detail, workerId]) => ({ part, state, detail, workerId, jobId: part === 'architecture' ? 'job-' + id : '' })),
      importDiscoverySettled: id !== 'importbilling', importFinalized: id !== 'importbilling',
      importChoices: id === 'importlgtm' ? [{ kind: 'products', answered: true, productLabels: lgtmProducts.map((p) => p.label) }] : [],
    });
    const agent = (agentId: string, role: AgentRole, name: string, state = AgentState.IDLE) => server.save(AgentService.method.watchAgents, {
      id: agentId, projectId: id, runnerId, role, name, state, harness: 'claude', modelId: 'opus', effortId: 'high',
      permissionLevel: PermissionLevel.AUTOMATIC_REVIEW, threadRevision: 1n, startedAt: timestampFromMs(Date.now() - 3_600_000),
      ...(role === AgentRole.EXPLORER && { startedByAgentId: id + '-lead' }),
    } as { id: string });
    agent(id + '-lead', AgentRole.PROJECT_LEAD, 'Import lead');
    scouts[id].filter((scout) => scout[3]).forEach((scout, i) => agent(scout[3], AgentRole.EXPLORER, 'Explorer ' + (i + 1),
      scout[1] === 'working' ? AgentState.WORKING : scout[1] === 'failed' ? AgentState.FAILED : AgentState.IDLE));
    server.save(WorkService.method.watchProjectStages, { id, phaseId: 'define' } as { id: string });
  }
  server.save(RequestService.method.watchRequests, productsQuestion('importatlas', atlasProducts));
  server.save(RequestService.method.watchRequests, productsQuestion('importlgtm', lgtmProducts, [0, 1, 2]));

  const graphs = { 'graph-importatlas': graph('importatlas', 'atlas-docs'), 'graph-importlgtm': graph('importlgtm', 'lgtm') };
  const file = (path: string, imports: string[], entryPoint = false) => ({ path, imports, entryPoint });
  server.set(ArchitectureService.method.watchArchitecture, [
    { repositoryId: 'atlas-docs', graph: graphs['graph-importatlas'] },
    { repositoryId: 'lgtm', graph: graphs['graph-importlgtm'] },
    { repositoryId: 'billing-api', job: { id: 'job-importbilling', repositoryId: 'billing-api', state: ArchitectureJobState.RUNNING, filesDone: 412,
      filesTotal: 1180, activity: 'Reading services/payments', preview: { files: [
        file('services/api/main.go', ['services/payments', 'packages/accounts'], true),
        file('services/worker/main.go', ['templates/invoices'], true),
      ] } } },
  ]);
  server.answer(ArchitectureService.method.getArchitectureGraph, ({ graphId }) => ({ graph: {
    info: graphs[graphId as keyof typeof graphs], packageCount: 3, toolchains: ['Go', 'pnpm'],
  } }));
  server.answer(ArchitectureService.method.getArchitectureBoard, ({ graphId, componentPaths }) => ({
    board: savedBoard(graphId, graphId === 'graph-importatlas' ? 'atlas-docs' : 'lgtm-studio',
      componentPaths.length ? componentPaths : ['apps/web', 'services/api', 'packages/ui']),
  }));

  server.answer(RequestService.method.getImportExtrasInventory, () => ({
    inventory: { repositoryGuide: 'The committed guide.', components, estimates: estimateImport(2310, components) },
    componentPaths: components.map((c) => c.name), sharedPaths: ['packages/ui', 'packages/sdk'],
    allowedParts: [ImportPart.TESTS, ImportPart.INTERFACE],
  }));
  // Saving the choice stores it on the project, and the lead's workflow then leaves Define.
  server.answer(RequestService.method.finishImportExtras, ({ projectId, extras }) => {
    const previous = server.list<Project>(ProjectService.method.watchProjects).find(p => p.id === projectId)!;
    server.change(ProjectService.method.watchProjects, projectId, { settings: { ...previous.settings, importExtras: clone(ImportExtrasSchema, extras!) } });
    server.save(WorkService.method.watchProjectStages, { id: projectId, phaseId: 'import' } as { id: string });
    return { extras };
  });
  server.answer(RunnerService.method.setResourceUsage, ({ projectId, level }) => {
    const projects = ProjectService.method.watchProjects;
    const previous = server.list<Project>(projects).find(p => p.id === projectId)!;
    server.change(projects, projectId, { settings: { ...previous.settings, importExtras: { ...previous.settings?.importExtras, resourceUsage: level } } });
    return {};
  });
  // The specs give these calls their effect.
  server.answer(ArchitectureService.method.decideImportDiscovery, () => ({}));
  server.answer(RequestService.method.reopenImportChoice, () => ({}));
  server.answer(RequestService.method.answerRequest, () => ({}));
  server.answer(WorkService.method.getImportProgress, () => ({}));
  server.answer(WorkService.method.endImport, () => ({}));
  return server;
}
