import { clone, create } from '@bufbuild/protobuf';
import {
  HarnessDefaultSchema, HarnessSettingsSchema, InteractiveSupport, RunMode,
  type HarnessSettings,
} from '@lgtm/api/harness_settings';
import { useId, useState } from 'preact/hooks';
import { t } from './texts';
import { setHarnessSettings } from './server/harness-settings';
import { interactiveSupportText } from './server/interactive';
import { captureSession, reason } from './server/sync';

interface DefaultProps {
  settings?: HarnessSettings;
  saving: boolean;
  save: (edit: (next: HarnessSettings) => void) => Promise<void>;
  harness: string;
}

/** The run mode of new agents of one harness. The models of agents are in Models. */
export function HarnessDefaults({ settings, saving, save, harness }: DefaultProps) {
  const id = useId();
  const [error, setError] = useState('');
  const own = settings?.harnesses.find((entry) => entry.harness === harness);
  const mode = own?.runMode || RunMode.ACP;
  const supported = own?.interactiveSupport === InteractiveSupport.AVAILABLE;
  const modeReason = settings && !supported ? interactiveSupportText(own?.interactiveSupport) : '';
  const change = async (runMode: RunMode) => {
    setError('');
    try {
      await save((next) => {
        const entry = next.harnesses.find((item) => item.harness === harness);
        if (entry) entry.runMode = runMode;
        else next.harnesses.push(create(HarnessDefaultSchema, { harness, runMode }));
      });
    } catch (failure) { setError(reason(failure)); }
  };
  return <div class="svc-seg" aria-busy={saving}>
    <h3 class="svc-seg-title">{t('service.harnesses.defaults_for_this_harness')}</h3>
    <div class="svc-rows svc-trio">
      <div class="field">
        <label for={id + '-mode'}>{t('service.harnesses.run_mode')}</label>
        <select id={id + '-mode'} class="select" value={mode} disabled={!settings || saving}
          aria-describedby={modeReason ? id + '-mode-support' : undefined} onChange={(event) => {
          const requested = Number(event.currentTarget.value) as RunMode;
          event.currentTarget.value = String(mode);
          if (requested === RunMode.INTERACTIVE && !supported) return;
          void change(requested);
        }}>
          <option value={RunMode.ACP}>{t('service.harnesses.agent_client_protocol_acp')}</option>
          <option value={RunMode.INTERACTIVE} disabled={!supported}>{t('service.harnesses.interactive')}</option>
        </select>
        {modeReason && <small id={id + '-mode-support'} class="muted">{modeReason}</small>}
      </div>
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
