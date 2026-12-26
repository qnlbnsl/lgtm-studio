import { create } from '@bufbuild/protobuf';
import { useState } from 'preact/hooks';
import { ContextPolicySchema, ModelContextOverrideSchema, ModelDefaultsEditSchema,
  type ContextPolicy, type ModelDefaultsEdit, type ResolvedModelDefaults, type ScopedModelOverrides } from '@lgtm/api/model_defaults';
import { Dialog } from '../../ui';
import { modelName } from '../../model-policy';
import type { State } from '../../types';
import { harnessName } from './projection';
import { t } from '../../texts';

type Choice = { harness: string; modelId: string };
type Rule = Choice & { tokens: number };
const key = (c: Choice) => JSON.stringify([c.harness, c.modelId]);
const format = (n: number) => n ? t('models.context.tokens', { amount: n.toLocaleString() }) : t('models.context.format.harness_default');

export function contextSummary(policy?: ContextPolicy) {
  const base = policy?.tokens === undefined ? t('models.label.inherit') : format(policy.tokens);
  return [base, ...(policy?.models ?? []).map((r) => harnessName(r.harness) + ' · ' + modelName(r.harness, r.modelId) + ' · ' + format(r.tokens))].join(' / ');
}

function inherited(levels: ScopedModelOverrides[], model?: Choice) {
  for (const level of levels) {
    const policy = level.contextPolicy;
    const exact = model && policy?.models.find((m) => key(m) === key(model));
    const tokens = exact?.tokens ?? policy?.tokens;
    if (tokens !== undefined) return { tokens, from: level.scope?.target.case === 'repositoryId' ? t('models.context.repository') : t('models.context.global') };
  }
  return { tokens: 400_000, from: t('models.label.studio') };
}

