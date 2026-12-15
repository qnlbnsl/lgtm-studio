import { modelOptions } from './model-options';
// The same four controls run on sample data and on the authenticated website.
import { useState, useEffect } from 'preact/hooks';
import { live, Icon } from './lib';
import { HARNESSES, offeredLevel, usableSubscription } from './data';
import { Menu } from './ui';
import * as liveGit from './live/git';
import { loadProjectLeadChoices, loadSetup } from './live/board';
import { InteractiveSupport, RunMode } from '@lgtm/api/harness_settings';
import { create } from '@bufbuild/protobuf';
import { registrySignIn, verifiedAccountChoices } from './server/signins';
import { PermissionLevel, HarnessChoiceSchema, type HarnessChoice } from '@lgtm/api/agents';
import type { ComponentChildren } from 'preact';
import { interactiveSupportText } from './server/interactive';
import { currentChoices } from './server/agent-records';
import { choiceSignedIn } from './server/harness-signin';
import { LEAD_HARNESSES } from './harnesses';
import type { SessionScope } from './server/sync';
import type { Id, State } from './types';
import { t } from './texts';

/** A model or an effort the project lead can use. */
export interface LeadChoice { id: string; label?: string }
interface ChoiceReport {
  key: string; models?: { options: LeadChoice[] }; efforts?: { options: LeadChoice[] }; reason?: string; effortReason?: string;
}
/** The project lead a new project asks for, as the engine takes it. */
export interface LeadRequest {
  harness: string; account: { _tag: 'named'; accountId: Id }; model?: string; effort?: string; permission: string;
}
export interface ProjectLeadPick { lead: LeadRequest | undefined; why: string | null; fields: ComponentChildren }

