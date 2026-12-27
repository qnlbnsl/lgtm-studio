import { create, fromJson } from '@bufbuild/protobuf';
import { ArchitectureBoardSchema, ArchitectureStateSchema, type ArchitectureState } from '@lgtm/api/architecture';
import { ArchitectureComponentSchema, ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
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
    extras: { cells, suites: ['web'], agents: 4 },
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
  expect(finish).toHaveBeenCalledWith('p', { cells, suites: [], agents: 4 }, 'shown', false);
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
