import { EndImportResponseSchema } from '@lgtm/api/work';
import * as work from '../src/server/work-records';
import * as actions from '../src/actions';
import { create } from '@bufbuild/protobuf';
import { RepositorySetupRead, RepositorySetupResponseSchema } from '@lgtm/api/checkouts';
import { ImportStatus, ProjectSchema } from '@lgtm/api/projects';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { homeTab } from '../src/define';
import { store } from '../src/lib';
import { RepoCenter } from '../src/screens/center';
import { RepositorySetupSettings, useInventory } from '../src/screens/repository-import';
import { StartImportGate } from '../src/screens/start-import';
import { ImportCenter, importNavigation } from '../src/screens/import-center';
import { holdStart, useStartState, waitForRepositoryAgent, type StartState } from '../src/screens/start-state';
import * as checkouts from '../src/server/checkouts';
import * as sync from '../src/server/sync';
import * as records from '../src/server/agent-records';
import type { RepositoryAgent } from '../src/server/agent-records';
import type { Project, Repo, State } from '../src/types';

const root = document.createElement('div');
const previous = store.state;
afterEach(() => {
  render(null, root);
  root.remove();
  store.state = previous;
  vi.useRealTimers();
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
    runnerId: 'laptop', harness: 'claude', subscription: null, model: '', effort: null, permission: '',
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
  const joined = waitForRepositoryAgent(scope, 'shop', 'repo-project', 'new').finally(release);
  const agent = repositoryAgent('old', 'shop');
  store.state.agents.push(agent);
  publish();
  await Promise.resolve();
  expect(holdStart('shop')).toBeUndefined();
  agent.id = 'new';
  publish();
  expect(await joined).toBe(true);
  expect(stop).toHaveBeenCalledTimes(1);
  await waitForRepositoryAgent(scope, 'shop', 'repo-project', 'new');
  expect(stop).toHaveBeenCalledTimes(2);
  const pending = waitForRepositoryAgent(scope, 'shop', 'repo-project', 'later');
  controller.abort();
  await pending;
  expect(stop).toHaveBeenCalledTimes(3);
});

it.each(['archived', 'removed', 'missing', 'missing on refresh', 'timeout'])('releases the first-message lock when the handoff is %s', async outcome => {
  vi.useFakeTimers();
  store.state = emptyState() as State;
  const scope = { isCurrent: () => true, signal: new AbortController().signal } as sync.SessionScope;
  let publish!: () => void;
  const stop = vi.fn();
  vi.spyOn(sync, 'observeWatchUpdates').mockImplementation((_, fn) => { publish = fn; return stop; });
  const snapshot = vi.spyOn(records, 'currentProjectSnapshot').mockReturnValue({ openedAt: 0, version: 1, project: undefined });
  const release = holdStart('shop')!;
  const pending = waitForRepositoryAgent(scope, 'shop', 'repo-project', 'lead').finally(release);
  publish();
  expect(stop).not.toHaveBeenCalled();
  const project = create(ProjectSchema, { id: 'repo-project', leadAgentId: 'lead', archived: outcome === 'archived' });
  if (outcome === 'timeout') vi.advanceTimersByTime(30_000);
  else {
    if (outcome === 'removed') {
      snapshot.mockReturnValue({ openedAt: 0, version: 1, project });
      publish();
      expect(stop).not.toHaveBeenCalled();
    }
    snapshot.mockReturnValue({ openedAt: outcome === 'missing' ? performance.now() + 1 : 0, version: outcome === 'missing on refresh' ? 2 : 1,
      project: outcome === 'archived' ? project : undefined });
    publish();
  }
  expect(stop).toHaveBeenCalledOnce();
  expect(await pending).toBe(false);
  expect(vi.getTimerCount()).toBe(0);
  const again = holdStart('shop')!;
  again();
});

