import { LocalModelFailure } from '@lgtm/api/model_defaults';
import { modelOptions } from './model-options';
// The harnesses of a real workspace: what each machine found, and what each harness described about itself.
// Every harness is shown the same way. The server sends one choice record for each machine and harness pair.
import { HarnessDescriptionFailure, type HarnessChoice, type HarnessOption } from '@lgtm/api/agents';
import { FailedRunnerRequestKind } from '@lgtm/api/runners';
import { LevelMode } from '@lgtm/api/agent_files';
import { HarnessInstallState, type ReadOwnSettingsResponse } from '@lgtm/api/harness_settings';
import { useEffect, useRef, useState } from 'preact/hooks';
import { Icon, cx, href, parseRoute, store } from './lib';
import { modelName } from './model-policy';
import { HARNESSES, HARNESS_ORDER, byId } from './data';
import * as act from './actions';
import { runsAgents } from './server/tests';
import { agentHarnessDescription, currentChoices, currentMachine, harnessMissing } from './server/agent-records';
import { choiceSignedIn, machineOnlySignIn } from './server/harness-signin';
import { agentFilesOffered, saveDocument, staleSave } from './server/agent-files';
import { followHarnessInstall, harnessSettingsOffered, installHarness, readOwnSettings, useHarnessSettings } from './server/harness-settings';
import { interactiveSupportText } from './server/interactive';
import * as server from './server/sync';
import type { Agent, DialogState, Machine, State } from './types';
import { registryProblemOn, type SignIn } from './server/signins';
import { accountStateWord, AddSignInButton, SignInsSeg, signInsOffered, useSignIns, workingOn } from './signins';
import { settingsOffered } from './server/settings';
import { HarnessDefaults, useSaveHarnessDefaults } from './models';
import { CodeBox, Dialog, registerDialog } from './ui';
import { t } from './texts';
import { useRegistry, harnessId } from './server/registry';
import { SUPPORTED } from './screens/harness-catalog';

/** The harnesses that can run a lead today, in the order the website offers them. */
export const LEAD_HARNESSES = HARNESS_ORDER;

/** The harnesses whose pinned downloads the runner can install. */
const INSTALLABLE_HARNESSES: readonly string[] = ['claude', 'codex', 'antigravity', 'cursor', 'opencode'];

export const harnessName = (id: string): string => HARNESSES[id]?.name ?? id;

/** The choice records of the current session, or none before the first snapshot. */
function choices(): readonly HarnessChoice[] {
  const scope = server.captureSession();
  return (scope && currentChoices(scope)) ?? [];
}

function choiceOf(list: readonly HarnessChoice[], runnerId: string, harness: string): HarnessChoice | undefined {
  return list.find((choice) => choice.runnerId === runnerId && choice.harness === harness);
}

/** The state of one harness on one machine, as a word and a tone. */
function signInState(machine: Machine, harness: string, choice: HarnessChoice | undefined, accounts: readonly SignIn[]):
  { word: string; tone: 'success' | 'warn' | 'error' | null; fromAccount?: boolean } {
  if (harness === 'opencode' && choice?.result.case === 'description') {
    if (machine.status !== 'online') return { word: t('signins.state.not_checked'), tone: null };
    const description = choice.result.value;
    if (description.signedIn && description.models.length) return { word: t('harnesses.local.ready'), tone: 'success' };
    const failure = description.localModelFailure;
    const word = failure === LocalModelFailure.AUTHORIZATION ? t('harnesses.local.refused')
      : failure === LocalModelFailure.MODELS_PATH ? t('harnesses.local.path')
      : failure === LocalModelFailure.EMPTY ? t('harnesses.local.empty') : t('harnesses.local.unavailable');
    return { word, tone: 'warn' };
  }
  if (workingOn(accounts, harness, machine.id)) return { word: t('harnesses.state.signed_in'), tone: 'success', fromAccount: true };
  const problem = registryProblemOn(accounts, harness, machine.id, choice?.signInId);
  if (problem) return { ...accountStateWord(problem, machine.id), fromAccount: true };
  const missing = harnessMissing(machine, harness, !!choice);
  if (missing) return { word: t('signins.state.not_checked'), tone: null };
  const result = choice?.result;
  if (result?.case === 'description') {
    if (machineOnlySignIn(choice)) return { word: t('signins.machine_only'), tone: 'warn' };
    return choiceSignedIn(choice) ? { word: t('harnesses.state.signed_in'), tone: 'success' } : { word: t('harnesses.state.signed_out'), tone: 'warn' };
  }
  if (result?.case === 'failure') {
    if (result.value === HarnessDescriptionFailure.SIGNED_OUT) return { word: t('harnesses.state.signed_out'), tone: 'warn' };
    if (result.value === HarnessDescriptionFailure.ADAPTER_MISSING) return { word: t('harnesses.state.adapter_missing'), tone: 'error' };
    return { word: t('harnesses.state.description_errored'), tone: 'error' };
  }
  return { word: t('harnesses.state.not_described'), tone: null };
}

