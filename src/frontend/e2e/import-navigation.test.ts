import { expect, test } from '@playwright/test';
import type { Project } from '../src/types';
import type { SessionScope } from '../src/server/sync';
import { expectImport, takeImport } from '../src/server/import-navigation';

const session = () => ({ isCurrent: () => true }) as SessionScope;
const projects = [{ id: 'other' }, { id: 'import', importRequestId: 'question' }] as Project[];
const repo = '#/r/repo';

test('only the answering window opens the linked import once when its project arrives', () => {
  const owner = session();
  expectImport(owner, 'question', repo);
  expect(takeImport(owner, projects.slice(0, 1), repo)).toBeUndefined();
  expect(takeImport(session(), projects, repo)).toBeUndefined();
  expect(takeImport(owner, projects, repo)).toBe('import');
  expect(takeImport(owner, projects, repo)).toBeUndefined();
});

test('an unrelated project or a late reply after navigation never takes over the screen', () => {
  const owner = session();
  expectImport(owner, 'other-question', repo);
  expect(takeImport(owner, projects, repo)).toBeUndefined();
  expectImport(owner, 'question', repo);
  expect(takeImport(owner, projects, '#/home')).toBeUndefined();
  expect(takeImport(owner, projects, repo)).toBeUndefined();
});
