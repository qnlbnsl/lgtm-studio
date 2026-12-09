import { create } from '@bufbuild/protobuf';
import { expect, test } from '@playwright/test';
import { ModelComplexity as C, ModelDefaultGroup as G, ModelWorkArea as A, ModelWorkKind as K,
  ResolvedModelDefaultsSchema, ModelDefaultsEditSchema } from '@lgtm/api/model_defaults';
import { applyEdits, configuredLadder, keyId, sameLadder, workLabel } from '../src/model-policy';

const key = { workKind: K.BUILDER, workArea: A.BACKEND, complexity: C.MEDIUM };
const slot = { group: G.BUILDERS, workArea: A.BACKEND, complexity: C.MEDIUM };
const ladder = (modelId: string) => ({ rungs: [{ rungId: modelId, selection: { harness: 'codex', modelId } }] });

test('a project group masks an exact repository choice without deleting it', () => {
  const view = create(ResolvedModelDefaultsSchema, {
    local: { scope: { target: { case: 'projectId', value: 'project' } }, groupSlots: [{ ...slot, ladder: ladder('project') }] },
    inherited: [{ scope: { target: { case: 'repositoryId', value: 'repository' } }, workOverrides: [{ key, ladder: ladder('repository') }] }],
  });
  expect(configuredLadder(view, key).ladder?.rungs[0]?.selection?.modelId).toBe('project');
  const reset = create(ModelDefaultsEditSchema, { change: { case: 'resetGroup', value: slot } });
  const next = applyEdits(view, [reset]);
  expect(configuredLadder(next, key).ladder?.rungs[0]?.selection?.modelId).toBe('repository');
  expect(view.local?.groupSlots).toHaveLength(1);
});

test('an empty explicit override stays overridden and a group edit preserves work overrides', () => {
  const view = create(ResolvedModelDefaultsSchema, { local: { groupSlots: [{ ...slot, ladder: ladder('old') }], workOverrides: [{ key, ladder: {} }] } });
  const edit = create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: { ...slot, ladder: ladder('new') } } });
  const next = applyEdits(view, [edit]);
  expect(next.local?.workOverrides).toEqual(view.local?.workOverrides);
  expect(configuredLadder(next, key).ladder?.rungs).toEqual([]);
  expect(configuredLadder(next, key).work).toBe(true);
});

test('comparison ignores evidence metadata but preserves order, effort and harness changes', () => {
  const first = create(ResolvedModelDefaultsSchema, { suggestedUpdates: [{ ...slot, ladder: ladder('a') }] }).suggestedUpdates[0]!.ladder!;
  const second = structuredClone(first);
  second.rungs[0]!.rungId = 'new-id';
  second.sourceListVersion = 'new-list';
  expect(sameLadder(first, second)).toBe(true);
  second.rungs[0]!.selection!.effortId = 'high';
  expect(sameLadder(first, second)).toBe(false);
  expect(workLabel(key)).toContain('Server logic');
  expect(keyId(key)).not.toBe(keyId({ ...key, complexity: C.HIGH }));
});

test('sample projections keep all 64 work keys and separate Guide from Defaults', async () => {
  const { sampleModels } = await import('../../mock-server/src/models');
  const { WatchModelDefaultsRequestSchema } = await import('@lgtm/api/model_defaults');
  const models = sampleModels();
  const request = create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'serviceId', value: 'service' } } });
  const view = models.view(request);
  expect(view.previews).toHaveLength(64);
  expect(view.suggestedUpdates).toHaveLength(35);
  expect(view.previews[0]?.resolution?.selection?.effortId).toBe('medium');
  expect(view.guide.find((c) => c.key?.workKind === K.REPOSITORY_AGENT && c.harness === 'claude')?.best?.selection?.effortId).toBe('high');
  models.setHarnesses(['codex']);
  expect(models.view(request).signedInHarnesses).toEqual(['codex']);
  expect(models.view(request).suggestedUpdates[0]?.ladder?.rungs[0]?.selection?.harness).toBe('codex');
});