/** The machine's harness state for its Machines row: the version the scan found, and the sign-in. */
export function machineHarnessLine(machine: Machine, harness: string, accounts: readonly SignIn[]): { text: string; icon: string; tone: string } {
  const version = machine.harnesses?.[harness];
  const choice = choiceOf(choices(), machine.id, harness);
  const missing = harnessMissing(machine, harness, !!choice);
  const state = signInState(machine, harness, choice, accounts);
  return {
    text: missing && !state.fromAccount ? state.word + ' · ' + t('service.machine_detail.not_installed')
      : [version, state.word].filter(Boolean).join(' · '),
    icon: state.tone === 'success' ? 'circle-check' : 'circle-alert',
    tone: state.tone ? state.tone + '-text' : 'faint',
  };
}

/** The supported harnesses and any other harnesses the machine reported. */
export function machineHarnesses(machine: Machine): string[] {
  return ordered([...HARNESS_ORDER, ...reportedHarnesses(machine)]);
}

/** The harnesses a machine found or described. */
function reportedHarnesses(machine: Machine): string[] {
  const found = Object.keys(machine.harnesses ?? {});
  const described = choices().filter((choice) => choice.runnerId === machine.id).map((choice) => choice.harness);
  return [...found, ...described];
}

function ordered(ids: Iterable<string>): string[] {
  const unique = [...new Set(ids)];
  const rank = (id: string) => {
    const i = LEAD_HARNESSES.indexOf(id);
    return i < 0 ? LEAD_HARNESSES.length : i;
  };
  return unique.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

const labelOf = (list: readonly HarnessOption[], id: string | null | undefined) => {
  if (!id) return undefined;
  const label = list.find(o => o.id === id)?.label || id;
  return label[0]!.toUpperCase() + label.slice(1);
};

/**
 * What an agent runs: its harness, the model and effort it uses, and its permission level. A model or an effort
 * that the agent leaves to the harness is not named.
 */
export function agentRunsLine(_s: State, agent: Agent): string {
  const scope = server.captureSession();
  const description = scope ? agentHarnessDescription(scope, agent.id) : undefined;
  const model = agent.model ? description?.models.find((o) => o.id === agent.model) : undefined;
  const efforts = model?.efforts ?? (agent.model ? [] : description?.defaultModelEfforts ?? []);
  return [
    harnessName(agent.harness),
    agent.model ? model?.label && model.label !== agent.model ? model.label : modelName(agent.harness, agent.model) : undefined,
    labelOf(efforts, agent.effort),
    agent.permission || undefined,
  ].filter(Boolean).join(' · ');
}

const scans = new WeakMap<server.SessionScope, Map<string, () => void>>();

function scanInventory(scope: server.SessionScope, machine: Machine) {
  const record = currentMachine(scope, machine.id);
  return new Map(record?.harnessesScanned
    ? record.harnesses.map(({ harness, version, path }) => [harness, { version, path }] as const)
    : Object.entries(machine.harnesses ?? {}).map(([harness, version]) => [harness, { version: version ?? undefined, path: undefined }] as const));
}

/** Reports the changes published for a machine after a scan is requested. */
export async function rescanHarnesses(machine: Machine): Promise<void> {
  const scope = server.captureSession();
  if (!scope || machine.status !== 'online') return;
  const pending = scans.get(scope) ?? new Map<string, () => void>();
  scans.set(scope, pending);
  pending.get(machine.id)?.();
  const before = scanInventory(scope, machine);
  const priorFailures = new Set(machine.failedRequests?.map(({ id }) => id));
  let queued = false;
  const stop = () => {
    unwatch();
    clearTimeout(timer);
    scope.signal.removeEventListener('abort', stop);
    pending.delete(machine.id);
  };
  const report = () => {
    if (!queued || !scope.isCurrent() || !server.machineWatchReady(scope)) return;
    const later = store.state.machines.find(({ id }) => id === machine.id);
    if (!later || later.status !== 'online' || later.failedRequests?.some(({ id, kind }) =>
      kind === FailedRunnerRequestKind.SCAN_HARNESSES && !priorFailures.has(id))) {
      stop();
      return;
    }
    const after = scanInventory(scope, later);
    const changes: string[] = [];
    for (const harness of ordered([...before.keys(), ...after.keys()])) {
      const old = before.get(harness);
      const latest = after.get(harness);
      const name = harnessName(harness);
      if (!latest) changes.push(t('harnesses.scan.removed', { harness: name }));
      else if (!old) changes.push(latest.version
        ? t('harnesses.scan.added_with_version', { harness: name, version: latest.version })
        : t('harnesses.scan.added', { harness: name }));
      else {
        if (old.version !== latest.version) {
          const unknown = t('harnesses.scan.unknown_version');
          changes.push(t('harnesses.scan.version_changed', { harness: name, before: old.version ?? unknown, after: latest.version ?? unknown }));
        }
        if (old.path !== latest.path) changes.push(t('harnesses.scan.location_changed', { harness: name }));
      }
    }
    if (!changes.length) return;
    stop();
    act.toast(t('harnesses.scan.changes_for_machine', { machine: later.name, changes: changes.join(' ') }));
  };
  const unwatch = server.observeWatchUpdates(scope, report);
  // The command is queued for up to two minutes. The feed does not identify an unchanged scan.
  const timer = setTimeout(stop, 120_000);
  pending.set(machine.id, stop);
  scope.signal.addEventListener('abort', stop, { once: true });
  try {
    await server.scanRunnerHarnesses(scope, machine.id);
    if (!scope.isCurrent() || pending.get(machine.id) !== stop) return;
    queued = true;
    act.toast(t('harnesses.scan.requested_for_machine', { machine: machine.name }));
    report();
  } catch (error) {
    if (pending.get(machine.id) !== stop) return;
    stop();
    if (scope.isCurrent()) act.toast(server.reason(error), 'error');
  }
}

const joined = (list: readonly HarnessOption[]) => list.map((o) => o.label || o.id).join(', ');

function MachineHarness({ machine, harness, choice, install, accounts }: { machine: Machine; harness: string; choice: HarnessChoice | undefined; install: boolean; accounts: readonly SignIn[] }) {
  const missing = harnessMissing(machine, harness, !!choice);
  const state = signInState(machine, harness, choice, accounts);
  const scope = server.captureSession();
  const program = scope && currentMachine(scope, machine.id)?.harnesses.find((item) => item.harness === harness);
  const version = program?.version ?? machine.harnesses?.[harness];
  const description = !missing && choice?.result.case === 'description' ? choice.result.value : undefined;
  return <div class="svc-seg" role="group" aria-label={machine.name}>
    <h3 class="svc-seg-title">{machine.name}</h3>
    <dl class="dl">
      <dt>{t(harness === 'opencode' ? 'harnesses.local.status' : 'harnesses.machine.sign_in')}</dt>
      <dd class={cx(state.tone === 'success' && 'success-text', state.tone === 'warn' && 'warn-text', state.tone === 'error' && 'error-text')}>
        {state.word}{!missing && !state.fromAccount && choice?.adapterRefusal && <> · {choice.adapterRefusal}</>}
        {!missing && !state.fromAccount && machineOnlySignIn(choice) && signInsOffered() && <div>
          <button type="button" class="btn sm" disabled={machine.status !== 'online'}
            onClick={() => act.openDialog({ type: 'sign-in-add', harness, machine: machine.id })}>
            {t('setup.agents.signin.terminal')}
          </button>
          {machine.status !== 'online' && <span>{t('service.add_subscription.name_is_offline', { name: machine.name })}</span>}
        </div>}
      </dd>
      <dt>{t('harnesses.machine.version')}</dt>
      <dd>{missing ? <span class="muted">{t('service.add_subscription.name_is_not_installed_on_this', { name: harnessName(harness) })}</span>
        : version ? <span class="mono">{version}</span> : <span class="muted">{t(program ? 'harnesses.machine.not_reported' : 'harnesses.machine.not_found')}</span>}</dd>
      {harnessSettingsOffered() && choice && <>
        <dt>{t('service.harnesses.interactive')}</dt>
        <dd>{interactiveSupportText(choice.interactiveSupport)}</dd>
      </>}
      {program?.path && <>
        <dt>{t('service.harnesses.install_location')}</dt>
        <dd><code style={{ overflowWrap: 'anywhere' }}>{program.path}</code></dd>
      </>}
      {description && <>
        <dt>{t('harnesses.machine.adapter')}</dt>
        <dd>{description.adapterVersion ? <span class="mono">{description.adapterVersion}</span> : <span class="muted">{t('harnesses.machine.not_reported')}</span>}</dd>
        <dt>{t('harnesses.machine.models')}</dt>
        <dd>
          <ul class="svc-lines">
            {harness !== 'opencode' && <li>
              <b>{t('dialogs.real_new_project.harness_default')}</b>
              <span class="muted" title={joined(description.defaultModelEfforts)}>{joined(description.defaultModelEfforts)}</span>
            </li>}
            {modelOptions(description.models).map((model) => <li key={model.id}>
              <b>{model.label || model.id}</b>
              <span class="muted" title={joined(model.efforts)}>{joined(model.efforts)}</span>
            </li>)}
          </ul>
        </dd>
        <dt>{t('harnesses.machine.permission_modes')}</dt>
        <dd>{description.modes.length ? joined(description.modes) : <span class="muted">{t('harnesses.machine.not_reported')}</span>}</dd>
      </>}
    </dl>
    {install && <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'real-harness-install', harness, machine: machine.id })}>
      {t('harness_catalog.install_harness.install_on_name', { name: machine.name })}
    </button>}
    {description?.cut && <p class="muted" style="margin-top:var(--space-2)">{t('harnesses.machine.cut')}</p>}
  </div>;
}

