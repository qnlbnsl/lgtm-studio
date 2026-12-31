import { create, fromJson } from '@bufbuild/protobuf';
import { ArchitectureBoardSchema, ArchitectureJobStage, ArchitectureJobState, ArchitectureStateSchema, type ArchitectureState } from '@lgtm/api/architecture';
import { ArchitectureComponentSchema, ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { WorkflowRunSchema, WorkflowRunState } from '@lgtm/api/workflows';
import * as workflows from '../src/server/workflows';
import { ImportCenter, importNavigation } from '../src/screens/import-center';
import { FinishImportExtrasResponseSchema, GetImportExtrasInventoryResponseSchema } from '@lgtm/api/requests';
import * as settings from '../src/server/settings';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { store } from '../src/lib';
import { CAPS, componentsOf, eligible, rowsOf } from '../src/screens/import-center/extras-model';
import { ExtrasStep } from '../src/screens/import-center/extras';
import { DiscoverStep } from '../src/screens/import-center/discover';
import { ProductsStep } from '../src/screens/import-center/products';
import { ProgressStep } from '../src/screens/import-center/progress';
import { ProductsMap, useProductsGraph } from '../src/screens/import-center/products-map';
import { cardHoldsPath } from '../src/screens/import-center/products-paths';
import * as architecture from '../src/server/architecture';
import * as sync from '../src/server/sync';
import type { Project, State } from '../src/types';
import shared from '../../../contracts/testdata/import-estimates.json';

const root = document.createElement('div');
const previous = store.state;
afterEach(() => {
  store.state = previous;
  render(null, root);
  root.remove();
  vi.restoreAllMocks();
});

it('keeps direct and nested products separate in the scan preview', () => {
  expect(cardHoldsPath('main.go', 'Root', true)).toBe(true);
  expect(cardHoldsPath('src', 'Root')).toBe(false);
  expect(cardHoldsPath('src/main.go', 'src')).toBe(true);
  expect(cardHoldsPath('src/web/App.tsx', 'src')).toBe(false);
  expect(cardHoldsPath('src/main.go', 'src/web')).toBe(false);
  expect(cardHoldsPath('src/web/pages/App.tsx', 'src/web')).toBe(true);
  expect(cardHoldsPath('clients/web/App.tsx', 'clients')).toBe(true);
});

it('shows only the assigned preview and historical map, even while a newer scan is current', async () => {
  const reads: string[] = [];
  const getArchitectureBoard = async ({ graphId }: { graphId: string }) => {
    reads.push(graphId);
    return { board: create(ArchitectureBoardSchema, { graphId, cards: [{ id: 'area', label: 'Saved ' + graphId }] }) };
  };
  const scope = { signal: new AbortController().signal, clients: { architecture: { getArchitectureBoard } } } as sync.SessionScope;
  vi.spyOn(sync, 'captureSession').mockReturnValue(scope);
  vi.spyOn(architecture, 'architectureOffered').mockReturnValue(true);
  let send!: (state: ArchitectureState) => void;
  vi.spyOn(architecture, 'watchArchitecture').mockImplementation((_, __, receive) => { send = receive; return () => {}; });
  const paths = ['web'];
  function MapStep({ jobId }: { jobId: string }) {
    const graph = useProductsGraph('repo', paths, jobId, 'Shop');
    return h(ProductsMap, { graph, paths });
  }
  render(h(MapStep, { jobId: 'mine' }), root);
  await vi.waitFor(() => expect(send).toBeDefined());
  const current = { repositoryId: 'repo', graph: { id: 'other', jobId: 'manual' } };
  send(create(ArchitectureStateSchema, { ...current, job: { id: 'manual', preview: { files: [{ path: 'wrong' }] } } }));
  await vi.waitFor(() => expect(root.querySelector('[role=status]')?.textContent).toContain('pending'));
  expect(reads).toEqual([]);
  send(create(ArchitectureStateSchema, { ...current, job: { id: 'mine', preview: { files: [{ path: 'web/index.ts' }] } } }));
  await vi.waitFor(() => expect(root.textContent).toContain('web/index.ts'));
  expect(root.querySelector('[data-mark=answer]')).not.toBeNull();
  send(create(ArchitectureStateSchema, { ...current, history: [{ id: 'own', jobId: 'mine' }] }));
  await vi.waitFor(() => expect(root.textContent).toContain('Saved own'));
  expect(reads).toEqual(['own']);
  render(h(MapStep, { jobId: '' }), root);
  expect(root.textContent).not.toContain('Saved own');
  expect(reads).toEqual(['own']);
});

it('counts only assigned results, keeps failed parts actionable and follows review readiness both ways', () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', repo: 'r', importDiscovery: [
    { part: 'products', state: 'reused' }, { part: 'tests', state: 'working', workerId: 'worker' },
  ] } as Project;
  const show = () => render(h(DiscoverStep, { s, project, settled: false, skipped: false, next: () => {},
    nextStep: project.importDiscoverySettled ? 'products' : undefined }), root);
  // The button stands there only while the deliverables can be read.
  const review = () => root.querySelector<HTMLButtonElement>('.dc-next .ic-review');
  const tests = project.importDiscovery![1]!;
  show();
  expect(root.textContent).toContain('1 of 2 done');
  expect(root.querySelectorAll('[role=progressbar]')).toHaveLength(1);
  expect(root.querySelector('[data-part=products]')?.textContent).toContain('Report ready');
  expect(root.querySelector('[data-part=tests] a')?.getAttribute('href')).toBe('#/p/p/conversation/worker');
  expect(root.querySelectorAll('.dc-next button')).toHaveLength(0);
  tests.state = 'failed';
  tests.detail = 'The explorer stopped.';
  show();
  expect(root.textContent).toContain('1 of 2 done');
  expect(root.textContent).toContain(tests.detail);
  expect([...root.querySelectorAll('[data-part=tests] button')].map(b => b.textContent)).toEqual(['Restart', 'Skip']);
  tests.state = 'reported';
  project.importDiscoverySettled = true;
  show();
  expect(root.textContent).toContain('2 of 2 done');
  expect(review()).toBeNull();
  expect(root.querySelector('.dc-next .primary')?.textContent).toBe('Choose products');
  project.importScopeReady = true;
  show();
  expect(review()?.textContent).toBe('Review deliverables');
  expect([...root.querySelectorAll('.dc-next .primary')]).toEqual([review()]);
  project.importScopeReady = false;
  show();
  expect(review()).toBeNull();
  expect(root.querySelector('.dc-next .primary')?.textContent).toBe('Choose products');
});

