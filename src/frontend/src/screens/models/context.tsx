import { create } from '@bufbuild/protobuf';
import { useState } from 'preact/hooks';
import { ContextPolicySchema, ModelContextOverrideSchema, ModelDefaultsEditSchema,
  type ContextPolicy, type ModelDefaultsEdit, type ResolvedModelDefaults, type ScopedModelOverrides } from '@lgtm/api/model_defaults';
import { Dialog } from '../../ui';
import { modelName } from '../../model-policy';
import type { State } from '../../types';
import { harnessName } from './projection';

type Choice = { harness: string; modelId: string };
type Rule = Choice & { tokens: number };
const key = (c: Choice) => JSON.stringify([c.harness, c.modelId]);
const format = (n: number) => n ? n.toLocaleString() + ' tokens' : 'Harness default';

export function contextSummary(policy?: ContextPolicy) {
  const base = policy?.tokens === undefined ? 'Inherit' : format(policy.tokens);
  return [base, ...(policy?.models ?? []).map((r) => harnessName(r.harness) + ' · ' + modelName(r.harness, r.modelId) + ' · ' + format(r.tokens))].join(' / ');
}

function inherited(levels: ScopedModelOverrides[], model?: Choice) {
  for (const level of levels) {
    const policy = level.contextPolicy;
    const exact = model && policy?.models.find((m) => key(m) === key(model));
    const tokens = exact?.tokens ?? policy?.tokens;
    if (tokens !== undefined) return { tokens, from: level.scope?.target.case === 'repositoryId' ? 'repository' : 'global settings' };
  }
  return { tokens: 400_000, from: 'Studio' };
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
  return <Dialog title="Context management" context={label} onClose={close} closeOnNavigation onSubmit={save} foot={<>
    <button class="btn" type="button" onClick={close}>Cancel</button>
    <button class="btn primary" type="submit">Apply to draft</button>
  </>}>
    <div class="context-settings">
      <p>Claude Code and Codex can summarize older messages automatically. A smaller model window still applies. Other agents manage their own context.</p>
      <label class="field">Automatic compaction
        <select class="select" value={tokens === undefined ? 'inherit' : tokens === 0 ? 'native' : 'custom'}
          onChange={(e) => setTokens(e.currentTarget.value === 'inherit' ? undefined : e.currentTarget.value === 'native' ? 0 : parent.tokens || 400000)}>
          <option value="inherit">Inherit from {parent.from} · {format(parent.tokens)}</option>
          <option value="custom">Set a token threshold</option>
          <option value="native">Use harness settings</option>
        </select>
      </label>
      {tokens !== undefined && tokens !== 0 && limit(tokens, setTokens, 'Compact at (tokens)')}
      <h3>Model overrides</h3>
      <p>The nearest scope wins. A model override takes priority within this scope.</p>
      {tokens === undefined && [...sources.values()].map((r) => {
        const source = inherited(parents, r);
        return <div key={key(r)}>{name(r)} · {format(source.tokens)} from {source.from}</div>;
      })}
      {rules.map((r) => <div class="context-rule" key={key(r)}>
        <strong>{name(r)}</strong>
        <button class="model-text-action" type="button" onClick={() => setRules(rules.filter((m) => m !== r))}>Remove</button>
        <label class="model-check"><input type="checkbox" checked={r.tokens === 0}
          onChange={(e) => setRules(rules.map((m) => m === r ? { ...r, tokens: e.currentTarget.checked ? 0 : tokens || parent.tokens || 400000 } : m))} />
          Use harness settings</label>
        {r.tokens !== 0 && limit(r.tokens, (n) => setRules(rules.map((m) => m === r ? { ...r, tokens: n } : m)), 'Compact at (tokens)')}
      </div>)}
      {available.length > 0 && rules.length < 64 && <div class="context-rule">
        <select class="select" aria-label="Model to override" value={selection} onChange={(e) => setSelection(e.currentTarget.value)}>
          <option value="">Choose a model</option>
          {available.map((m) => <option key={key(m)} value={key(m)}>{name(m)}</option>)}
        </select>
        <button class="btn" type="button" disabled={!selected} onClick={() => {
          if (!selected) return;
          setRules([...rules, { ...selected, tokens: (tokens ?? inherited(parents, selected).tokens) || 400000 }]);
          setSelection('');
        }}>Add override</button>
      </div>}
      <button class="model-text-action" type="button" disabled={tokens === undefined && !rules.length}
        onClick={() => { setTokens(undefined); setRules([]); }}>Reset context to inherited settings</button>
      <p>Save the draft on Models. Changes apply the next time an agent starts. Running sessions keep their settings.</p>
    </div>
  </Dialog>;
}