function repositoryPage(repositorySetup: sync.SessionScope['clients']['files']['repositorySetup'], withWidgets = false) {
  const s = emptyState() as State;
  Object.assign(s.server, { repositoryMode: true, agentMode: true });
  const repo: Repo = { id: 'shop', prefix: 'SH', name: 'Shop', main: 'main', folders: { laptop: 'shop' },
    folderRecords: [{ id: 'folder', runnerId: 'laptop', resolvedPath: 'shop' }] };
  const scope = { clients: { files: { repositorySetup } }, signal: new AbortController().signal, isCurrent: () => true } as sync.SessionScope;
  vi.spyOn(sync, 'captureSession').mockReturnValue(scope);
  vi.spyOn(checkouts, 'filesOffered').mockReturnValue(true);
  let state!: StartState;
  let tab: 'center' | 'setup' | 'other' = 'center';
  function Page() {
    state = useStartState(s, repo, tab);
    if (tab === 'setup') return h(RepositorySetupSettings, { s, repo, start: state });
    if (tab === 'other') return null;
    return withWidgets ? h(RepoCenter, { s, repo, start: state }) : h(StartImportGate, { s, repo, state, children: null });
  }
  const draw = () => render(h(Page, {}), root);
  draw();
  return { s, repo, draw, open(next: typeof tab) { tab = next; draw(); }, get state() { return state; } };
}

it('keeps projects and an open request available when an imported checkout is offline and during retry', async () => {
  const commit = 'a'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide' };
  let resume!: () => void;
  const retry = new Promise<void>(resolve => { resume = resolve; });
  const machine = { id: 'laptop', name: 'Laptop', status: 'offline' } as State['machines'][number];
  const scan = vi.fn(async () => {
    if (machine.status === 'offline') throw Error('The checkout machine is offline.');
    await retry;
    return create(RepositorySetupResponseSchema, { inventory, state: 'ready', commit });
  });
  const page = repositoryPage(scan, true);
  const { s, repo } = page;
  store.state = s;
  s.ui = {} as State['ui'];
  s.machines.push(machine);
  s.repos.push(repo);
  s.projects.push({ id: 'search', name: 'Search page', repo: repo.id, lead: 'lead' } as Project);
  s.agents.push({ ...repositoryAgent('lead', repo.id), role: 'project-lead', project: 'search' });
  s.requests.push({ id: 'question', agent: 'lead', project: 'search', kind: 'question', title: 'Which filters?', status: 'open', createdAt: Date.now() });
  page.draw();
  const checkWidgets = () => {
    expect(root.querySelector('[aria-label="Projects"] a')?.textContent).toBe('Search page');
    expect(root.querySelector('[aria-label="Open requests"] a[href]')?.textContent).toContain('Which filters?');
    expect(root.textContent).not.toMatch(/Start importing|Use saved setup/);
  };
  await vi.waitFor(() => expect(root.querySelector('[data-start-import] [role=alert]')?.textContent).toContain('offline'));
  checkWidgets();
  const grid = root.querySelector('.cc-grid');
  machine.status = 'online';
  root.querySelector<HTMLButtonElement>('[data-start-import] button')!.click();
  await vi.waitFor(() => expect(scan).toHaveBeenCalledTimes(2));
  expect(root.querySelector('.cc-grid')).toBe(grid);
  checkWidgets();
  resume();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('imported'));
  expect(root.querySelector('[data-start-import]')).toBeNull();
  checkWidgets();
  // Let the grid finish clearing edit mode before the shared store is restored.
  page.open('other');
  await vi.waitFor(() => expect(s.ui.ccEdit).toBe(false));
});

it('keeps a setup-only read out of Settings during and after a failed full read', async () => {
  const commit = 'a'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide' };
  let fail!: () => void;
  const full = new Promise<never>((_, reject) => { fail = () => reject(Error('Full read failed.')); });
  const read = vi.fn(async ({ setupOnly }: { setupOnly?: boolean }) => setupOnly
    ? create(RepositorySetupResponseSchema, { state: 'ready', commit, inventory }) : full);
  const page = repositoryPage(read);
  await vi.waitFor(() => expect(page.state.view.kind).toBe('imported'));
  page.open('setup');
  await vi.waitFor(() => expect(read).toHaveBeenCalledTimes(2));
  expect(root.textContent).toContain('Reading saved setup');
  expect(root.textContent).not.toContain('0 source files');
  expect(page.state.scan.data).toBeUndefined();
  page.draw();
  fail();
  await vi.waitFor(() => expect(root.textContent).toContain('Full read failed.'));
  expect(root.textContent).not.toContain('0 source files');
  expect(page.state.scan.data).toBeUndefined();
  expect(root.querySelector('button')?.textContent).toBe('Retry scan');
});