export function ContextSettings({ s, view, label, close, stage }: {
  s: State; view: ResolvedModelDefaults; label: string; close: () => void; stage: (edits: ModelDefaultsEdit[]) => void;
}) {
  const saved = view.local?.contextPolicy;
  const [tokens, setTokens] = useState<number | undefined>(saved?.tokens);
  const [rules, setRules] = useState<Rule[]>(saved?.models ?? []);
  const [selection, setSelection] = useState('');
  // A selected preview project is downstream from the repository being edited.
  const parents = view.inherited.filter((p) => p.scope?.target.case !== 'projectId');
  const parent = inherited(parents);
  const models = new Map<string, Choice>();
  const add = (m: Choice) => {
    if (m.modelId && (m.harness === 'claude' || m.harness === 'codex')) models.set(key(m), m);
  };
  for (const harness of ['claude', 'codex']) for (const modelId of s.harnessCatalog[harness]?.models ?? []) add({ harness, modelId });
  view.modelNames.forEach(add);
  for (const preview of view.previews) for (const c of preview.editorChoices) if (c.selection) add(c.selection);
  for (const p of parents) p.contextPolicy?.models.forEach(add);
  const available = [...models.values()].filter((m) => !rules.some((r) => key(r) === key(m)));
  const selected = available.find((m) => key(m) === selection);
  const name = (m: Choice) => harnessName(m.harness) + ' · ' + modelName(m.harness, m.modelId);
  const save = () => {
    const value = create(ContextPolicySchema, { ...(tokens !== undefined && { tokens }),
      models: rules.map((r) => create(ModelContextOverrideSchema, { harness: r.harness, modelId: r.modelId, tokens: r.tokens })) });
    stage([create(ModelDefaultsEditSchema, { change: { case: 'contextPolicy', value } })]);
    close();
  };
  const limit = (value: number, change: (n: number) => void, title: string) =>
    <label class="field"><span>{title}</span><input class="input" type="number" required min={1000} max={10000000} step={1}
      value={Number.isFinite(value) ? value : ''} onInput={(e) => change(e.currentTarget.valueAsNumber || Number.NaN)} /></label>;
  const sources = new Map<string, Rule>();
  for (const p of parents) {
    for (const r of p.contextPolicy?.models ?? []) {
      if (!sources.has(key(r)) && !rules.some((m) => key(m) === key(r))) sources.set(key(r), r);
    }
    if (p.contextPolicy?.tokens !== undefined) break;
  }
  return <Dialog title={t('models.context.context_settings.context_management')} context={label} onClose={close} closeOnNavigation onSubmit={save} foot={<>
    <button class="btn" type="button" onClick={close}>{t('models.context.context_settings.cancel')}</button>
    <button class="btn primary" type="submit">{t('models.context.context_settings.apply_to_draft')}</button>
  </>}>
    <div class="context-settings">
      <p>{t('models.context.context_settings.claude_code_and_codex_can_summarize')}</p>
      <label class="field">{t('models.context.context_settings.automatic_compaction')}
        <select class="select" value={tokens === undefined ? 'inherit' : tokens === 0 ? 'native' : 'custom'}
          onChange={(e) => setTokens(e.currentTarget.value === 'inherit' ? undefined : e.currentTarget.value === 'native' ? 0 : parent.tokens || 400000)}>
          <option value="inherit">{t('models.context.context_settings.inherit_from_format', { from: parent.from, format: format(parent.tokens) })}</option>
          <option value="custom">{t('models.context.context_settings.set_a_token_threshold')}</option>
          <option value="native">{t('models.context.context_settings.use_harness_settings')}</option>
        </select>
      </label>
      {tokens !== undefined && tokens !== 0 && limit(tokens, setTokens, t('models.context.context_settings.compact_at_tokens'))}
      <h3>{t('models.context.context_settings.model_overrides')}</h3>
      <p>{t('models.context.context_settings.the_nearest_scope_wins_a_model')}</p>
      {tokens === undefined && [...sources.values()].map((r) => {
        const source = inherited(parents, r);
        return <div key={key(r)}>{t('models.context.context_settings.name_format_from', { name: name(r), format: format(source.tokens), from: source.from })}</div>;
      })}
      {rules.map((r) => <div class="context-rule" key={key(r)}>
        <strong>{name(r)}</strong>
        <button class="model-text-action" type="button" onClick={() => setRules(rules.filter((m) => m !== r))}>{t('models.context.context_settings.remove')}</button>
        <label class="model-check"><input type="checkbox" checked={r.tokens === 0}
          onChange={(e) => setRules(rules.map((m) => m === r ? { ...r, tokens: e.currentTarget.checked ? 0 : tokens || parent.tokens || 400000 } : m))} />
          {t('models.context.context_settings.use_harness_settings')}</label>
        {r.tokens !== 0 && limit(r.tokens, (n) => setRules(rules.map((m) => m === r ? { ...r, tokens: n } : m)), t('models.context.context_settings.compact_at_tokens'))}
      </div>)}
      {available.length > 0 && rules.length < 64 && <div class="context-rule">
        <select class="select" aria-label={t('models.context.context_settings.model_to_override')} value={selection} onChange={(e) => setSelection(e.currentTarget.value)}>
          <option value="">{t('models.context.context_settings.choose_a_model')}</option>
          {available.map((m) => <option key={key(m)} value={key(m)}>{name(m)}</option>)}
        </select>
        <button class="btn" type="button" disabled={!selected} onClick={() => {
          if (!selected) return;
          setRules([...rules, { ...selected, tokens: (tokens ?? inherited(parents, selected).tokens) || 400000 }]);
          setSelection('');
        }}>{t('models.context.context_settings.add_override')}</button>
      </div>}
      <button class="model-text-action" type="button" disabled={tokens === undefined && !rules.length}
        onClick={() => { setTokens(undefined); setRules([]); }}>{t('models.context.context_settings.reset_context_to_inherited_settings')}</button>
      <p>{t('models.context.context_settings.save_the_draft_on_models_changes')}</p>
    </div>
  </Dialog>;
}