it('only navigates from the Import step for a ready project', () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', kind: 'import', importScopeReady: false } as Project;
  s.projects.push(project);
  const show = () => render(h(ProgressStep, { s, project, next: () => {}, blockedSprints: [] }), root);
  const before = location.hash;
  show();
  const review = () => root.querySelector<HTMLButtonElement>('.ic-review');
  expect(review()).toBeNull();
  project.importScopeReady = true;
  show();
  try {
    review()!.click();
    expect(location.hash).toBe('#/p/p/deliverables');
  } finally {
    location.hash = before;
  }
  project.importScopeReady = false;
  project.importDiscovery = [{ part: 'architecture', state: 'working', workerId: '', detail: '', jobId: 'retry' }];
  show();
  expect(review()).toBeNull();
});

it('measures descriptions while the assigned job has finished reading files', async () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', repo: 'r', importDiscovery: [
    { part: 'architecture', state: 'working', jobId: 'mine' },
  ] } as Project;
  vi.spyOn(sync, 'captureSession').mockReturnValue({} as sync.SessionScope);
  vi.spyOn(architecture, 'architectureOffered').mockReturnValue(true);
  let send!: (state: ArchitectureState) => void;
  vi.spyOn(architecture, 'watchArchitecture').mockImplementation((_, __, receive) => { send = receive; return () => {}; });
  render(h(DiscoverStep, { s, project, next: () => {}, settled: false, skipped: false }), root);
  await vi.waitFor(() => expect(send).toBeDefined());
  const job = { id: 'mine', state: ArchitectureJobState.RUNNING, stage: ArchitectureJobStage.DESCRIBING,
    filesDone: 500, filesTotal: 500, descriptionsDone: 21, descriptionsRequired: 300, activity: 'Private activity' };
  send(create(ArchitectureStateSchema, { repositoryId: 'r', job }));
  await vi.waitFor(() => expect(root.textContent).toContain('21 of 300'));
  expect(root.textContent).toContain('0 of 1 done');
  expect(root.textContent).toContain('Describing important files and routes');
  expect(root.textContent).not.toMatch(/500|Private activity/);
  const bar = () => root.querySelector('[data-part=architecture] [role=progressbar]');
  expect(bar()?.getAttribute('aria-valuenow')).toBe('21');
  expect(bar()?.getAttribute('aria-valuemax')).toBe('300');
  send(create(ArchitectureStateSchema, { repositoryId: 'r', job: { ...job, descriptionsDone: 0, descriptionsRequired: 0 } }));
  await vi.waitFor(() => expect(bar()).toBeNull());
  expect(root.textContent).not.toContain('0 of 0');
  send(create(ArchitectureStateSchema, { repositoryId: 'r', job: { ...job, id: 'other' } }));
  await vi.waitFor(() => expect(root.textContent).not.toContain('Describing important files and routes'));
  expect(bar()).toBeNull();
  expect(root.textContent).toContain('Working');
});

