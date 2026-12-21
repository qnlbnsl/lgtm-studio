import { create } from '@bufbuild/protobuf';
import { ArchitectureBoardSchema, ArchitectureStateSchema, type ArchitectureState } from '@lgtm/api/architecture';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { ExtrasStep } from '../src/screens/import-center/extras';
import { ProductsMap, useProductsGraph } from '../src/screens/import-center/products-map';
import { cardHoldsPath } from '../src/screens/import-center/products-paths';
import * as architecture from '../src/server/architecture';
import * as sync from '../src/server/sync';
import type { Project, State } from '../src/types';

const root = document.createElement('div');
afterEach(() => {
  render(null, root);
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
    const graph = useProductsGraph('repo', paths, false, jobId, 'Shop');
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