/** The Harnesses page of a real workspace. */
export function RealHarnesses({ s }: { s: State }) {
  const selected = parseRoute().query.get('harness');
  useEffect(() => {
    if (!selected) return;
    const card = document.getElementById('harness-' + selected);
    const list = card?.parentElement;
    const heading = card?.querySelector('h2');
    if (!list || !heading) return;
    // Accounts and machine reports may arrive after navigation. Keep the heading
    // in view while cards above it expand, until the owner begins interacting.
    const reveal = () => heading.scrollIntoView({ block: 'start' });
    const observer = new ResizeObserver(reveal);
    observer.observe(list);
    const controller = new AbortController();
    const stop = () => { observer.disconnect(); controller.abort(); };
    for (const event of ['wheel', 'touchstart', 'keydown', 'pointerdown']) {
      window.addEventListener(event, stop, { capture: true, passive: true, signal: controller.signal });
    }
    reveal();
    return stop;
  }, [selected]);
  const list = choices();
  const offered = harnessSettingsOffered();
  const scope = server.captureSession();
  const signIns = useSignIns(scope).rows;
  const catalogue = useRegistry(scope);
  const [picked, setPicked] = useState('');
  const selectedEntry = catalogue.agents.find((e) => e.id === picked) ?? catalogue.agents[0];
  const settings = useHarnessSettings(scope);
  const saving = useSaveHarnessDefaults(settings);
  const ids = ordered([
    ...HARNESS_ORDER,
    ...(settings?.harnesses.map((item) => item.harness) ?? []),
    ...s.machines.flatMap(reportedHarnesses),
    ...signIns.map((x) => x.harness),
  ]);
  const online = s.machines.some((m) => m.status === 'online');
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{t('service.harnesses.harnesses')}</h1>
        <span class="grow" />
        <button type="button" class="btn" disabled={!online} onClick={() => { for (const machine of s.machines) void rescanHarnesses(machine); }}>
          <Icon name="refresh-cw" size={14} />
          {t('service.machines.scan_harnesses_again')}
        </button>
      </div>
      <div data-main>
        {catalogue.error && <p role="alert">{catalogue.error} <button type="button" class="btn sm" onClick={catalogue.retry}>{t('signins.retry')}</button></p>}
        {selectedEntry && <section class="svc-card svc-seg">
          <label for="registry-agent">{t('signins.registry_agent')}</label>
          <select id="registry-agent" class="select" value={selectedEntry.id} onChange={(event) => setPicked(event.currentTarget.value)}>
            {catalogue.agents.map((agent) => <option key={agent.id} value={agent.id}>{agent.name}</option>)}
          </select>
          <button class="btn primary" disabled={!online} onClick={() => act.openDialog({type:'agent-sign-in', harness:harnessId(selectedEntry), registryId:selectedEntry.id, registryName:selectedEntry.name, another:true})}>{t('auth.first_run.sign_in')}</button>
        </section>}
        {offered && settingsOffered() && <section class="svc-card svc-card-defaults"><div class="svc-seg">
          <h3 class="svc-seg-title">{t('service.harnesses.defaults_for_new_project_leads')}</h3>
          <a class="link" href={href('/settings?section=models')}>{t('service.harnesses.open_models')}</a>
        </div></section>}
        {ids.map((harness) => {
          const entry = catalogue.agents.find((e) => harnessId(e) === harness);
          const updatable = offered ? s.machines.filter((m) => canUpdate(m, harness)) : [];
          const installable = offered ? s.machines.filter((m) => canInstall(m, harness)) : [];
          const machines = s.machines.filter((m) => reportedHarnesses(m).includes(harness) || installable.includes(m) || workingOn(signIns, harness, m.id) > 0 || registryProblemOn(signIns, harness, m.id));
          const signedIn = machines.filter((m) => {
            const choice = choiceOf(list, m.id, harness);
            return signInState(m, harness, choice, signIns).tone === 'success';
          }).length;
          return <section key={harness} id={'harness-' + harness} class="svc-harness svc-card" aria-label={harnessName(harness)}>
            <div class="section-head svc-card-head">
              <h2>{harnessName(harness)}</h2>
              <span class={cx('badge outline', !signedIn && 'warn')}>{t(harness === 'opencode' ? 'harnesses.local.count' : 'harnesses.card.signed_in_on', { count: signedIn })}</span>
              <span class="grow" />
              {updatable.length > 0 && <button type="button" class="btn sm" onClick={() => act.openDialog({
                type: 'real-harness-install', harness, update: true, machine: updatable.length === 1 ? updatable[0]?.id : undefined,
              })}><Icon name="refresh-cw" size={13} />{t(harness === 'opencode' ? 'harnesses.local.configure' : 'harness_settings.update')}</button>}
              {harness === 'opencode' ? null : entry ? <button type="button" class="btn sm" disabled={!online} onClick={() => act.openDialog({type:'agent-sign-in', harness, registryId:entry.id, registryName:entry.name, another:true})}>{t('service.harnesses.add_account')}</button>
                : catalogue.loading || catalogue.error ? <AddSignInButton harness={harness} />
                : installable.length > 0 && signInsOffered() && (harness === 'claude' || harness === 'codex')
                ? <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'real-harness-install', harness, forAccount: true })}>
                  <Icon name="plus" size={13} />{t('service.harnesses.add_account')}
                </button>
                : <AddSignInButton harness={harness} />}
            </div>
            {offered && <HarnessDefaults settings={settings} harness={harness} {...saving} />}
            {machines.map((m) => <MachineHarness key={m.id} machine={m} harness={harness} choice={choiceOf(list, m.id, harness)} install={installable.includes(m)} accounts={signIns} />)}
            {machines.length === 0 && <div class="svc-seg"><p class="muted">{t('harnesses.card.on_no_machine')}</p></div>}
            {harness !== 'opencode' && <SignInsSeg s={s} harness={harness} />}
          </section>;
        })}
      </div>
    </div>
  </div>;
}

