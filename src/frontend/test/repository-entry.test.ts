import { create } from '@bufbuild/protobuf';
import { RepositorySetupRead as Read, RepositorySetupResponseSchema } from '@lgtm/api/checkouts';
import { expect, it } from 'vitest';
import { repositoryEntry } from '../src/screens/repository-entry';

const head = 'a'.repeat(40);
const missing = { head, branch: 'main', setupRead: Read.MISSING };
const saved = { ...missing, setupRead: Read.VALID, summary: 'A guide.' };
const entry = (data: Parameters<typeof create<typeof RepositorySetupResponseSchema>>[1]) =>
  repositoryEntry(create(RepositorySetupResponseSchema, data));

it('offers a survey only on a confirmed absence, independent of the source inventory', () => {
  expect(entry({ inventory: { ...missing, settings: ['.lgtm/tests.json'], partial: true } }).kind).toBe('import');
  for (const setupRead of [Read.UNSPECIFIED, Read.INVALID, Read.UNSUPPORTED, Read.UNREADABLE, Read.NO_COMMIT, Read.VALID]) {
    expect(entry({ inventory: { ...missing, setupRead } }).kind).toBe('blocked');
  }
  expect(entry({ inventory: { ...missing, branch: '' } }).kind).toBe('blocked');
  expect(entry({ inventory: { ...missing, head: '' } }).kind).toBe('blocked');
  expect(entry({ inventory: missing, state: 'ready', commit: head }).kind).toBe('blocked');
  expect(entry({ inventory: missing, state: 'ready' }).kind).toBe('ready');
});

it('respects an active import, outstanding decision or saved setup', () => {
  expect(entry({ activeImportProjectId: 'one', inventory: missing })).toEqual({ kind: 'active', project: 'one' });
  expect(entry({ inventory: missing, proposalOpen: true }).kind).toBe('blocked');
  expect(entry({ inventory: saved, state: 'committed', commit: head }).kind).toBe('finish');
  expect(entry({ inventory: { ...saved, partial: true } })).toEqual({ kind: 'restore', summary: 'A guide.' });
  expect(entry({ inventory: saved, state: 'ready', commit: head }).kind).toBe('ready');
});
