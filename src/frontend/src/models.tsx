import { modelOptions } from './model-options';
import { settingsOffered } from './server/settings';
import { href } from './lib';
import { clone, create } from '@bufbuild/protobuf';
import type { HarnessChoice } from '@lgtm/api/agents';
import {
  HarnessDefaultSchema, HarnessSettingsSchema, InteractiveSupport, RunMode,
  type HarnessSettings, type ModelChoice, type ModelRow,
} from '@lgtm/api/harness_settings';
import { useId, useState } from 'preact/hooks';
import { HARNESSES, HARNESS_ORDER } from './data';
import { t } from './texts';
import { Dialog } from './ui';
import { currentChoices } from './server/agent-records';
import { decideModelRow, harnessSettingsOffered, saveModelRow, setHarnessSettings, useModelTable } from './server/harness-settings';
import { interactiveSupportText } from './server/interactive';
import { captureSession, reason } from './server/sync';

const nameOf = (harness: string) => HARNESSES[harness]?.name ?? harness;
const modelDefault = () => t('service.harnesses.harness_default');

function descriptions(choices: readonly HarnessChoice[], harness: string) {
  return choices.flatMap(({ harness: id, result }) => id === harness && result.case === 'description' ? [result.value] : []);
}

function availableModels(choices: readonly HarnessChoice[], harness: string) {
  return modelOptions([...new Map(descriptions(choices, harness).flatMap((d) => d.models).map((model) => [model.id, model])).values()]);
}

function availableEfforts(choices: readonly HarnessChoice[], harness: string, modelId?: string) {
  const options = descriptions(choices, harness).flatMap((d) => modelId
    ? d.models.find((m) => m.id === modelId)?.efforts ?? []
    : d.defaultModelEfforts);
  return [...new Map(options.map((effort) => [effort.id, effort])).values()];
}

interface DefaultProps {
  listed: readonly string[];
  choices: readonly HarnessChoice[];
  settings?: HarnessSettings;
  saving: boolean;
  save: (edit: (next: HarnessSettings) => void) => Promise<void>;
  harness?: string;
}

