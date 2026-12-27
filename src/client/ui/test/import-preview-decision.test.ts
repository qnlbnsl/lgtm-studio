import { create } from '@bufbuild/protobuf';
import { ImportPart } from '@lgtm/api/checkouts';
import { ImportExtraChoice_Timing as Timing } from '@lgtm/api/projects';
import { FinishImportExtrasResponseSchema, GetImportExtrasInventoryResponseSchema } from '@lgtm/api/requests';
import { h, render } from 'preact';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { ExtrasStep } from '../src/screens/import-center/extras';
import { PreviewDecision, interfaceLater, refusedCells } from '../src/screens/import-center/preview-decision';
import { scopeWork } from '../src/screens/import-center/progress-scope';
import * as settings from '../src/server/settings';
import type { Project } from '../src/types';

const root = document.createElement('div');
document.body.append(root);
afterEach(() => { render(null, root); vi.restoreAllMocks(); });

const cells = [
  { component: 'web', part: ImportPart.TESTS, timing: Timing.NOW },
  { component: 'web', part: ImportPart.INTERFACE, timing: Timing.NOW },
  { component: 'admin', part: ImportPart.INTERFACE, timing: Timing.SKIP },
];
const project = { id: 'p', repo: 'r', lead: 'lead', kind: 'import', importExtras: { cells, suites: ['unit'] } } as unknown as Project;
const leftOut = [{ kind: 'interface', label: 'web' }, { kind: 'product', label: 'Old site' }];

it('keeps a blocked frame visible without deferring its interface or asking for a decision', () => {
  const frame = { kind: 'frame', label: 'web · /design · Plan', answer: 'Studio blocked frame 2.' };
  const { rows, leftOut } = scopeWork([], {
    cells: [{ kind: 'interface', component: 'web', timing: Timing.NOW }], estimates: [], parts: [], leftOut: [frame],
  });
  expect(leftOut).toEqual([frame]);
  expect(rows.map(row => row.component)).toEqual(['web']);
  expect(refusedCells(project, leftOut)).toEqual([]);
});

it('offers the decision only for refused cells that are still on Now', () => {
  expect(refusedCells(project, leftOut)).toEqual([cells[1]]);
  expect(refusedCells(project, [])).toEqual([]);
  expect(refusedCells({ importExtras: interfaceLater(project.importExtras!) }, leftOut)).toEqual([]);
});

it('moves the refused interface to later and keeps the other choices', async () => {
  const later = interfaceLater(project.importExtras!);
  const finish = vi.spyOn(settings, 'finishImportExtras').mockResolvedValue(create(FinishImportExtrasResponseSchema, { extras: later }));
  render(h(PreviewDecision, { s: emptyState(), project, cells: [cells[1]] as never, selecting: false }), root);
  expect(root.textContent).toContain('web');
  expect(root.querySelector('a')?.getAttribute('href')).toContain('/p/p/center/extras');
  root.querySelector('button')!.click();
  await vi.waitFor(() => expect(finish).toHaveBeenCalledWith('p', later, '', true));
  expect(later.cells.map(c => c.timing)).toEqual([Timing.NOW, Timing.AS_YOU_GO, Timing.SKIP]);
});

it('opens only the interface choices of the saved selection again', async () => {
  vi.spyOn(settings, 'importExtrasInventory').mockResolvedValue(create(GetImportExtrasInventoryResponseSchema, {
    componentPaths: ['web', 'admin'], allowedParts: [ImportPart.TESTS, ImportPart.INTERFACE],
    inventory: { components: [{ name: 'web', tests: 2, screens: 3 }, { name: 'admin', screens: 1 }] },
  }));
  const finish = vi.spyOn(settings, 'finishImportExtras').mockResolvedValue(create(FinishImportExtrasResponseSchema, {}));
  render(h(ExtrasStep, { s: emptyState(), project, settled: true, reconsider: true, next: () => {} }), root);
  const radios = (name: string) => [...root.querySelectorAll<HTMLInputElement>(`.ex-table input[name="extra-${name}"]`)];
  await vi.waitFor(() => expect(radios('web:ui')).toHaveLength(3));
  expect(radios('web:tests').every(input => input.disabled)).toBe(true);
  expect(radios('web:ui').some(input => input.disabled)).toBe(false);
  radios('web:ui').find(input => !input.checked)!.click();
  await vi.waitFor(() => expect(radios('web:ui')[0].checked).toBe(false));
  root.querySelector<HTMLButtonElement>('.ex-actions .btn.primary')!.click();
  await vi.waitFor(() => expect(finish).toHaveBeenCalled());
  const [, sent, , reconsider] = finish.mock.calls[0];
  expect(reconsider).toBe(true);
  expect(sent.cells.map(c => [c.component, c.part])).toEqual(cells.map(c => [c.component, c.part]));
  expect(sent.cells[0].timing).toBe(Timing.NOW);
  expect(sent.cells[1].timing).not.toBe(Timing.NOW);
});