it('keeps a setup-only read from another tab out of the start panel until the full inventory arrives', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  let finish!: () => void;
  const full = new Promise<void>(resolve => { finish = resolve; });
  const page = repositoryPage(async ({ setupOnly }) => {
    if (setupOnly) return create(RepositorySetupResponseSchema, { directImport: true, inventory });
    await full;
    return create(RepositorySetupResponseSchema, { directImport: true, inventory: { ...inventory, files: 42 }, importLeadHarnesses: ['codex'] });
  });
  page.s.machines.push({ id: 'laptop', status: 'online', harnesses: { codex: '1' } } as State['machines'][number]);
  page.open('other');
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
  page.open('center');
  page.draw();
  expect(root.querySelector('[data-start-import]')).toBeNull();
  expect(root.textContent).toContain('Reading the repository');
  finish();
  await vi.waitFor(() => expect(root.textContent).toContain('42 files'));
  expect(root.querySelector<HTMLSelectElement>('[data-import-lead] select')?.value).toBe('codex');
  expect(root.querySelector('button')?.disabled).toBe(false);
});

it('withholds restore after a failed full scan until a fresh inventory confirms the saved setup', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide' };
  let fail = true;
  const scan = vi.fn(async ({ setupOnly }: { setupOnly?: boolean }) => {
    if (!setupOnly && fail) throw Error('The checkout disconnected.');
    return create(RepositorySetupResponseSchema, { inventory });
  });
  const page = repositoryPage(scan);
  await vi.waitFor(() => expect(page.state.view.kind).toBe('failed'));
  expect(root.textContent).not.toMatch(/Start importing|Use saved setup/);
  fail = false;
  root.querySelector('button')!.click();
  await vi.waitFor(() => expect(root.querySelector('button')?.textContent).toBe('Use saved setup'));
  expect(scan.mock.calls.map(([request]) => request.setupOnly)).toEqual([true, false, false]);
});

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
  expect(root.textContent).not.toMatch(/Start importing|Use saved setup/);
  expect(repositorySetup.mock.calls.map(([request]) => request.setupOnly)).toEqual([true, false]);
  fail = false;
  page.state.scan.refresh();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
  expect(root.querySelector('button')?.textContent).toContain('Start importing');
  activeImportProjectId = 'project';
  const project = { id: activeImportProjectId, repo: page.repo.id, kind: 'import', importRequestId: 'request' } as Project;
  page.s.projects.push(project);
  page.draw();
  await vi.waitFor(() => expect(page.state.view).toEqual({ kind: 'importing', project: 'project' }));
  project.archived = true;
  activeImportProjectId = '';
  page.draw();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
});

it('refreshes the displayed checkout when the import phase, status or project changes', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  const read = vi.fn(async () => create(RepositorySetupResponseSchema, { directImport: true, inventory }));
  const page = repositoryPage(read);
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
  const project = { id: 'first', repo: page.repo.id, kind: 'import', importRequestId: 'request' } as Project;
  const phase = vi.spyOn(work, 'projectStage');
  page.s.projects.push(project);
  for (const change of [
    () => phase.mockReturnValue({ phaseId: 'define' } as work.ProjectStage),
    () => phase.mockReturnValue({ phaseId: 'execute' } as work.ProjectStage),
    () => { project.importStatus = ImportStatus.COMPLETE; },
    () => { project.id = 'second'; },
  ]) {
    const before = read.mock.calls.length;
    change();
    page.draw();
    expect(page.state.view.kind).toBe('new');
    expect(page.state.scan.loading).toBe(true);
    await vi.waitFor(() => expect(page.state.scan.loading).toBe(false));
    expect(read).toHaveBeenCalledTimes(before + 1);
  }
});

it('keeps a failed full scan across tabs until the checkout changes', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  const scan = vi.fn(async ({ setupOnly, checkout }: { setupOnly?: boolean; checkout?: { place?: { value?: unknown } } }) => {
    if (!setupOnly && checkout?.place?.value === 'folder') throw Error('The full scan failed.');
    return create(RepositorySetupResponseSchema, { directImport: true, inventory });
  });
  const page = repositoryPage(scan);
  await vi.waitFor(() => expect(page.state.view.kind).toBe('failed'));
  page.open('other');
  expect(page.state.view).toEqual({ kind: 'failed', reason: 'The full scan failed.' });
  page.open('center');
  expect(page.state.view.kind).toBe('failed');
  expect(scan).toHaveBeenCalledTimes(2);
  page.repo.folderRecords = [{ id: 'replacement', runnerId: 'laptop', resolvedPath: 'other' }];
  page.draw();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
});