it('only announces basic completion in Extras once the map and scouts are finished', () => {
  const s = emptyState() as State;
  const project = { id: 'p', repo: 'r', importDiscovery: [
    { part: 'architecture', state: 'mapped' }, { part: 'tests', state: 'working' },
  ] } as Project;
  const show = () => render(h(ExtrasStep, { s, project, settled: false, next: () => {} }), root);
  show();
  expect(root.textContent).not.toContain('Basic import complete');
  expect(root.textContent).not.toContain('Work can start now');
  project.importDiscovery![1]!.state = 'reported';
  show();
  expect(root.textContent).toContain('Basic import complete');
  project.importDiscovery![0]!.state = 'failed';
  show();
  expect(root.textContent).not.toContain('Basic import complete');
});

it('a tests-only update follows its scouts and never waits for an unrequested map', () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', name: 'Shop', repo: 'r', importDiscovery: [
    { part: 'products', state: 'reported' }, { part: 'dependencies', state: 'reused' }, { part: 'tests', state: 'working' },
  ] } as Project;
  s.requests.push({ id: 'q', project: 'p', kind: 'question', status: 'open',
    record: { body: { case: 'question', value: { importChoice: 'products', suggestedOptions: [], questions: [{ header: 'Products',
      options: [{ label: 'Web', description: '', componentPaths: ['apps/web'] }] }] } } } } as unknown as State['requests'][number]);
  const props = { s, project, next: () => {} };
  render(h(ProductsStep, props), root);
  expect(root.textContent).toContain('Web');
  expect(root.querySelector('.icp-map')).toBeNull();
  render(h(DiscoverStep, { ...props, settled: false, skipped: false }), root);
  expect(root.textContent).toContain('Test suites');
  expect(root.textContent).not.toMatch(/map/i);
  expect(root.querySelector('.dc-map')).toBeNull();
  const show = () => render(h(ExtrasStep, { ...props, settled: false }), root);
  show();
  expect(root.textContent).toContain('Discovery is still running');
  project.importDiscovery![2]!.state = 'reported';
  show();
  expect(root.textContent).toContain('Discovery complete');
  expect(root.textContent).not.toMatch(/map/i);
  project.importDiscovery![2]!.state = 'failed';
  show();
  expect(root.textContent).not.toContain('Discovery complete');
  expect(root.textContent).not.toMatch(/map/i);
});

