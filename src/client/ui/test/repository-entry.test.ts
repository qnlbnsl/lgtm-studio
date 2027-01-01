import { create } from '@bufbuild/protobuf';
import { RepositorySetupRead as Read, RepositorySetupResponseSchema } from '@lgtm/api/checkouts';
import { expect, it } from 'vitest';
import { repositoryEntry, startView } from '../src/screens/repository-entry';

const head = 'a'.repeat(40);
const missing = { head, branch: 'main', setupRead: Read.MISSING };
const saved = { ...missing, setupRead: Read.VALID, summary: 'A guide.' };
const entry = (data: Parameters<typeof create<typeof RepositorySetupResponseSchema>>[1]) =>
  repositoryEntry(create(RepositorySetupResponseSchema, data));

it('offers an import only on a confirmed absence, independent of the source inventory', () => {
  expect(entry({ inventory: { ...missing, settings: ['.lgtm/tests.json'], partial: true }, directImport: true }).kind).toBe('import');
  expect(entry({ inventory: missing }).kind).toBe('blocked');
  for (const setupRead of [Read.UNSPECIFIED, Read.INVALID, Read.UNSUPPORTED, Read.UNREADABLE, Read.NO_COMMIT, Read.VALID]) {
    expect(entry({ inventory: { ...missing, setupRead } }).kind).toBe('blocked');
  }
  expect(entry({ inventory: { ...missing, branch: '' } }).kind).toBe('blocked');
  expect(entry({ inventory: { ...missing, head: '' } }).kind).toBe('blocked');
  expect(entry({ inventory: missing, state: 'ready', commit: head }).kind).toBe('blocked');
  const reset = { inventory: missing, state: 'ready', commit: head, mainCheckout: true, directImport: true };
  expect(entry(reset).kind).toBe('import');
  expect(entry({ ...reset, mainCheckout: false }).kind).toBe('blocked');
  expect(entry({ ...reset, inventory: { ...missing, changed: true } }).kind).toBe('blocked');
  expect(entry({ inventory: missing, state: 'ready' }).kind).toBe('ready');
});

it('respects an active import or saved setup', () => {
  expect(entry({ activeImportProjectId: 'one', inventory: missing })).toEqual({ kind: 'importing', project: 'one' });
  expect(entry({ inventory: saved, state: 'committed', commit: head }).kind).toBe('finish');
  expect(entry({ inventory: { ...saved, partial: true } })).toEqual({ kind: 'restore', summary: 'A guide.' });
  expect(entry({ inventory: saved, state: 'ready', commit: head }).kind).toBe('ready');
});

it('reads an import that is recorded without a project as importing, never as new', () => {
  expect(entry({ inventory: missing, state: 'importing', directImport: true })).toEqual({ kind: 'importing', project: '' });
});

it('keeps loading, failed, restorable, importing and imported scans apart', () => {
  const data = (value: Parameters<typeof entry>[0]) => create(RepositorySetupResponseSchema, value);
  expect(startView({ loading: true }).kind).toBe('loading');
  expect(startView({ loading: false, error: 'No answer.' })).toEqual({ kind: 'failed', reason: 'No answer.' });
  expect(startView({ loading: false }).kind).toBe('failed');
  expect(startView({ loading: false, data: data({ inventory: { ...missing, head: '' } }) }).kind).toBe('failed');
  expect(startView({ loading: false, data: data({ inventory: missing, directImport: true }) }).kind).toBe('new');
  expect(startView({ loading: false, data: data({ inventory: saved }) }).kind).toBe('restore');
  expect(startView({ loading: false, data: data({ inventory: missing, state: 'importing' }) })).toEqual({ kind: 'importing', project: '' });
  expect(startView({ loading: false, data: data({ inventory: saved, state: 'ready', commit: head }) }).kind).toBe('imported');
  const imported = data({ inventory: saved, state: 'ready', commit: head });
  expect(startView({ loading: true, data: imported }).kind).toBe('imported');
  expect(startView({ loading: false, error: 'No answer.', data: imported }).kind).toBe('imported');
});

it('offers Start importing for remaining work even after the repository is ready', () => {
  for (const inventory of [missing, saved]) {
    const data = create(RepositorySetupResponseSchema, { inventory, state: 'ready', resumableImportProjectId: 'first' });
    expect(startView({ loading: false, data }).kind).toBe('resume');
    data.activeImportProjectId = 'first';
    expect(startView({ loading: false, data })).toEqual({ kind: 'importing', project: 'first' });
  }
});