it.each(['archived', 'complete'])('offers a selected import in Settings when the previous import is %s', async status => {
  const commit = 'd'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide', targetedImport: true };
  const page = repositoryPage(async () => create(RepositorySetupResponseSchema, { directImport: true, inventory, state: 'ready', commit }));
  const project = { id: 'import', repo: page.repo.id, kind: 'import', importRequestId: 'request' } as Project;
  page.s.projects.push(project);
  page.open('setup');
  await vi.waitFor(() => expect(root.textContent).toContain('Repository setup saved'));
  expect(root.querySelector('fieldset')).toBeNull();
  if (status === 'archived') project.archived = true;
  else project.importStatus = ImportStatus.COMPLETE;
  page.draw();
  await vi.waitFor(() => expect(root.querySelector<HTMLFieldSetElement>('fieldset')?.disabled).toBe(false));
});

it('keeps the selected parts and pending action while Settings rechecks the same checkout', async () => {
  const commit = 'c'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide', targetedImport: true };
  let resume!: () => void;
  let finish!: () => void;
  const action = new Promise<void>(resolve => { finish = resolve; });
  let scan: Promise<void> | undefined;
  const page = repositoryPage(async request => {
    if (request.action) await action;
    else await scan;
    return create(RepositorySetupResponseSchema, { directImport: true, inventory, state: 'ready', commit });
  });
  const agent = repositoryAgent('lead', page.repo.id);
  agent.state = 'idle';
  page.s.agents.push(agent);
  page.open('setup');
  document.body.append(root);
  const part = () => root.querySelector<HTMLInputElement>('input[type=checkbox]');
  const start = () => root.querySelector<HTMLButtonElement>('fieldset button');
  await vi.waitFor(() => expect(part()).toBeTruthy());
  part()!.click();
  await vi.waitFor(() => expect(start()?.disabled).toBe(false));
  agent.state = 'working';
  page.draw();
  await vi.waitFor(() => expect(page.state.scan.loading).toBe(false));
  expect(part()?.checked).toBe(true);
  scan = new Promise<void>(resolve => { resume = resolve; });
  agent.state = 'idle';
  page.draw();
  expect(part()?.checked).toBe(true);
  expect(start()?.disabled).toBe(true);
  resume();
  await vi.waitFor(() => expect(start()?.disabled).toBe(false));
  start()!.click();
  await vi.waitFor(() => expect(start()?.textContent).toBe('Working…'));
  expect(holdStart(page.repo.id)).toBeUndefined();
  page.state.scan.refresh();
  page.draw();
  expect(page.state.scan.loading).toBe(true);
  await vi.waitFor(() => expect(page.state.scan.loading).toBe(false));
  expect(start()?.textContent).toBe('Working…');
  expect(part()?.checked).toBe(true);
  finish();
  await vi.waitFor(() => expect(start()?.disabled).toBe(false));
});

it('reads once after work, queues a later turn and keeps the start panel until the latest answer', async () => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.MISSING };
  const pending: (() => void)[] = [];
  const read = vi.fn(async ({ setupOnly }: { setupOnly?: boolean }) => {
    const head = inventory.head;
    if (head !== 'a'.repeat(40)) await new Promise<void>(resolve => pending.push(resolve));
    return create(RepositorySetupResponseSchema, { directImport: true, inventory: { ...inventory, head } });
  });
  const page = repositoryPage(read);
  await vi.waitFor(() => expect(page.state.view.kind).toBe('new'));
  const panel = root.querySelector('[data-start-import]');
  const agent = repositoryAgent('lead', page.repo.id);
  page.s.agents.push(agent);
  for (const state of ['starting', 'working', 'waiting'] as const) {
    agent.state = state;
    page.draw();
    expect(page.state.scan.loading).toBe(false);
    expect(root.querySelector('button')?.disabled).toBe(true);
  }
  inventory.head = 'b'.repeat(40);
  agent.state = 'idle';
  page.draw();
  await vi.waitFor(() => expect(pending).toHaveLength(1));
  expect(read.mock.calls.map(([request]) => request.setupOnly)).toEqual([true, false, false]);
  expect(root.querySelector('[data-start-import]')).toBe(panel);
  expect(root.textContent).toContain('aaaaaaaa');
  expect(root.querySelector('button')?.disabled).toBe(true);
  agent.state = 'working';
  page.draw();
  inventory.head = 'c'.repeat(40);
  agent.state = 'idle';
  page.draw();
  page.draw();
  expect(read).toHaveBeenCalledTimes(3);
  pending.shift()!();
  await vi.waitFor(() => expect(pending).toHaveLength(1));
  expect(root.querySelector('button')?.disabled).toBe(true);
  pending.shift()!();
  await vi.waitFor(() => expect(root.textContent).toContain('cccccccc'));
  expect(root.querySelector('button')?.disabled).toBe(false);
  expect(read).toHaveBeenCalledTimes(4);
});