export function HarnessDefaults({ listed, choices, settings, saving, save, harness }: DefaultProps) {
  const id = useId();
  const policy = settingsOffered();
  const [error, setError] = useState('');
  const own = settings?.harnesses.find((entry) => entry.harness === harness);
  const selectedHarness = harness ?? settings?.leadHarness ?? '';
  const model = (harness ? own?.modelId : settings?.leadModelId) ?? '';
  const effort = (harness ? own?.effortId : settings?.leadEffortId) ?? '';
  const mode = own?.runMode || RunMode.ACP;
  const supported = own?.interactiveSupport === InteractiveSupport.AVAILABLE;
  const modeReason = settings && !supported ? interactiveSupportText(own?.interactiveSupport) : '';
  const models = availableModels(choices, selectedHarness);
  const efforts = availableEfforts(choices, selectedHarness, model);
  const change = async (edit: (next: HarnessSettings) => void) => {
    setError('');
    try { await save(edit); } catch (failure) { setError(reason(failure)); }
  };
  const changeOwn = (patch: { modelId?: string; effortId?: string; runMode?: RunMode }) => change((next) => {
    let entry = next.harnesses.find((item) => item.harness === harness);
    if (!entry) {
      entry = create(HarnessDefaultSchema, { harness });
      next.harnesses.push(entry);
    }
    Object.assign(entry, patch);
  });
  return <div class="svc-seg" aria-busy={saving}>
    <h3 class="svc-seg-title">{t(harness ? 'service.harnesses.defaults_for_this_harness' : 'service.harnesses.defaults_for_new_project_leads')}</h3>
    <div class="svc-rows svc-trio">
      {harness ? <div class="field">
        <label for={id + '-mode'}>{t('service.harnesses.run_mode')}</label>
        <select id={id + '-mode'} class="select" value={mode} disabled={!settings || saving}
          aria-describedby={modeReason ? id + '-mode-support' : undefined} onChange={(event) => {
          const requested = Number(event.currentTarget.value) as RunMode;
          event.currentTarget.value = String(mode);
          if (requested === RunMode.INTERACTIVE && !supported) return;
          void changeOwn({ runMode: requested });
        }}>
          <option value={RunMode.ACP}>{t('service.harnesses.agent_client_protocol_acp')}</option>
          <option value={RunMode.INTERACTIVE} disabled={!supported}>{t('service.harnesses.interactive')}</option>
        </select>
        {modeReason && <small id={id + '-mode-support'} class="muted">{modeReason}</small>}
      </div> : !policy && <div class="field">
        <label for={id + '-harness'}>{t('service.project_settings.harness')}</label>
        <select id={id + '-harness'} class="select" value={selectedHarness} disabled={!settings || saving} onChange={(event) => {
          const requested = event.currentTarget.value || undefined;
          event.currentTarget.value = selectedHarness;
          void change((next) => {
            next.leadHarness = requested;
            next.leadModelId = undefined;
            next.leadEffortId = undefined;
          });
        }}>
          <option value="">{t('service.project_settings.none')}</option>
          {selectedHarness && !listed.includes(selectedHarness) && <option value={selectedHarness}>{nameOf(selectedHarness)}</option>}
          {listed.map((item) => <option key={item} value={item}>{nameOf(item)}</option>)}
        </select>
      </div>}
      {!policy && <>
      <div class="field">
        <label for={id + '-model'}>{t('service.harnesses.default_model')}</label>
        <select id={id + '-model'} class="select" value={model} disabled={!settings || saving || (!models.length && !model)} onChange={(event) => {
          const requested = event.currentTarget.value || undefined;
          event.currentTarget.value = model;
          const kept = availableEfforts(choices, selectedHarness, requested).some((option) => option.id === effort) ? effort : undefined;
          if (harness) void changeOwn({ modelId: requested, effortId: kept });
          else void change((next) => { next.leadModelId = requested; next.leadEffortId = kept; });
        }}>
          <option value="">{modelDefault()}</option>
          {model && !models.some((option) => option.id === model) && <option value={model}>{model}</option>}
          {models.map(({ id, label }) => <option key={id} value={id}>{label || id}</option>)}
        </select>
      </div>
      <div class="field">
        <label for={id + '-effort'}>{t('service.harnesses.default_effort')}</label>
        <select id={id + '-effort'} class="select" value={effort} disabled={!settings || saving || (!efforts.length && !effort)} onChange={(event) => {
          const requested = event.currentTarget.value || undefined;
          event.currentTarget.value = effort;
          if (harness) void changeOwn({ effortId: requested });
          else void change((next) => { next.leadEffortId = requested; });
        }}>
          <option value="">{modelDefault()}</option>
          {effort && !efforts.some((option) => option.id === effort) && <option value={effort}>{effort}</option>}
          {efforts.map(({ id, label }) => <option key={id} value={id}>{label || id}</option>)}
        </select>
      </div>
      </>}
      {policy && <a class="link" href={href('/settings?section=models')}>Choose ranked model defaults in Models</a>}
    </div>
    {error && <p class="error-text" role="alert">{error}</p>}
  </div>;
}

export function useSaveHarnessDefaults(settings: HarnessSettings | undefined) {
  const scope = captureSession();
  const [saving, setSaving] = useState(false);
  const save = async (edit: (next: HarnessSettings) => void) => {
    if (!scope || !settings || saving) return;
    const next = clone(HarnessSettingsSchema, settings);
    edit(next);
    setSaving(true);
    try { await setHarnessSettings(scope, next); } finally { setSaving(false); }
  };
  return { saving, save };
}

const ROLES = [
  ['builder', 'agent_files.role.builder'], ['test_writer', 'agent_files.role.test_writer'],
  ['reviewer', 'agent_files.role.reviewer'], ['lead', 'agent_files.role.project_lead'],
] as const;
const COMPLEXITIES = [
  ['low', 'board.complexity.low'], ['medium', 'board.complexity.medium'], ['high', 'board.complexity.high'],
] as const;

