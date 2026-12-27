import { create } from '@bufbuild/protobuf';
import { ModelTestCounterpartSchema, ModelWorkKind, type ModelLadder, type ModelSelection, type ResolvedModelDefaults } from '@lgtm/api/model_defaults';
import { useState } from 'preact/hooks';
import { selectionLabel } from './projection';
import { t } from '../../texts';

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
    <h3>{t('models.counterparts.counterparts.test_writer_counterparts')}</h3>
    <p class="model-meta">{t('models.counterparts.counterparts.choose_a_preferred_test_writer_for')}</p>
    {order.testCounterparts.map((rule, index) => {
      const key = builderKey(rule.builderCanonicalModel, rule.builderEffortId);
      const source = builders.get(key);
      const target = order.rungs.find((r) => r.rungId === rule.testRungId)?.selection;
      return <div key={key} class="model-pairing">
        <span>{source ? selectionLabel(source) : rule.builderCanonicalModel + ' · ' + rule.builderEffortId}</span>
        <strong>→ {selectionLabel(target)}</strong>
        <button type="button" class="model-text-action" disabled={disabled} onClick={() => change((next) => next.testCounterparts.splice(index, 1))}>{t('models.counterparts.counterparts.remove_pairing')}</button>
      </div>;
    })}
    <label>{t('models.counterparts.counterparts.builder_and_effort')}
      <select class="select" value={builderId} disabled={disabled} onChange={(event) => { chooseBuilder(event.currentTarget.value); chooseWriter(''); }}>
        <option value="">{t('models.counterparts.counterparts.choose_a_builder')}</option>
        {[...builders].map(([key, candidate]) => <option key={key} value={key}>{selectionLabel(candidate)}</option>)}
      </select>
    </label>
    <label>{t('models.counterparts.counterparts.preferred_test_writer')}
      <select class="select" value={writerId} disabled={disabled || !builder || !writers.length} onChange={(event) => chooseWriter(event.currentTarget.value)}>
        <option value="">{t('models.counterparts.counterparts.choose_from_the_order_above')}</option>
        {writers.map((r) => <option key={r.rungId} value={r.rungId}>{selectionLabel(r.selection)}</option>)}
      </select>
    </label>
    {builder && !writers.length && <p>{t('models.counterparts.counterparts.add_a_different_model_to_the')}</p>}
    <button type="button" class="btn" disabled={disabled || !canSave} onClick={() => {
      if (!canSave || !builder || !writer) return;
      change((next) => {
        next.testCounterparts = next.testCounterparts.filter((rule) => builderKey(rule.builderCanonicalModel, rule.builderEffortId) !== builderId);
        next.testCounterparts.push(create(ModelTestCounterpartSchema, {
          builderCanonicalModel: builder.canonicalModel, builderEffortId: builder.effortId, testRungId: writer.rungId,
        }));
      });
      chooseBuilder(''); chooseWriter('');
    }}>{matched ? t('models.counterparts.counterparts.update_pairing') : t('models.counterparts.counterparts.add_pairing')}</button>
  </section>;
}
