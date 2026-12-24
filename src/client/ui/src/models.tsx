import { modelOptions } from './model-options';
import { settingsOffered } from './server/settings';
import { href } from './lib';
import { clone, create } from '@bufbuild/protobuf';
import type { HarnessChoice } from '@lgtm/api/agents';
import {
  HarnessDefaultSchema, HarnessSettingsSchema, InteractiveSupport, RunMode,
  type HarnessSettings,
} from '@lgtm/api/harness_settings';
import { useId, useState } from 'preact/hooks';
import { HARNESSES } from './data';
import { t } from './texts';
import { setHarnessSettings } from './server/harness-settings';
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
      {policy && <a class="link" href={href('/settings?section=models')}>{t('models.harness_defaults.choose_ranked_model_defaults_in_models')}</a>}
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