interface Assignment { harness: string; role: string; complexity: string }
type PickedModel = Pick<ModelChoice, 'modelId' | 'effortId'>;
interface Edit extends Assignment { choices: readonly PickedModel[]; revision: bigint; label: string }

function Choices({ harness, rows, inventory }: { harness: string; rows: readonly PickedModel[]; inventory: readonly HarnessChoice[] }) {
  if (!rows.length) return <span class="muted">{t('service.project_settings.none')}</span>;
  const models = availableModels(inventory, harness);
  return <ol class="svc-lines" style={{ padding: 0 }}>
    {rows.map(({ modelId, effortId }, index) => {
      const model = models.find((entry) => entry.id === modelId);
      const effort = availableEfforts(inventory, harness, modelId).find((entry) => entry.id === effortId);
      return <li key={index}>{model?.label || modelId}{effortId && <small class="muted">{effort?.label || effortId}</small>}</li>;
    })}
  </ol>;
}

interface DraftChoice extends PickedModel { id: number }
function EditAssignment({ edit, inventory, close, save }: {
  edit: Edit; inventory: readonly HarnessChoice[]; close: () => void; save: (choices: PickedModel[]) => Promise<void>;
}) {
  const [draft, setDraft] = useState<DraftChoice[]>(() =>
    (edit.choices.length ? edit.choices : [{ modelId: '', effortId: '' }]).map((choice, id) => ({ ...choice, id })));
  const [nextId, setNextId] = useState(draft.length);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const models = availableModels(inventory, edit.harness);
  const updateChoice = (id: number, patch: Partial<PickedModel>) => {
    setDraft((rows) => rows.map((choice) => choice.id === id ? { ...choice, ...patch } : choice));
  };
  const valid = draft.length > 0 && draft.every(({ modelId }) => modelId.trim());
  const submit = async () => {
    if (pending || !valid) return;
    setPending(true);
    setError('');
    try {
      await save(draft.map(({ modelId, effortId }) => ({ modelId: modelId.trim(), effortId: effortId.trim() })));
      close();
    } catch (failure) {
      setError(reason(failure));
      setPending(false);
    }
  };
  return <Dialog title={t('harness_settings.edit_assignment', { assignment: edit.label })} onClose={() => { if (!pending) close(); }} onSubmit={submit} foot={<>
    <button type="button" class="btn" disabled={pending} onClick={close}>{t('service.add_subscription.cancel')}</button>
    <button type="submit" class="btn primary" disabled={pending || !valid}>{t('agent_files.save')}</button>
  </>}>
    <datalist id="assignment-models">{models.map(({ id, label }) => <option key={id} value={id}>{label}</option>)}</datalist>
    {draft.map(({ id, modelId, effortId }, index) => <fieldset key={id} class="svc-seg" disabled={pending}>
      <legend>{t('harness_settings.choice', { position: index + 1 })}</legend>
      <div class="svc-rows svc-trio">
        <label class="field">{t('service.project_settings.model')}
          <input class="input" list="assignment-models" value={modelId} onInput={(event) => updateChoice(id, { modelId: event.currentTarget.value, effortId: '' })} />
        </label>
        <label class="field">{t('service.project_settings.effort')}
          <input class="input" list={'assignment-efforts-' + id} value={effortId} onInput={(event) => updateChoice(id, { effortId: event.currentTarget.value })} />
          <datalist id={'assignment-efforts-' + id}>{availableEfforts(inventory, edit.harness, modelId).map(({ id, label }) => <option key={id} value={id}>{label}</option>)}</datalist>
        </label>
        <button type="button" class="btn sm" disabled={draft.length === 1} onClick={() => setDraft((rows) => rows.filter((choice) => choice.id !== id))}>{t('harness_settings.remove_choice')}</button>
      </div>
    </fieldset>)}
    <button type="button" class="btn" disabled={pending} onClick={() => {
      setDraft((rows) => [...rows, { id: nextId, modelId: '', effortId: '' }]);
      setNextId(nextId + 1);
    }}>{t('harness_settings.add_choice')}</button>
    {error && <p class="error-text" role="alert">{error}</p>}
  </Dialog>;
}

