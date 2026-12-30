import { h, render } from 'preact';
import { expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { RepoView, type AgentShell } from '../src/screens/repo';
import * as checkouts from '../src/server/checkouts';

vi.mock('../src/screens/start-state', () => ({ useStartState: () => ({}) }));

it.each(['files', 'git'])('keeps the repository list visible in the %s shell', (tab) => {
  vi.spyOn(checkouts, 'filesOffered').mockReturnValue(true);
  vi.spyOn(checkouts, 'gitOffered').mockReturnValue(true);
  const s = emptyState();
  s.repos.push({ id: 'repo', name: 'Example', prefix: 'EX', main: 'main', folders: {},
    folderRecords: [{ id: 'folder', runnerId: 'runner', resolvedPath: '/checkout' }] });
  const parts = ['r', 'repo', tab];
  const root = document.createElement('div');
  const shell: AgentShell = ({ list }) => h('div', { 'data-list': String(list) });
  try {
    render(h(RepoView, { s, repoId: 'repo', route: { parts, path: '/' + parts.join('/'), query: new URLSearchParams() }, shell }), root);
    expect(root.querySelector('[data-list]')?.getAttribute('data-list')).toBe('true');
  } finally {
    render(null, root);
    vi.restoreAllMocks();
  }
});