export function realLeadChoiceOptions(scope: SessionScope, machineId: string, signInId?: string): readonly HarnessChoice[] {
  const machine = (currentChoices(scope) ?? []).filter((choice) => choice.clientId === machineId);
  const byHarness = new Map(machine.filter((choice) => LEAD_HARNESSES.includes(choice.harness) &&
    choiceSignedIn(choice) && !registrySignIn(scope, choice.signInId)).map((choice) => [choice.harness, choice]));
  const accounts = verifiedAccountChoices(scope, machineId);
  for (const harness of LEAD_HARNESSES) {
    const candidates = accounts.filter((account) => account.harness === harness);
    const account = signInId !== undefined ? candidates.find((row) => row.account === signInId)
      : candidates.find((row) => row.preferred)
      ?? (byHarness.has(harness) ? undefined : candidates[0]);
    if (!account) continue;
    const reported = machine.find((item) => item.harness === harness);
    byHarness.set(harness, create(HarnessChoiceSchema, {
      clientId: machineId, harness, signInId: account.account, interactiveSupport: reported?.interactiveSupport,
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

export function useProjectLead(s: State, machine: Id): ProjectLeadPick {
  const accounts = s.subscriptions.filter((a) => a.enabled && usableSubscription(a) && a.machine === machine && HARNESSES[a.harness]);
  const defaults = s.settings.projectLead || s.setupData?.lead;
  // With no saved lead default, ask the engine which lead is ready, so the
  // dialog does not preselect an account that the engine would refuse.
  const [setupTried, setSetupTried] = useState(false);
  const defaultsKnown = !live.on || !!defaults || !!s.setupData || setupTried;
  useEffect(() => { if (!defaultsKnown) void Promise.resolve(loadSetup()).catch(() => {}).finally(() => setSetupTried(true)); }, []);
  const serviceReady = (!live.on || s.ui.serviceReady === true) && defaultsKnown;
  const [initialized, setInitialized] = useState(serviceReady);
  const preferredAccount = (id?: string) => {
    if (!id) return undefined;
    const matching = accounts.filter((a) => a.harness === id);
    const saved = defaults?.harness === id && defaults?.account?._tag === 'named' ? defaults.account.accountId : undefined;
    return matching.find((a) => a.id === saved) ?? matching.find((a) => a.useForNew) ?? matching[0];
  };
  const initial = () => {
    const harness = defaults?.harness || s.settings.defaultHarness;
    const account = preferredAccount(harness) ?? preferredAccount(accounts[0]?.harness);
    return { harness: account?.harness || '', accountId: account?.id || '',
      model: defaults?.model || s.settings.defaultModel || '', effort: defaults?.effort || s.settings.defaultEffort || '' };
  };
  const [selected, setSelected] = useState(initial);
  useEffect(() => { if (live.on) void liveGit.run('read-project-lead', () => liveGit.refreshAccounts()); }, []);
  useEffect(() => {
    if (serviceReady && !initialized) { setSelected(initial()); setInitialized(true); }
  }, [serviceReady, initialized]);
  const [report, setReport] = useState<ChoiceReport | null>(null);
  const harness = HARNESSES[selected.harness];
  const key = JSON.stringify([selected.harness, selected.accountId, selected.model]);
  const available = accounts.filter((a) => a.harness === selected.harness);
  const accountValid = available.some((a) => a.id === selected.accountId);
  useEffect(() => {
    if (!initialized || accountValid || !accounts.length) return;
    const account = preferredAccount(selected.harness) ?? preferredAccount(accounts[0].harness) ?? accounts[0];
    setSelected({ harness: account.harness, accountId: account.id, model: '', effort: '' });
  }, [initialized, machine, accountValid, accounts.map((a) => a.id + ':' + a.harness).join('|')]);
  useEffect(() => {
    if (!live.on || !initialized || !accountValid) return;
    let current = true;
    loadProjectLeadChoices(selected.harness, selected.accountId, selected.model).then((choices: Omit<ChoiceReport, 'key'>) => {
      if (current) setReport({ key, ...choices });
    }).catch(() => {
      if (current) setReport({ key, models: { options: [] }, efforts: { options: [] }, reason: t('project_lead.use_project_lead.the_harness_could_not_report_its'), effortReason: t('project_lead.use_project_lead.the_harness_could_not_report_its_2') });
    });
    return () => { current = false; };
  }, [key, initialized, accountValid]);
  const pending = live.on && accountValid && report?.key !== key;
  const current = report?.key === key ? report : null;
  const options = (axis: 'models' | 'efforts'): LeadChoice[] => {
    const rows = live.on ? current?.[axis]?.options || [] : (harness?.[axis] || []).map((id) => ({ id, label: id }));
    const allowed = harness?.[axis === 'models' ? 'configuredModels' : 'configuredEfforts'];
    return allowed?.length ? rows.filter((o) => allowed.includes(o.id)) : rows;
  };
  const models = modelOptions(options('models'));
  const efforts = !live.on && harness?.noEffort?.includes(selected.model) ? [] : options('efforts');
  // A different subscription or model can report a different set of efforts.
  // Never submit an old option while its replacement report is pending.
  const model = models.some((o) => o.id === selected.model) ? selected.model : '';
  const effort = efforts.some((o) => o.id === selected.effort) ? selected.effort : '';
  const why = !initialized ? t('project_lead.use_project_lead.reading_the_project_lead_settings') : !accountValid ? t('project_lead.use_project_lead.choose_a_signed_in_subscription_for') : pending ? t('project_lead.use_project_lead.reading_the_project_lead_choices') : null;
  const lead: LeadRequest | undefined = accountValid ? { harness: selected.harness, account: { _tag: 'named', accountId: selected.accountId },
    ...(model ? { model } : {}), ...(effort ? { effort } : {}), permission: defaults?.permission || 'auto' } : undefined;
  // The engine treats the permission of a requested lead as final. It comes from the saved default as the engine reports it.
  const changeHarness = (id: string) => {
    const account = preferredAccount(id);
    setSelected({ harness: id, accountId: account?.id || '', model: '', effort: '' });
  };
  const modelLabel = models.find((o) => o.id === model)?.label || model || t('project_lead.use_project_lead.model');
  const effortLabel = efforts.find((o) => o.id === effort)?.label || effort || t('project_lead.use_project_lead.effort');
  const trigger = (label: string) => <><span class="truncate" title={label}>{label}</span><Icon name="chevron-down" size={12} /></>;
  // The sample dialog names the chosen harness on Harness and the chosen account on Subscription.
  const selectedAccount = available.find((a) => a.id === selected.accountId);
  const harnessIds = LEAD_HARNESSES.filter((id) => accounts.some((account) => account.harness === id));
  const fields = <div class="field new-project-lead">
    <span class="label">{t('project_lead.use_project_lead.project_lead')}</span>
    <div class="new-project-lead-row" role="group" aria-label={t('project_lead.use_project_lead.project_lead')}>
      <Menu class="pick" label={t('project_lead.use_project_lead.harness')} disabled={!initialized || !harnessIds.length} trigger={trigger(harness?.name || t('project_lead.use_project_lead.harness'))} items={harnessIds.map((id) => ({ label: HARNESSES[id]!.name, checked: id === selected.harness, onSelect: () => changeHarness(id) }))} />
      <Menu class="pick" label={t('project_lead.use_project_lead.subscription')} disabled={!initialized || !available.length} trigger={trigger(selectedAccount?.name || t('project_lead.use_project_lead.subscription'))} items={available.map((a) => ({ label: a.name, hint: a.id, checked: a.id === selected.accountId, onSelect: () => setSelected({ ...selected, accountId: a.id, model: '', effort: '' }) }))} />
      <Menu class="pick" label={t('project_lead.use_project_lead.model')} disabled={pending || !models.length} trigger={trigger(modelLabel)} items={[{ label: t('project_lead.use_project_lead.harness_default'), checked: !model, onSelect: () => setSelected({ ...selected, model: '', effort: '' }) }, ...models.map((o) => ({ label: o.label || o.id, checked: o.id === model, onSelect: () => setSelected({ ...selected, model: o.id, effort: '' }) }))]} />
      <Menu class="pick" label={t('project_lead.use_project_lead.effort')} disabled={pending || !efforts.length} trigger={trigger(effortLabel)} items={[{ label: t('project_lead.use_project_lead.harness_default'), checked: !effort, onSelect: () => setSelected({ ...selected, effort: '' }) }, ...efforts.map((o) => ({ label: o.label || o.id, checked: o.id === effort, onSelect: () => setSelected({ ...selected, effort: o.id }) }))]} />
    </div>
    {pending && <span class="muted" aria-live="polite">{t('project_lead.use_project_lead.reading_the_project_lead_choices')}</span>}
    {live.on && !pending && !models.length && <span class="muted">{current?.reason || t('project_lead.use_project_lead.this_harness_did_not_report_available')}</span>}
    {live.on && !pending && !efforts.length && <span class="muted">{current?.effortReason || t('project_lead.use_project_lead.this_model_did_not_report_an')}</span>}
  </div>;
  return { lead, why, fields };
}