export function ModelsOfWork({ projectId }: { projectId?: string }) {
  const scope = captureSession();
  const table = useModelTable(scope, projectId);
  const [edit, setEdit] = useState<Edit>();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  if (!scope || !harnessSettingsOffered()) return null;
  const inventory = currentChoices(scope) ?? [];
  const columns = [...new Set([...HARNESS_ORDER, ...(table?.effective ?? []).map((row) => row.harness), ...(table?.overrides ?? []).map((row) => row.harness)])];
  const find = (rows: readonly ModelRow[], { harness, role, complexity }: Assignment, proposed = false) =>
    rows.find((row) => row.harness === harness && row.role === role && row.complexity === complexity && row.proposed === proposed);
  const change = async (call: () => Promise<unknown>) => {
    setPending(true);
    setError('');
    try { await call(); } catch (failure) { setError(reason(failure)); } finally { setPending(false); }
  };
  return <section class="svc-card" aria-label={t('harness_settings.models')}>
    <div class="section-head svc-card-head"><h2>{t('harness_settings.models')}</h2></div>
    {!table ? <p class="svc-seg muted" role="status">{t('agent_files.loading')}</p> : <div class="table-wrap svc-assign" aria-busy={pending}>
      <table class="table">
        <thead><tr>
          <th scope="col">{t('service.project_settings.work')}</th>
          <th scope="col">{t('board.add_task.complexity')}</th>
          {columns.map((harness) => <th key={harness} scope="col">{nameOf(harness)}</th>)}
        </tr></thead>
        <tbody>{ROLES.flatMap(([role, roleLabel]) => COMPLEXITIES.map(([complexity, complexityLabel]) => <tr key={role + complexity}>
          <th scope="row">{t(roleLabel)}</th><td>{t(complexityLabel)}</td>
          {columns.map((harness) => {
            const target = { harness, role, complexity };
            const active = find(table.effective, target);
            const override = find(table.overrides, target);
            const proposals = projectId ? find(table.overrides, target, true) : undefined;
            const choices = active?.choices ?? [];
            return <td key={harness}>
              <Choices harness={harness} rows={choices} inventory={inventory} />
              {proposals ? <>
                <b>{t('service.project_settings.proposed_by_the_project_lead')}</b>
                <Choices harness={harness} rows={proposals.choices} inventory={inventory} />
                <div class="row wrap">
                  <button type="button" class="btn sm" disabled={pending} onClick={() => void change(() => decideModelRow(scope, projectId!, proposals, true))}>{t('service.project_settings.approve_assignment')}</button>
                  <button type="button" class="btn sm" disabled={pending} onClick={() => void change(() => decideModelRow(scope, projectId!, proposals, false))}>{t('agent_files.repo_file.refuse')}</button>
                </div>
              </> : <>
                {projectId && override && <small>{t('service.project_settings.approved_by_you')}</small>}
                <div class="row wrap">
                  <button type="button" class="btn sm" disabled={pending} onClick={() => setEdit({ ...target, choices, revision: table.revision, label: [nameOf(harness), t(roleLabel), t(complexityLabel)].join(' · ') })}>{t('harness_settings.edit')}</button>
                  {override && <button type="button" class="btn sm" disabled={pending} onClick={() => void change(() => saveModelRow(scope, projectId, table.revision, { ...target, choices: [] }))}>{t('harness_settings.reset')}</button>}
                </div>
              </>}
            </td>;
          })}
        </tr>))}</tbody>
      </table>
    </div>}
    {error && <p class="svc-seg error-text" role="alert">{error}</p>}
    {edit && <EditAssignment edit={edit} inventory={inventory} close={() => setEdit(undefined)} save={async (choices) => {
      const { harness, role, complexity, revision } = edit;
      await saveModelRow(scope, projectId, revision, { harness, role, complexity, choices });
    }} />}
  </section>;
}