/** True when Studio can install a pinned harness that the online machine's scan did not find. */
export function canInstall(machine: Machine, harness: string): boolean {
  return INSTALLABLE_HARNESSES.includes(harness) && machine.status === 'online' &&
    harnessMissing(machine, harness, false);
}

function canUpdate(machine: Machine, harness: string): boolean {
  return INSTALLABLE_HARNESSES.includes(harness) && machine.status === 'online' &&
    runsAgents(machine) && !!machine.harnesses?.[harness];
}

function InstallHarnessDialog({ s, d }: { s: State; d: DialogState }) {
  const harness: string = d.harness;
  const update = d.update === true;
  const local = harness === 'opencode';
  const [address, setAddress] = useState('');
  const [key, setKey] = useState('');
  const eligible = update ? canUpdate : canInstall;
  const progress = t(update ? 'harness_settings.updating' : 'service.add_subscription.installing');
  const [scope] = useState(server.captureSession);
  const [machineId, setMachineId] = useState<string | undefined>(d.machine);
  const [stage, setStage] = useState<'recipe' | 'requested' | 'import'>('recipe');
  const [installId, setInstallId] = useState('');
  const [output, setOutput] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState<ReadOwnSettingsResponse>();
  const readController = useRef<AbortController | null>(null);
  const machine = byId(s.machines, machineId);
  const record = scope && machine && currentMachine(scope, machine.id);
  const installed = !!record && record.harnesses.some((item) => item.harness === harness && !!item.version);
  const current = () => scope?.isCurrent() && store.state.dialog === d;
  useEffect(() => () => readController.current?.abort(), []);
  useEffect(() => {
    if (!local && !update && stage === 'requested' && !installId && installed) setStage('import');
  }, [stage, installId, installed, update]);
  useEffect(() => {
    if (!scope || !installId) return;
    const controller = new AbortController();
    const decoder = new TextDecoder();
    void followHarnessInstall(scope, installId, controller.signal, ({ state, output }) => {
      if (!current()) return;
      setOutput(decoder.decode(output));
      if (state === HarnessInstallState.INSTALLED) setStage('import');
      if (state === HarnessInstallState.FAILED) {
        setStage('recipe');
        setInstallId('');
        setError(t(local ? 'harnesses.local.unavailable' : update ? 'harness_settings.update_failed' : 'harness_settings.install_failed'));
      }
    }).catch((failure) => {
      if (!controller.signal.aborted && current()) setError(server.reason(failure));
    });
    return () => controller.abort();
  }, [scope, installId, update]);

  const finish = (id: string) => {
    if (d.forAccount) act.openDialog({ type: 'sign-in-add', harness, machine: id });
    else act.closeDialog();
  };
  const install = async () => {
    if (!scope || !machine || pending || !eligible(machine, harness)) return;
    setPending(true);
    setError('');
    setOutput('');
    try {
      const receipt = await installHarness(scope, machine.id, harness, update, address.trim(), key);
      if (current()) {
        setInstallId(receipt.installId);
        setStage('requested');
      }
    } catch (failure) {
      if (current()) setError(server.reason(failure));
    } finally {
      if (current()) setPending(false);
    }
  };
  const read = async () => {
    if (!scope || !machine || pending) return;
    const controller = new AbortController();
    readController.current = controller;
    setPending(true);
    setError('');
    setPreview(undefined);
    try {
      const result = await readOwnSettings(scope, machine.id, harness, controller.signal);
      if (current()) setPreview(result);
    } catch (failure) {
      if (current()) setError(server.reason(failure));
    } finally {
      if (current()) setPending(false);
    }
  };
  const importPreview = async () => {
    if (!scope || !machine || !preview?.found || pending) return;
    setPending(true);
    setError('');
    try {
      await saveDocument(scope, {}, preview.baseRevision, harness, preview.merged, LevelMode.UNSPECIFIED);
      if (current()) finish(machine.id);
    } catch (failure) {
      if (current()) {
        if (staleSave(failure)) setPreview(undefined);
        setError(staleSave(failure) ? t('agent_files.not_saved_changed') : server.reason(failure));
      }
    } finally {
      if (current()) setPending(false);
    }
  };
  const close = () => { if (!pending) act.closeDialog(); };
  const title = t(update ? 'harness_settings.update_name' : d.forAccount ? 'service.add_subscription.add_account_name' : 'harness_catalog.install_harness.install_name', { name: harnessName(harness) });
  if (!machine && !machineId) return <Dialog title={title} onClose={close} foot={
    <button type="button" class="btn" onClick={close}>{t('service.add_subscription.cancel')}</button>
  }>
    <h3>{t('service.add_subscription.machine')}</h3>
    <div class="svc-rows">
      {s.machines.filter((item) => update ? canUpdate(item, harness) : canInstall(item, harness) || (item.status === 'online' && reportedHarnesses(item).includes(harness))).map((item) =>
        <button key={item.id} type="button" class="btn" onClick={() => update || canInstall(item, harness) ? setMachineId(item.id) : finish(item.id)}>
          {canInstall(item, harness) ? t('harness_catalog.install_harness.install_on_name', { name: item.name }) : item.name}
        </button>)}
    </div>
  </Dialog>;

  const updated = (update || local) && stage === 'import';
  const importing = !update && stage === 'import';
  const importOffered = !local && agentFilesOffered();
  const importLabel = t('harness_settings.import_from', { machine: machine?.name ?? '' });
  return <Dialog title={title} onClose={close} foot={<>
    {updated ? <button type="button" class="btn primary" onClick={close}>{t('service.add_subscription.done')}</button>
    : importing && machine ? <>
      <button type="button" class="btn" onClick={() => finish(machine.id)} disabled={pending}>{t('harness_settings.skip')}</button>
      {importOffered && (preview?.found
        ? <button type="button" class="btn primary" onClick={() => void importPreview()} disabled={pending}>{t('harness_settings.import')}</button>
        : <button type="button" class="btn primary" onClick={() => void read()} disabled={pending || !!preview}>{importLabel}</button>)}
    </> : <>
      <button type="button" class="btn" onClick={close} disabled={pending}>{t('service.add_subscription.cancel')}</button>
      {stage === 'recipe' && <button type="button" class="btn primary" onClick={() => void install()} disabled={pending || !machine || !eligible(machine, harness) || (local && !address.trim())}>
        {pending ? progress : t(local ? 'harnesses.local.configure' : update ? 'harness_settings.update' : 'service.add_subscription.install')}
      </button>}
    </>}
  </>}>
    {machine ? <>
      {updated ? <p class="success-text" role="status">{t(update ? 'harness_settings.updated' : 'harness_settings.installed_on', { machine: machine.name })}</p>
      : importing ? <>
        <p class="success-text" role="status">{t('harness_settings.installed_on', { machine: machine.name })}</p>
        {importOffered && <h3>{importLabel}</h3>}
        {preview && (preview.found ? <>
          <p class="mono">{preview.source}</p>
          <CodeBox label={t('harness_settings.import_preview')} text={preview.merged} />
          <h4>{t('harness_settings.left_out')}</h4>
          {preview.leftOut.length ? <ul>{preview.leftOut.map((key) => <li key={key}><code>{key}</code></li>)}</ul>
            : <p class="muted">{t('service.project_settings.none')}</p>}
        </> : <p role="status">{t('harness_settings.no_settings_file')}</p>)}
      </> : <>
        <p>{machine.name}</p>
        {update && !local && <>
          <p>{t('harness_settings.update_version', { version: machine.harnesses?.[harness] ?? '—' })}</p>
          <p>{t('harness_settings.update_info')}</p>
        </>}
        {local && stage === 'recipe' && <>
          <p>{t('harnesses.local.platform')}</p>
          <label for="local-model-base">{t('harnesses.local.address')}</label>
          <input id="local-model-base" class="input" type="url" value={address} onInput={e => setAddress(e.currentTarget.value)} />
          <label for="local-model-key">{t('harnesses.local.key')}</label>
          <input id="local-model-key" class="input" type="password" autoComplete="new-password" maxLength={4096} value={key} onInput={e => setKey(e.currentTarget.value)} />
        </>}
        <InstallRecipe harness={harness} os={record?.os} arch={record?.arch} />
        {(pending || stage === 'requested') && <p role="status">{progress}</p>}
      </>}
    </> : <p role="alert">{t('harness_settings.machine_unavailable')}</p>}
    {output && <CodeBox text={output} label={t('service.add_subscription.install_output')} />}
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}
registerDialog('real-harness-install', InstallHarnessDialog);