it('saves the same mixed Extras grid after a group edit, a panel edit and regrouping', async () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', repo: 'r', importDiscovery: [] } as Project;
  document.body.append(root);
  const cells = [
    { component: 'web', part: ImportPart.TESTS, timing: Timing.NOW },
    { component: 'web', part: ImportPart.INTERFACE, timing: Timing.AS_YOU_GO },
    { component: 'api', part: ImportPart.TESTS, timing: Timing.SKIP },
  ];
  vi.spyOn(settings, 'importExtrasInventory').mockResolvedValue(create(GetImportExtrasInventoryResponseSchema, {
    componentPaths: ['web', 'api'], testDefinitionSha256: 'shown', allowedParts: [ImportPart.TESTS, ImportPart.INTERFACE],
    inventory: { components: [{ name: 'web', tests: 2, screens: 3 }, { name: 'api', tests: 1 }] },
  }));
  const finish = vi.spyOn(settings, 'finishImportExtras').mockResolvedValue(create(FinishImportExtrasResponseSchema, {
    extras: { cells, suites: ['web'] },
  }));
  const show = () => render(h(ExtrasStep, { s, project, settled: false, next: () => {} }), root);
  show();
  await vi.waitFor(() => expect(root.querySelectorAll('table input')).toHaveLength(9));
  const click = async (selector: string) => {
    root.querySelector<HTMLElement>(selector)!.click();
    await Promise.resolve();
  };
  await click('[aria-label="Now for every extra"]');
  await click('.ex-seg button:last-child');
  await click('[aria-label="As you go for User interface"]');
  await click('[aria-label="Tests of api"]');
  expect(root.querySelector('.ex-side .ex-path')?.textContent).toBe('api');
  await click('.ex-options .ex-skip input');
  expect(root.querySelector('[aria-label="Skip for Tests of api"]:checked')).not.toBeNull();
  await click('.ex-seg button:first-child');
  expect(root.querySelector('[aria-label="Now for web"]')?.getAttribute('aria-pressed')).toBe('mixed');
  expect(root.querySelectorAll('table input:checked')).toHaveLength(3);
  await click('.ex-foot .primary');
  expect(finish).toHaveBeenCalledWith('p', { cells, suites: [], resourceUsage: '' }, 'shown', false);
  project.importExtras = { cells, suites: ['web'] };
  show();
  expect(root.querySelectorAll('table input:disabled')).toHaveLength(9);
  expect(root.querySelector('.ex-foot')?.textContent).toContain('Import requirements saved');
});

it('offers the cells that the server expects and starts every one at Now', () => {
  for (const { name, component, tests, interface: ui } of shared.cells) {
    const offered = componentsOf([fromJson(ArchitectureComponentSchema, { name: 'part', ...component })], []);
    const cells = rowsOf(offered, CAPS, [], new Map()).filter(row => eligible(row.component[row.cap]));
    expect(cells.map(row => row.cap), name).toEqual([...tests ? ['tests'] : [], ...ui ? ['ui'] : []]);
    expect(cells.every(row => row.timing === Timing.NOW), name).toBe(true);
  }
  // A saved choice is kept, and a cell that a saved grid leaves out never gains permission.
  const both = componentsOf([create(ArchitectureComponentSchema, { name: 'web', tests: 1, screens: 1 })], []);
  const saved = [{ component: 'web', part: ImportPart.TESTS, timing: Timing.AS_YOU_GO }];
  expect(rowsOf(both, CAPS, saved).map(row => row.timing)).toEqual([Timing.AS_YOU_GO, Timing.SKIP]);
});

it('shows waiting workers and their reasons after the lead has started', () => {
  const s = store.state = emptyState() as State;
  const project = { id: 'p', name: 'Import', repo: 'r', lead: 'lead', kind: 'import', importDiscovery: [] } as Project;
  const run = create(WorkflowRunSchema, { state: WorkflowRunState.OPEN, queue: [{ reason: 'Storage is busy.' }],
    steps: [{ run: { state: WorkflowRunState.OPEN, queue: [{ reason: 'Waiting for memory.' }, { reason: 'Storage is busy.' }] } }] });
  vi.spyOn(workflows, 'useRun').mockReturnValue({ run, ready: true });
  render(h(ImportCenter, { s, project, navigation: importNavigation(s, project, 'discover') }), root);
  const status = root.querySelector('.ic-status')?.textContent;
  expect(status).toContain('3 starts waiting');
  expect(status).toContain('Waiting for memory.');
  expect(status?.match(/Storage is busy/g)).toHaveLength(1);
});
