import { create } from '@bufbuild/protobuf';
import { ModelTestCounterpartSchema, ModelWorkKind, type ModelLadder, type ModelSelection, type ResolvedModelDefaults } from '@lgtm/api/model_defaults';
import { useState } from 'preact/hooks';
import { selectionLabel } from './projection';

const builderKey = (model: string, effort: string) => JSON.stringify([model, effort]);

export function Counterparts({ live, order, disabled, change }: {
  live: ResolvedModelDefaults; order: ModelLadder; disabled: boolean;
  change: (edit: (next: ModelLadder) => void) => void;
}) {
  const [builderId, chooseBuilder] = useState('');
  const [writerId, chooseWriter] = useState('');
  const builders = new Map<string, ModelSelection>();
  for (const preview of live.previews) {
    if (preview.key?.workKind !== ModelWorkKind.BUILDER) continue;
    for (const { allowed, selection } of preview.editorChoices) {
      if (!allowed || !selection?.canonicalModel) continue;
      builders.set(builderKey(selection.canonicalModel, selection.effortId), selection);
    }
  }
  const builder = builders.get(builderId);
  const matched = order.testCounterparts.find((rule) => builderKey(rule.builderCanonicalModel, rule.builderEffortId) === builderId);
  const writers = order.rungs.filter((r) => r.selection && r.selection.canonicalModel !== builder?.canonicalModel);
  const writer = writers.find((r) => r.rungId === writerId);
  const canSave = !!builder && !!writer && (matched ? matched.testRungId !== writer.rungId : order.testCounterparts.length < 32);
  return <section class="model-panel-section model-pairings">
    <h3>Test writer counterparts</h3>
    <p class="model-meta">Choose a preferred test writer for a builder and effort. If that writer is unavailable, Studio tries the order above and skips the builder’s model.</p>
    {order.testCounterparts.map((rule, index) => {
      const key = builderKey(rule.builderCanonicalModel, rule.builderEffortId);
      const source = builders.get(key);
      const target = order.rungs.find((r) => r.rungId === rule.testRungId)?.selection;
      return <div key={key} class="model-pairing">
        <span>{source ? selectionLabel(source) : rule.builderCanonicalModel + ' · ' + rule.builderEffortId}</span>
        <strong>→ {selectionLabel(target)}</strong>
        <button type="button" class="model-text-action" disabled={disabled} onClick={() => change((next) => next.testCounterparts.splice(index, 1))}>Remove pairing</button>
      </div>;
    })}
    <label>Builder and effort
      <select class="select" value={builderId} disabled={disabled} onChange={(event) => { chooseBuilder(event.currentTarget.value); chooseWriter(''); }}>
        <option value="">Choose a builder</option>
        {[...builders].map(([key, candidate]) => <option key={key} value={key}>{selectionLabel(candidate)}</option>)}
      </select>
    </label>
    <label>Preferred test writer
      <select class="select" value={writerId} disabled={disabled || !builder || !writers.length} onChange={(event) => chooseWriter(event.currentTarget.value)}>
        <option value="">Choose from the order above</option>
        {writers.map((r) => <option key={r.rungId} value={r.rungId}>{selectionLabel(r.selection)}</option>)}
      </select>
    </label>
    {builder && !writers.length && <p>Add a different model to the test writer order first.</p>}
    <button type="button" class="btn" disabled={disabled || !canSave} onClick={() => {
      if (!canSave || !builder || !writer) return;
      change((next) => {
        next.testCounterparts = next.testCounterparts.filter((rule) => builderKey(rule.builderCanonicalModel, rule.builderEffortId) !== builderId);
        next.testCounterparts.push(create(ModelTestCounterpartSchema, {
          builderCanonicalModel: builder.canonicalModel, builderEffortId: builder.effortId, testRungId: writer.rungId,
        }));
      });
      chooseBuilder(''); chooseWriter('');
    }}>{matched ? 'Update pairing' : 'Add pairing'}</button>
  </section>;
}