// These are display copies of the release facts in the runner's adapter pins.
// The machine chooses and verifies its own archive when it handles InstallHarness.
const claudeRelease = 'https://github.com/agentclientprotocol/claude-agent-acp/releases';
const codexRelease = 'https://github.com/openai/codex/releases';
const ripgrepRelease = 'https://github.com/BurntSushi/ripgrep/releases';
const pinFacts = {
  localSearch: ['ripgrep', '1.18.0', 'https://www.npmjs.com/package/@vscode/ripgrep-linux-x64', 'MIT / Unlicense', 'https://registry.npmjs.org/@vscode/ripgrep-linux-x64/-/'],
  opencode: ['OpenCode', '1.19.6', 'https://opencode.ai', 'MIT', 'https://registry.npmjs.org/opencode-linux-x64/-/'],
  claudeBundle: [t('harnesses.pin_facts.claude_code_2_1_355_claude'), '0.119.2', claudeRelease + '/tag/v0.119.2', t('harnesses.pin_facts.apache_2_0_anthropic_terms'), claudeRelease + '/download/v0.119.2/'],
  codexAdapter: [t('harnesses.codex_adapter.codex_acp_adapter'), '2.12.1', 'https://www.npmjs.com/package/@agentclientprotocol/codex-acp/v/2.12.1', t('harnesses.codex_adapter.apache_2_0'), 'https://registry.npmjs.org/@agentclientprotocol/codex-acp/-/'],
  codexProgram: [t('harnesses.pin_display.codex'), '0.172.0', codexRelease + '/tag/rust-v0.172.0', t('harnesses.pin_facts.apache-2_0'), codexRelease + '/download/rust-v0.172.0/'],
  codexHost: [t('harnesses.pin_facts.codex_tool_host'), '0.172.0', codexRelease + '/tag/rust-v0.172.0', t('harnesses.pin_facts.apache-2_0'), codexRelease + '/download/rust-v0.172.0/'],
  bwrap: ['bubblewrap', t('harnesses.pin_facts.0_172_0'), 'https://github.com/containers/bubblewrap', 'LGPL-2.0-or-later', codexRelease + '/download/rust-v0.172.0/'],
  node: [t('harnesses.pin_display.node_js'), '26.13.1', 'https://nodejs.org/dist/v26.13.1/', 'MIT', 'https://nodejs.org/dist/v26.13.1/'],
  ripgrep: ['ripgrep', '15.2.0', ripgrepRelease + '/tag/15.2.0', t('harnesses.pin_facts.mit'), ripgrepRelease + '/download/15.2.0/'],
  cursor: [t('harnesses.cursor.name'), '2026.12.02-5c6ebdc', 'https://cursor.com/docs/cli/installation', t('harnesses.cursor.cursor_terms'), 'https://downloads.cursor.com/lab/2026.12.02-5c6ebdc/'],
} as const;

