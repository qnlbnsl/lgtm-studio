import { create } from '@bufbuild/protobuf';
import { MockupStateSchema } from '@lgtm/api/mockups';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { App } from '../src/app';
import { emptyState } from '../src/data';
import { store } from '../src/lib';
import * as mockups from '../src/server/mockups';
import type { Agent, Project } from '../src/types';

const root = document.createElement('div');
const previous = store.state;
const original = location.href;

afterEach(() => {
  render(null, root);
  history.replaceState(null, '', original);
  store.state = previous;
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function navigation(path: string, importing = false, drawn = false) {
  vi.stubGlobal('matchMedia', () => ({ matches: false, addEventListener() {}, removeEventListener() {} }));
  const s = store.state = emptyState();
  s.session.status = 'in';
  s.prefs.panelOpen = false;
  s.repos.push({ id: 'shop', name: 'Shop', prefix: 'SH', main: 'main', folders: {},
    folderRecords: [{ id: 'folder', runnerId: 'runner', resolvedPath: '/checkout' }] });
  s.projects.push({ id: 'orders', repo: 'shop', lead: 'lead', name: 'Orders', stage: 'Define',
    kind: importing ? 'import' : 'project' } as Project);
  s.agents.push({ id: 'lead', name: 'Lead', project: 'orders', role: 'project-lead', state: 'idle' } as Agent);
  if (importing) {
    vi.spyOn(mockups, 'mockupsOffered').mockReturnValue(true);
    vi.spyOn(mockups, 'useMockups').mockReturnValue({
      value: create(MockupStateSchema, { screens: drawn ? [{}] : [] }),
      pending: false, error: undefined, frameVersion: 0, refresh: vi.fn(),
    });
  }
  history.replaceState(null, '', '#' + path);
  render(h(App, {}), root);
  return [...root.querySelectorAll<HTMLAnchorElement>('.tabrow .tab')];
}

it.each([
  ['/r/shop', '', 'center'],
  ['/p/orders', '/files', 'files'],
  ['/p/orders', '/design', 'design'],
])('puts Design first without changing the current page at %s%s', (base, path, current) => {
  const tabs = navigation(base + path);
  expect(tabs.slice(0, 3).map(tab => tab.hash)).toEqual(['design', 'center', 'board'].map(id => `#${base}/${id}`));
  expect(tabs.find(tab => tab.hasAttribute('aria-current'))?.hash).toBe(`#${base}/${current}`);
});

it.each([false, true])('keeps import navigation scoped to recorded screens (drawn = %s)', drawn => {
  const links = navigation('/p/orders/files', true, drawn).map(tab => tab.hash);
  expect(links[0]).toBe(drawn ? '#/p/orders/design' : '#/p/orders/center');
  expect(links.includes('#/p/orders/design')).toBe(drawn);
  expect(links).toContain('#/p/orders/design/architecture');
});
