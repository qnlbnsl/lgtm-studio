import { create } from '@bufbuild/protobuf';
import { RepositorySetupRead, RepositorySetupResponseSchema } from '@lgtm/api/checkouts';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { homeTab } from '../src/define';
import { store } from '../src/lib';
import { StartImportGate } from '../src/screens/start-import';
import { holdStart, useStartState, waitForRepositoryAgent, type StartState } from '../src/screens/start-state';
import * as checkouts from '../src/server/checkouts';
import * as sync from '../src/server/sync';
import type { RepositoryAgent } from '../src/server/agent-records';
import type { Project, Repo, State } from '../src/types';

const root = document.createElement('div');
const previous = store.state;
afterEach(() => {
  render(null, root);
  store.state = previous;
  vi.restoreAllMocks();
});

it('only the current start can release a repository', () => {
  const first = holdStart('shop')!;
  expect(holdStart('shop')).toBeUndefined();
  first();
  const second = holdStart('shop')!;
  first();
  expect(holdStart('shop')).toBeUndefined();
  second();
  const third = holdStart('shop')!;
  third();
});

function repositoryAgent(id: string, repo: string): RepositoryAgent {
  return {
    id, repo, role: 'repository-agent', project: 'repo-project', team: null, name: 'Repository agent',
    clientId: 'laptop', harness: 'claude', subscription: null, model: '', effort: null, permission: '',
    state: 'working', activity: '', task: null, context: 0, turns: 0, tokens: 0, workState: 'working', startedAt: 0,
  };
}

it('keeps the start through the watch handoff and stops watching when the session ends', async () => {
  store.state = emptyState() as State;
  const controller = new AbortController();
  const scope = { isCurrent: () => !controller.signal.aborted, signal: controller.signal } as sync.SessionScope;
  let publish!: () => void;
  const stop = vi.fn();
  vi.spyOn(sync, 'observeWatchUpdates').mockImplementation((_, fn) => { publish = fn; return stop; });
  const release = holdStart('shop')!;
  const joined = waitForRepositoryAgent(scope, 'shop', 'new').finally(release);
  const agent = repositoryAgent('old', 'shop');
  store.state.agents.push(agent);
  publish();
  await Promise.resolve();
  expect(holdStart('shop')).toBeUndefined();
  agent.id = 'new';
  publish();
  await joined;
  expect(stop).toHaveBeenCalledTimes(1);
  await waitForRepositoryAgent(scope, 'shop', 'new');
  expect(stop).toHaveBeenCalledTimes(2);
  const pending = waitForRepositoryAgent(scope, 'shop', 'later');
  controller.abort();
  await pending;
  expect(stop).toHaveBeenCalledTimes(3);
});

function repositoryPage(repositorySetup: sync.SessionScope['clients']['files']['repositorySetup']) {
  const s = emptyState() as State;
  Object.assign(s.server, { repositoryMode: true, agentMode: true });
  const repo: Repo = { id: 'shop', prefix: 'SH', name: 'Shop', main: 'main', folders: { laptop: 'shop' },
    folderRecords: [{ id: 'folder', clientId: 'laptop', resolvedPath: 'shop' }] };
  const scope = { clients: { files: { repositorySetup } }, signal: new AbortController().signal, isCurrent: () => true } as sync.SessionScope;
  vi.spyOn(sync, 'captureSession').mockReturnValue(scope);
  vi.spyOn(checkouts, 'filesOffered').mockReturnValue(true);
  let state!: StartState;
  function Page() {
    state = useStartState(s, repo, 'center');
    return h(StartImportGate, { s, repo, state, children: null });
  }
  const draw = () => render(h(Page, {}), root);
  draw();
  return { s, repo, draw, get state() { return state; } };
}

it('shares the full scan failure and follows the watched import through archive', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  let fail = true;
  let activeImportProjectId = '';
  const repositorySetup = vi.fn(async ({ setupOnly }: { setupOnly?: boolean }) => {
    if (!setupOnly && fail) throw Error('Scan interrupted.');
    return create(RepositorySetupResponseSchema, { directImport: true, activeImportProjectId, inventory });
  });
  const page = repositoryPage(repositorySetup);
  await vi.waitFor(() => expect(page.state.view).toEqual({ kind: 'failed', reason: 'Scan interrupted.' }));
  expect(repositorySetup.mock.calls.map(([request]) => request.setupOnly)).toEqual([true, false]);
  fail = false;
  page.state.scan.refresh();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
  activeImportProjectId = 'project';
  const project = { id: activeImportProjectId, repo: page.repo.id, importRequestId: 'request' } as Project;
  page.s.projects.push(project);
  page.draw();
  await vi.waitFor(() => expect(page.state.view).toEqual({ kind: 'importing', project: 'project' }));
  project.archived = true;
  activeImportProjectId = '';
  page.draw();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
});

it('uses the watched idle state even if a new scan still reports a busy agent', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  const page = repositoryPage(async () => create(RepositorySetupResponseSchema, { directImport: true, agentState: 'working', inventory }));
  const agent = repositoryAgent('agent', page.repo.id);
  page.s.agents.push(agent);
  page.draw();
  await vi.waitFor(() => expect(root.querySelector('button')?.disabled).toBe(true));
  agent.state = 'idle';
  page.draw();
  expect(page.state.view.kind).toBe('loading');
  await vi.waitFor(() => expect(root.querySelector('button')?.disabled).toBe(false));
});

it('releases the start and refreshes the repository even when the reply opens the project', async () => {
  const inventory = { head: 'b'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  let finish!: () => void;
  const started = new Promise<void>(resolve => { finish = resolve; });
  let activeImportProjectId = '';
  const repositorySetup = async ({ action }: { action?: string }) => {
    if (action === 'start_import') {
      await started;
      activeImportProjectId = 'import-project';
    }
    return create(RepositorySetupResponseSchema, { directImport: true, activeImportProjectId, inventory });
  };
  const previousHash = location.hash;
  try {
    const page = repositoryPage(repositorySetup);
    await vi.waitFor(() => expect(root.querySelector('button')?.textContent).toContain('Start importing'));
    root.querySelector('button')!.click();
    await vi.waitFor(() => expect(page.state.held).toBe(true));
    finish();
    await vi.waitFor(() => expect(page.state.view).toEqual({ kind: 'importing', project: 'import-project' }));
    expect(location.hash).toBe('#/p/import-project/center');
    expect(page.state.held).toBe(false);
    const release = holdStart(page.repo.id)!;
    release();
  } finally {
    location.hash = previousHash;
  }
});

it('opens a sample import in the Command center during Define', () => {
  const s = emptyState() as State;
  s.server.sample = true;
  const project = { stage: 'Define' } as Project;
  expect(homeTab(s, project)).toBe('end-result');
  expect(homeTab(s, { ...project, importRequestId: 'request' })).toBe('center');
});