const installPins: readonly (readonly [string, string, keyof typeof pinFacts, string, string, string?])[] = [
  ['opencode', 'linux-amd64', 'opencode', 'opencode-linux-x64-1.19.6.tgz', '378f7ba827c63e61390e35b9b26336c56b202bfe71a531cd10b488da771321ff'],
  ['cursor', 'linux-amd64', 'cursor', 'agent-cli-package.tar.gz', '1c862771d9ca8e9a41c6837f72f442d829a3883b97432100b4615ea4495ee0a0', 'linux/x64/'],
  ['cursor', 'linux-arm64', 'cursor', 'agent-cli-package.tar.gz', '5b1ec6f3b3653ff71e69e4ad835bbee44dac839ec229e6160c97687bbb38e2ff', 'linux/arm64/'],
  ['cursor', 'darwin-arm64', 'cursor', 'agent-cli-package.tar.gz', '6b96bc56d27652673462397e17c977db6560405646c226335e1c2a4d3694cfb9', 'darwin/arm64/'],
  ['codex', '', 'codexAdapter', 'codex-acp-2.12.1.tgz', 'eb0823ed12856193624dd1aeaf293f4fe63d4d44ef82666a35a4567923986cce'],
  ['claude', 'darwin-arm64', 'claudeBundle', 'claude-agent-acp-darwin-arm64.zip', '0a17566de066e66845f328516ac9aa0bb9831c9abc3232efdf8762359d4ef294'],
  ['claude', 'darwin-amd64', 'claudeBundle', 'claude-agent-acp-darwin-x64.zip', 'f6fe77f61ccb7c2e723fcd554c1c244cdce3332d2817c32ccbc7a6eb61d52021'],
  ['claude', 'linux-arm64', 'claudeBundle', 'claude-agent-acp-linux-arm64.tar.gz', 'aabd21e155e23adcc9ee79eb832ea5da3f7a5abf163638472b762c7c2a47cf64'],
  ['claude', 'linux-amd64', 'claudeBundle', 'claude-agent-acp-linux-x64.tar.gz', 'ab2a823c1f5d6c724b2fdea075ee8c7998f4a0507357d574c94f01cd71d36979'],
  ['claude', 'linux-arm64', 'claudeBundle', 'claude-agent-acp-linux-arm64-musl.tar.gz', 'f608095ad8607143fdddb5b4ddb9153c0bebe5f8a3fa1f46e50aa973fe7000bf'],
  ['claude', 'linux-amd64', 'claudeBundle', 'claude-agent-acp-linux-x64-musl.tar.gz', '1dcbdc0f06caa7123a9ce8fc17dbed25965ce3e2b8ca01cc40af0ded644d0fd8'],
  ['codex', 'linux-amd64', 'node', 'node-v26.13.1-linux-x64.tar.gz', '518674de2b621728a5e4486f5fb3b7d2900bb3cc4aa97969edaa463db99f9778'],
  ['codex', 'linux-arm64', 'node', 'node-v26.13.1-linux-arm64.tar.gz', '80a330b35415382878df18d41afbd106ea89bfb3be0087d6608e289a14c5cc7d'],
  ['codex', 'darwin-arm64', 'node', 'node-v26.13.1-darwin-arm64.tar.gz', 'aec2514ea1ceb2ba52455e9ec65986f6749a06dd759e5db2a72e6889668c9735'],
  ['codex', 'linux-amd64', 'codexProgram', 'codex-x86_64-unknown-linux-musl.tar.gz', 'a2342a8f7f68f088be30620ccfe9cb84162c93a6b56177855961cda3ed6be392'],
  ['codex', 'linux-arm64', 'codexProgram', 'codex-aarch64-unknown-linux-musl.tar.gz', '0b99526c185a4425fe96a2214fb7b6a6a7f7c1471883b7afbebe97e15e83e79e'],
  ['codex', 'darwin-arm64', 'codexProgram', 'codex-aarch64-apple-darwin.tar.gz', 'bd121f8abd6b28b3fc476da04a348e25a83e89eda19d39107f68f8e966053092'],
  ['codex', 'linux-amd64', 'codexHost', 'codex-code-mode-host-x86_64-unknown-linux-musl.tar.gz', '20b0a4bcf332415a5997914c943d04af6c3627af0c379fdbf65400550e352bb4'],
  ['codex', 'linux-arm64', 'codexHost', 'codex-code-mode-host-aarch64-unknown-linux-musl.tar.gz', 'b6637ebaa353ea3a934d40e3751289a9a39ed81cf96fe3fa3afea11e3840dc68'],
  ['codex', 'darwin-arm64', 'codexHost', 'codex-code-mode-host-aarch64-apple-darwin.tar.gz', 'eab24f88e6e20c881d8c11b7f70ee220fd19a94c586ec6bcead12a20e02cb6e4'],
  ['codex', 'linux-amd64', 'bwrap', 'bwrap-x86_64-unknown-linux-musl.tar.gz', 'e3968d3fdca4d9e078c118a52b2d0d76c7b55a03fc012cc210c544e9e60561d8'],
  ['codex', 'linux-arm64', 'bwrap', 'bwrap-aarch64-unknown-linux-musl.tar.gz', '930aa531c655619af55ba6ea0323bb739ffeb33a2fafd509c5b9a1706718b305'],
  ['opencode', 'linux-amd64', 'localSearch', 'ripgrep-linux-x64-1.18.0.tgz', '8cc06e25e29f9c258ee9a09eecd7707c1ea2e99d9e76151e53dbe39f8d6b4a09'],
  ['codex', 'linux-amd64', 'ripgrep', 'ripgrep-15.2.0-x86_64-unknown-linux-musl.tar.gz', '33e15bcf1624b25cdd2a55813a47a2f95dbe126268203e76aa6a585d1e7b149c'],
  ['codex', 'linux-arm64', 'ripgrep', 'ripgrep-15.2.0-aarch64-unknown-linux-gnu.tar.gz', 'a740b91c82eaf9914cfedd353572f2791cbe0162c84101ee0951058f4dcbc90d'],
  ['codex', 'darwin-arm64', 'ripgrep', 'ripgrep-15.2.0-aarch64-apple-darwin.tar.gz', '3750b2e93f37e0c692657da574d7019a101c0084da05a790c83fd335bad973e4'],
];