it.each(['center', 'setup'] as const)('keeps a saved setup visible but prevents writes after a failed refresh in %s', async tab => {
  const inventory = { head: 'a'.repeat(40), branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide' };
  let fail = false;
  const read = vi.fn(async () => {
    if (fail) throw Error('Read interrupted.');
    return create(RepositorySetupResponseSchema, { inventory, approvedTriggers: [{ trigger: { event: 'studio:task_completed', workflow: 'test' } }] });
  });
  const page = repositoryPage(read);
  page.open(tab);
  const button = (name: string) => Array.from(root.querySelectorAll('button')).find(x => x.textContent === name);
  await vi.waitFor(() => expect(button('Use saved setup')?.disabled).toBe(false));
  fail = true;
  page.state.scan.refresh();
  await vi.waitFor(() => expect(root.textContent).toContain('Read interrupted.'));
  expect(button('Use saved setup')?.disabled).toBe(true);
  expect(button('Withdraw trigger')?.disabled).toBe(true);
  fail = false;
  button(tab === 'center' ? 'Retry the scan' : 'Retry scan')!.click();
  await vi.waitFor(() => expect(button('Use saved setup')?.disabled).toBe(false));
  expect(button('Withdraw trigger')?.disabled).toBe(false);
});

it('exposes only current inventory to the workflow trigger editor', async () => {
  const read = vi.fn(async () => create(RepositorySetupResponseSchema, { mainCheckout: true }));
  repositoryPage(read);
  let scan!: ReturnType<typeof useInventory>;
  function Editor({ revision }: { revision: string }) {
    scan = useInventory('folder', true, revision);
    return null;
  }
  render(h(Editor, { revision: '1' }), root);
  await vi.waitFor(() => expect(scan.data?.mainCheckout).toBe(true));
  read.mockRejectedValueOnce(Error('Read interrupted.'));
  render(h(Editor, { revision: '2' }), root);
  expect(scan.data).toBeUndefined();
  await vi.waitFor(() => expect(scan.error).toBe('Read interrupted.'));
  expect(scan.data).toBeUndefined();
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
  expect(page.state.view.kind).toBe('new');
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

it.each([ImportStatus.PARTIAL, ImportStatus.NEEDS_REFRESH])('restarts import %s from the Command center with the original choices', async status => {
  const commit = 'a'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide', localImportDelivery: true };
  let activeImportProjectId = '';
  const previousHash = location.hash;
  try {
    const page = repositoryPage(async request => {
      if (request.action === 'start_import') {
        expect(request.mergeLocalImport).toBeFalsy();
        activeImportProjectId = request.resumeImportProjectId ?? '';
      }
      return create(RepositorySetupResponseSchema, { inventory, state: 'ready', commit, activeImportProjectId,
        resumableImportProjectId: activeImportProjectId ? '' : 'prior' });
    });
    page.s.projects.push({ id: 'prior', repo: page.repo.id, kind: 'import', importRequestId: 'request', importStatus: status } as Project);
    page.draw();
    await vi.waitFor(() => expect(root.querySelector('button')?.textContent).toContain('Start importing'));
    root.querySelector('button')!.click();
    await vi.waitFor(() => expect(location.hash).toBe('#/p/prior/center'));
  } finally {
    location.hash = previousHash;
  }
});

it('opens an import in the Import center during Define', () => {
  const s = emptyState() as State;
  const project = { stage: 'Define' } as Project;
  expect(homeTab(s, project)).toBe('end-result');
  expect(homeTab(s, { ...project, importRequestId: 'request' })).toBe('end-result');
  expect(homeTab(s, { ...project, kind: 'import' })).toBe('center');
});

it('shows the server remainder before ending the displayed import session', async () => {
  const s = emptyState() as State;
  store.state = s;
  const project = { id: 'import', kind: 'import', repo: 'shop', importStatus: ImportStatus.IN_PROGRESS } as Project;
  s.projects.push(project);
  const dialog = vi.spyOn(actions, 'confirm').mockImplementation(() => {});
  const end = vi.spyOn(work, 'endImport').mockResolvedValue(create(EndImportResponseSchema, {
    confirmation: 'current', architecture: true, delivery: true, tests: ['api'], interfaces: ['web'], assignments: ['Guide'],
  }));
  const draw = () => render(h(ImportCenter, { s, project, navigation: importNavigation(s, project, 'discover') }), root);
  draw();
  const button = () => Array.from(root.querySelectorAll('button')).find(b => b.textContent === 'End import');
  expect(button()).toBeDefined();
  vi.spyOn(sync, 'captureSession').mockReturnValue({ isCurrent: () => true } as sync.SessionScope);
  button()!.click();
  await vi.waitFor(() => expect(dialog).toHaveBeenCalledOnce());
  expect(end).toHaveBeenCalledOnce();
  const options = dialog.mock.calls[0][0];
  expect(options.lost).toEqual(['Architecture', 'Guide', 'User interface · web', 'Tests · api', 'Verification and delivery']);
  await options.onConfirm();
  expect(end).toHaveBeenLastCalledWith('import', 'current');
  vi.restoreAllMocks();
  project.importEndRequested = true;
  draw();
  expect(root.querySelector('.ic-status')?.textContent).toBe('Waiting for the import report');
  expect(button()).toBeDefined();
  project.importEndRequested = false;
  project.importStatus = ImportStatus.PARTIAL;
  draw();
  expect(button()).toBeUndefined();
});

it('applies a committed setup from any page and scans again when the server changes the repository', async () => {
  const head = 'a'.repeat(40);
  const inventory = { head, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'Guide' };
  let setupProblem = 'The drawing is not readable.';
  const scan = vi.fn(async () => create(RepositorySetupResponseSchema, setupProblem ? { inventory, setupProblem } : { inventory, state: 'ready', commit: head }));
  const page = repositoryPage(scan as never);
  page.open('other');
  page.s.agents.push(repositoryAgent('agent', 'shop'));
  page.repo.agent = 'agent';
  await vi.waitFor(() => expect(page.state.view.kind).toBe('restore'));
  page.open('center');
  await vi.waitFor(() => expect(root.querySelector('[role=alert]')?.textContent).toContain(setupProblem));
  page.open('setup');
  await vi.waitFor(() => expect(root.querySelector('[role=alert]')?.textContent).toContain(setupProblem));

  setupProblem = '';
  const reads = scan.mock.calls.length;
  page.repo.records = 2;
  page.draw();
  await vi.waitFor(() => expect(page.state.view.kind).toBe('imported'));
  expect(scan.mock.calls.length).toBe(reads + 1);
  expect(root.querySelector('[role=alert]')).toBeNull();
});

it('offers the saved setup in Settings when Studio left it to the owner', async () => {
  const commit = 'd'.repeat(40);
  const inventory = { head: commit, branch: 'main', setupRead: RepositorySetupRead.VALID, summary: 'New guide' };
  const page = repositoryPage(async () => create(RepositorySetupResponseSchema, { inventory, state: 'ready', commit, summary: 'Old guide', savedSetupDiffers: true }));
  page.open('setup');
  await vi.waitFor(() => expect([...root.querySelectorAll('button')].some(b => b.textContent === 'Use saved setup')).toBe(true));
  page.open('center');
  expect(page.state.view.kind).toBe('imported');
});

it('reads the setup when Design is the first page of a repository that has an agent', async () => {
  const scan = vi.fn(async () => create(RepositorySetupResponseSchema, { inventory: { head: 'a'.repeat(40) } }));
  vi.spyOn(records, 'repositoryAgentOf').mockReturnValue(repositoryAgent('agent', 'shop'));
  vi.spyOn(records, 'placeOf').mockReturnValue({ runnerId: 'laptop' } as never);
  const page = repositoryPage(scan as never);
  render(null, root);
  scan.mockClear();
  page.open('other');
  await vi.waitFor(() => expect(scan).toHaveBeenCalledTimes(1));
});
