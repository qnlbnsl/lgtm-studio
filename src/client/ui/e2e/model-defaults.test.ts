import { suggestedCapabilities } from '../src/screens/models/team-capabilities';
import { ModelCapability, ModelRejectionCode } from '@lgtm/api/model_defaults';
import { modelOptions } from '../src/model-options';
import { expect, test } from '@playwright/test';
import { create } from '@bufbuild/protobuf';
import { ModelComplexity as C, ModelDefaultGroup as G, ModelWorkArea as A, ModelWorkKind as K,
  ResolvedModelDefaultsSchema, ModelDefaultsEditSchema, WatchModelDefaultsRequestSchema } from '@lgtm/api/model_defaults';
import { awaitingAssignment, applyEdits, configuredLadder, keyId, sameLadder, workLabel, setModelCatalog } from '../src/model-policy';

async function modelName(harness: string, modelId: string) {
  const policy = await import('../src/model-policy') as unknown as { modelName?: (harness: string, modelId: string) => string };
  expect(typeof policy.modelName).toBe('function');
  return policy.modelName!(harness, modelId);
}

const key = { workKind: K.BUILDER, workArea: A.BACKEND, complexity: C.MEDIUM };
const slot = { group: G.BUILDERS, workArea: A.BACKEND, complexity: C.MEDIUM };
const ladder = (modelId: string) => ({ rungs: [{ rungId: modelId, selection: { harness: 'codex', modelId } }] });

test.describe('modelName', () => {
  test('drops a leading vendor and formats each version component', async () => {
    expect(await modelName('claude', 'claude-opus-5-5')).toBe('Opus 5.5');
    expect(await modelName('openai', 'gpt-6.1-sol')).toBe('GPT-6.1 Sol');
  });

  test('capitalises readable words after a version', async () => {
    expect(await modelName('codex', 'gpt-6.1-mini-high')).toBe('GPT-6.1 Mini High');
  });

  test('preserves an identifier that cannot be parsed', async () => {
    expect(await modelName('custom', 'my_model:v2/preview')).toBe('my_model:v2/preview');
  });
});

test('project group reset reveals an exact repository choice without changing the saved projection', () => {
  const view = create(ResolvedModelDefaultsSchema, {
    local: { scope: { target: { case: 'projectId', value: 'project' } }, groupSlots: [{ ...slot, ladder: ladder('project') }] },
    inherited: [{ scope: { target: { case: 'repositoryId', value: 'repository' } }, workOverrides: [{ key, ladder: ladder('repository') }] }],
  });
  expect(configuredLadder(view, key).ladder?.rungs[0]?.selection?.modelId).toBe('project');
  const reset = create(ModelDefaultsEditSchema, { change: { case: 'resetGroup', value: slot } });
  expect(configuredLadder(applyEdits(view, [reset]), key).ladder?.rungs[0]?.selection?.modelId).toBe('repository');
  expect(view.local?.groupSlots).toHaveLength(1);
});

test('empty work overrides remain explicit when group slots change', () => {
  const view = create(ResolvedModelDefaultsSchema, { local: { groupSlots: [{ ...slot, ladder: ladder('old') }], workOverrides: [{ key, ladder: {} }] } });
  const edit = create(ModelDefaultsEditSchema, { change: { case: 'groupSlot', value: { ...slot, ladder: ladder('new') } } });
  const next = applyEdits(view, [edit]);
  expect(next.local?.workOverrides).toEqual(view.local?.workOverrides);
  expect(configuredLadder(next, key).ladder?.rungs).toEqual([]);
  expect(configuredLadder(next, key).work).toBe(true);
});

test('ladder equality ignores evidence metadata but includes order and effort', () => {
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

test('the sample projection keeps all work keys and separates Guide from saved choices', async () => {
  const { sampleModels } = await import('../../../mock-server/src/models');
  const models = sampleModels();
  const request = create(WatchModelDefaultsRequestSchema, { scope: { target: { case: 'serviceId', value: 'service' } } });
  const view = models.view(request);
  expect(view.previews).toHaveLength(64);
  expect(view.suggestedUpdates).toHaveLength(35);
  expect(view.previews[0]?.resolution?.selection?.effortId).toBe('medium');
  expect(view.guide.find((cell) => cell.key?.workKind === K.REPOSITORY_AGENT && cell.harness === 'claude')?.best?.selection?.effortId).toBe('high');
  models.setHarnesses(['codex']);
  expect(models.view(request).signedInHarnesses).toEqual(['codex']);
  expect(models.view(request).suggestedUpdates[0]?.ladder?.rungs[0]?.selection?.harness).toBe('codex');
});

test('live picker names keep opaque model identifiers and distinguish repeated labels', () => {
  const models = [
    { id: 'vendor/series:[profile=one]', label: 'Preview', efforts: ['deep'] },
    { id: 'vendor/series:[profile=two]', label: 'Preview', efforts: ['brief'] },
    { id: 'new-id', label: '   ', efforts: [] },
    { id: 'release.1', label: 'Named by adapter', efforts: [] },
  ];
  const options = modelOptions(models);
  expect(options.map((o) => o.label)).toEqual([
    'Preview (vendor/series:[profile=one])', 'Preview (vendor/series:[profile=two])', 'new-id', 'Named by adapter',
  ]);
  expect(options.map((o) => o.id)).toEqual(models.map((o) => o.id));
  expect(options[0]?.efforts).toEqual(['deep']);
  expect(models[0]?.label).toBe('Preview');
});

test('the Models page follows the live machine name and drops it when the machine changes', async () => {
  const view = create(ResolvedModelDefaultsSchema, { modelNames: [{ harness: 'example', modelId: 'gen-42', label: 'Current preview' }] });
  setModelCatalog({}, view.modelNames);
  expect(await modelName('example', 'gen-42')).toBe('Current preview');
  setModelCatalog({});
  expect(await modelName('example', 'gen-42')).toBe('Gen 42');
});

test('only a final list of recognized team jobs can fill the draft', () => {
  expect(suggestedCapabilities('Start small.\nSuggestion: tests, review')).toEqual([ModelCapability.WRITES_TESTS, ModelCapability.REVIEWS]);
  expect(suggestedCapabilities('Suggestion: code, admin')).toBeUndefined();
  expect(suggestedCapabilities('Suggestion: code\nDo not apply yet')).toBeUndefined();
  expect(suggestedCapabilities('Suggestion: code, code')).toBeUndefined();
});

test('a test or review awaits assignment only with a confirmed available choice', () => {
  for (const [workKind, group] of [[K.TEST_WRITER, G.TEST_WRITERS], [K.REVIEWER, G.REVIEWERS]] as const) {
    const key = { workKind, workArea: A.ANY, complexity: C.MEDIUM };
    const view = create(ResolvedModelDefaultsSchema, {
      suggestedUpdates: [{ group, workArea: A.ANY, complexity: C.MEDIUM, ladder: ladder('a') }],
      previews: [{ key, editorChoices: [{ selection: { harness: 'codex', modelId: 'a' }, allowed: true }],
        resolution: { rejections: [{ code: ModelRejectionCode.UNKNOWN_IDENTITY }] } }],
    });
    const order = view.suggestedUpdates[0]!.ladder;
    expect(awaitingAssignment(view.previews[0], order)).toBe(true);
    view.previews[0]!.editorChoices[0]!.allowed = false;
    expect(awaitingAssignment(view.previews[0], order)).toBe(false);
  }
});