function InstallRecipe({ harness, os, arch }: { harness: string; os?: string; arch?: string }) {
  if (harness === 'antigravity') {
    const pin = SUPPORTED.antigravity!;
    return <dl class="dl hc-facts">
      <dt>{t('harness_catalog.install_harness.version')}</dt><dd class="mono">{pin.version}</dd>
      <dt>{t('harness_catalog.install_harness.publisher_s_page')}</dt><dd><a class="link" href={pin.site} target="_blank" rel="noreferrer">{pin.name}</a></dd>
      <dt>{t('harness_catalog.install_harness.starts_as')}</dt><dd class="mono">{pin.run}</dd>
    </dl>;
  }
  const platform = (os ?? '').toLowerCase().replace(/^macos$/, 'darwin');
  const relevant = installPins.filter(([id, target]) => id === harness &&
    (!target || ((!platform || target.startsWith(platform + '-')) && (!arch || target.endsWith('-' + arch)))));
  const parts = [...new Set(relevant.map((pin) => pin[2]))];
  if (!parts.length) return <p class="muted">{t('harness_settings.recipe_unavailable')}</p>;
  return <section aria-label={t('service.add_subscription.install_recipe')}>
    {parts.map((part) => {
      const [name, version, publisher, licence, source] = pinFacts[part];
      return <div key={part} class="svc-seg" role="group" aria-label={name}>
        <h3 class="svc-seg-title">{name}</h3>
        <dl class="dl hc-facts">
          <dt>{t('harness_catalog.install_harness.version')}</dt><dd class="mono">{version}</dd>
          <dt>{t('harness_catalog.install_harness.publisher_s_page')}</dt><dd><a class="link" href={publisher} target="_blank" rel="noreferrer">{name}</a></dd>
          <dt>{t('harness_catalog.install_harness.licence')}</dt><dd>{licence}</dd>
        </dl>
        {relevant.filter((pin) => pin[2] === part).map(([, target, , archive, checksum, folder = ''], index, variants) => {
          const extract = archive.endsWith('.zip') ? 'unzip ' + archive : 'tar -xf ' + archive;
          const commands = [
            'curl --fail --location --output ' + archive + ' ' + source + folder + archive,
            'echo "' + checksum + '  ' + archive + '" | sha256sum --check',
            extract,
          ].join(' &&\n');
          const content = <>
            <p>{t('harness_catalog.install_harness.checksum')} <code style={{ overflowWrap: 'anywhere' }}>{checksum}</code></p>
            <CodeBox label={t('harness_catalog.install_harness.install_commands')} text={commands} />
          </>;
          const key = target + '/' + archive;
          return variants.length === 1 ? <div key={key}>{content}</div>
            : <details key={key} open={index === 0}><summary>{folder ? target + '/' : ''}{archive}</summary>{content}</details>;
        })}
      </div>;
    })}
  </section>;
}
