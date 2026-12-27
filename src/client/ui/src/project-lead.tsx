import { offeredLevel } from './data';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { create } from '@bufbuild/protobuf';
import { registrySignIn, verifiedAccountChoices } from './server/signins';
import { PermissionLevel, HarnessChoiceSchema, type HarnessChoice } from '@lgtm/api/agents';
import { interactiveSupportText } from './server/interactive';
import { currentChoices } from './server/agent-records';
import { choiceSignedIn } from './server/harness-signin';
import { LEAD_HARNESSES } from './harnesses';
import { isRefusal, type Standing } from './server/sign-in-standing';
import type { SessionScope } from './server/sync';
import { t } from './texts';


export function realLeadChoiceOptions(scope: SessionScope, machineId: string, signInId?: string): readonly HarnessChoice[] {
  const machine = (currentChoices(scope) ?? []).filter((choice) => choice.runnerId === machineId);
  const byHarness = new Map(machine.filter((choice) => LEAD_HARNESSES.includes(choice.harness) &&
    choiceSignedIn(choice) && !registrySignIn(scope, choice.signInId)).map((choice) => [choice.harness, choice]));
  const accounts = verifiedAccountChoices(scope, machineId);
  for (const harness of LEAD_HARNESSES) {
    if (harness === 'opencode') continue;
    const candidates = accounts.filter((account) => account.harness === harness);
    const account = signInId !== undefined ? candidates.find((row) => row.account === signInId)
      : candidates.find((row) => row.preferred)
      ?? (byHarness.has(harness) ? undefined : candidates[0]);
    if (!account) continue;
    const reported = machine.find((item) => item.harness === harness);
    byHarness.set(harness, create(HarnessChoiceSchema, {
      runnerId: machineId, harness, signInId: account.account, interactiveSupport: reported?.interactiveSupport,
      result: { case: 'description', value: account.description },
    }));
  }
  // A machine report describes the account it names. The sign-in feed can supply other accounts on the same machine.
  return [...byHarness.values()].filter((choice) => signInId === undefined || choice.signInId === signInId)
    .sort((a, b) => LEAD_HARNESSES.indexOf(a.harness) - LEAD_HARNESSES.indexOf(b.harness));
}

export function resolveRealLeadChoice(
  scope: SessionScope,
  machineId: string,
  { harness, modelId, effortId, signInId, permissionLevel = PermissionLevel.AUTOMATIC_REVIEW, defaultLevel = PermissionLevel.AUTOMATIC_REVIEW }:
  { harness: string; signInId?: string; modelId?: string; effortId?: string; permissionLevel?: PermissionLevel; defaultLevel?: PermissionLevel },
): { harness: string; modelId?: string; effortId?: string; permissionLevel: PermissionLevel } | undefined {
  const choice = realLeadChoiceOptions(scope, machineId, signInId).find((item) => item.harness === harness);
  const result = choice?.result;
  if (result?.case !== 'description') return undefined;

  const description = result.value;
  const model = description.models.find((option) => option.id === modelId);
  if (modelId !== undefined && !model) return undefined;
  const efforts = model?.efforts ?? description.defaultModelEfforts;
  if (effortId !== undefined && !efforts.some((option) => option.id === effortId)) return undefined;

  return {
    harness,
    ...(modelId !== undefined && { modelId }),
    ...(effortId !== undefined && { effortId }),
    permissionLevel: offeredLevel(description.levels, permissionLevel, defaultLevel),
  };
}

/**
 * The choice of a lead whose machine still owes an answer about the sign-in. The server accepts such a start without a
 * model, and the lead waits for the answer.
 */
export function waitingLeadChoice(standing: Standing | undefined, permissionLevel: PermissionLevel): { harness: string; permissionLevel: PermissionLevel; signInId: string } | undefined {
  if (!standing?.signIn?.registryId || standing.held || standing.usable || isRefusal(standing.kind)) return undefined;
  return { harness: standing.harness, permissionLevel, signInId: standing.signIn.id };
}

export function LeadRunModeField({ id, value, support, onChange, className = 'field' }: {
  id: string; value: RunMode | undefined; support?: InteractiveSupport; className?: string; onChange: (mode: RunMode) => void;
}) {
  const available = support === InteractiveSupport.AVAILABLE;
  const reasonId = id + '-support';
  return <div class={className}>
    <label for={id}>{t('interactive.run_mode')}</label>
    <div class="col" style="min-width:0;gap:var(--space-1)">
      <select id={id} class="select" value={value === undefined ? '' : String(value)} aria-describedby={available ? undefined : reasonId}
        onChange={(event) => onChange(Number(event.currentTarget.value) as RunMode)}>
        {value === undefined && <option value="" disabled>{t('project_lead.use_project_lead.harness_default')}</option>}
        <option value={String(RunMode.ACP)}>{t('interactive.mode_acp')}</option>
        {available && <option value={String(RunMode.INTERACTIVE)}>{t('interactive.mode_interactive')}</option>}
      </select>
      {!available && <span class="muted" id={reasonId}>{interactiveSupportText(support)}</span>}
    </div>
  </div>;
}

