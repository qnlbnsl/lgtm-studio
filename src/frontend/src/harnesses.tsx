// The harnesses of a real workspace: what each machine found, and what each harness described about itself.
// Every harness is shown the same way. The server sends one choice record for each machine and harness pair.
import { HarnessDescriptionFailure, type HarnessChoice, type HarnessOption } from '@lgtm/api/agents';
import { Icon, cx } from './lib';
import { HARNESSES, byId } from './data';
import * as act from './actions';
import { currentChoices } from './server/agent-records';
import * as server from './server/sync';
import type { Agent, Machine, State } from './types';
import { AddSignInButton, SignInsSeg } from './signins';
import { t } from './texts';

/** The harnesses that can run a lead today, in the order the website offers them. */
export const LEAD_HARNESSES: readonly string[] = ['claude', 'codex'];

export const harnessName = (id: string): string => HARNESSES[id]?.name ?? id;

/** The choice records of the current session, or none before the first snapshot. */
function choices(): readonly HarnessChoice[] {
  const scope = server.captureSession();
  return (scope && currentChoices(scope)) ?? [];
}

function choiceOf(list: readonly HarnessChoice[], clientId: string, harness: string): HarnessChoice | undefined {
  return list.find((choice) => choice.clientId === clientId && choice.harness === harness);
}

/** The state of one harness on one machine, as a word and a tone. */
export function signInState(choice: HarnessChoice | undefined): { word: string; tone: 'success' | 'warn' | 'error' | null } {
  const result = choice?.result;
  if (result?.case === 'description') {
    return result.value.signedIn ? { word: t('harnesses.state.signed_in'), tone: 'success' } : { word: t('harnesses.state.signed_out'), tone: 'warn' };
  }
  if (result?.case === 'failure') {
    if (result.value === HarnessDescriptionFailure.SIGNED_OUT) return { word: t('harnesses.state.signed_out'), tone: 'warn' };
    if (result.value === HarnessDescriptionFailure.ADAPTER_MISSING) return { word: t('harnesses.state.adapter_missing'), tone: 'error' };
    return { word: t('harnesses.state.description_errored'), tone: 'error' };
  }
  return { word: t('harnesses.state.not_described'), tone: null };
}

/** The machine's harness state for its Machines row: the version the scan found, and the sign-in. */
export function machineHarnessLine(machine: Machine, harness: string): { text: string; icon: string; tone: string } {
  const version = machine.harnesses?.[harness];
  const state = signInState(choiceOf(choices(), machine.id, harness));
  return {
    text: [version, state.word].filter(Boolean).join(' · '),
    icon: state.tone === 'success' ? 'circle-check' : 'circle-alert',
    tone: state.tone ? state.tone + '-text' : 'faint',
  };
}

/** The harnesses a machine has: the ones its scan found, and the ones it described. */
export function machineHarnesses(machine: Machine): string[] {
  const found = Object.entries(machine.harnesses ?? {}).filter(([, version]) => version !== null).map(([id]) => id);
  const described = choices().filter((choice) => choice.clientId === machine.id).map((choice) => choice.harness);
  return ordered([...found, ...described]);
}

function ordered(ids: Iterable<string>): string[] {
  const unique = [...new Set(ids)];
  const rank = (id: string) => {
    const i = LEAD_HARNESSES.indexOf(id);
    return i < 0 ? LEAD_HARNESSES.length : i;
  };
  return unique.sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

const labelOf = (list: readonly HarnessOption[], id: string | null | undefined) => (id ? list.find((o) => o.id === id)?.label || id : undefined);

/**
 * What an agent runs: its harness, the model and effort it uses, and its permission level. A model or an effort
 * that the agent leaves to the harness is not named.
 */
export function agentRunsLine(s: State, agent: Agent): string {
  const project = byId(s.projects, agent.project);
  const choice = project ? choiceOf(choices(), project.machine, agent.harness) : undefined;
  const description = choice?.result.case === 'description' ? choice.result.value : undefined;
  const model = agent.model ? description?.models.find((o) => o.id === agent.model) : undefined;
  const efforts = model?.efforts ?? (agent.model ? [] : description?.defaultModelEfforts ?? []);
  return [
    harnessName(agent.harness),
    agent.model ? model?.label || agent.model : undefined,
    labelOf(efforts, agent.effort),
    agent.permission || undefined,
  ].filter(Boolean).join(' · ');
}

function scanAll(s: State): void {
  const scope = server.captureSession();
  if (!scope) return;
  for (const machine of s.machines) {
    if (machine.status !== 'online') continue;
    void server.scanClientHarnesses(scope, machine.id).catch((e) => { if (scope.isCurrent()) act.toast(server.reason(e), 'error'); });
  }
}

const joined = (list: readonly HarnessOption[]) => list.map((o) => o.label || o.id).join(', ');

function MachineHarness({ machine, harness, choice }: { machine: Machine; harness: string; choice: HarnessChoice | undefined }) {
  const state = signInState(choice);
  const version = machine.harnesses?.[harness];
  const description = choice?.result.case === 'description' ? choice.result.value : undefined;
  return <div class="svc-seg" role="group" aria-label={machine.name}>
    <h3 class="svc-seg-title">{machine.name}</h3>
    <dl class="dl">
      <dt>{t('harnesses.machine.sign_in')}</dt>
      <dd class={cx(state.tone === 'success' && 'success-text', state.tone === 'warn' && 'warn-text', state.tone === 'error' && 'error-text')}>{state.word}</dd>
      <dt>{t('harnesses.machine.version')}</dt>
      <dd>{version ? <span class="mono">{version}</span> : <span class="muted">{t('harnesses.machine.not_found')}</span>}</dd>
      {description && <>
        <dt>{t('harnesses.machine.adapter')}</dt>
        <dd>{description.adapterVersion ? <span class="mono">{description.adapterVersion}</span> : <span class="muted">{t('harnesses.machine.not_reported')}</span>}</dd>
        <dt>{t('harnesses.machine.models')}</dt>
        <dd>
          <ul class="svc-lines">
            <li>
              <b>{t('dialogs.real_new_project.harness_default')}</b>
              <span class="muted" title={joined(description.defaultModelEfforts)}>{joined(description.defaultModelEfforts)}</span>
            </li>
            {description.models.map((model) => <li key={model.id}>
              <b>{model.label || model.id}</b>
              <span class="muted" title={joined(model.efforts)}>{joined(model.efforts)}</span>
            </li>)}
          </ul>
        </dd>
        <dt>{t('harnesses.machine.permission_modes')}</dt>
        <dd>{description.modes.length ? joined(description.modes) : <span class="muted">{t('harnesses.machine.not_reported')}</span>}</dd>
      </>}
    </dl>
    {description?.cut && <p class="muted" style="margin-top:var(--space-2)">{t('harnesses.machine.cut')}</p>}
  </div>;
}

/** The Harnesses page of a real workspace. */
export function RealHarnesses({ s }: { s: State }) {
  const list = choices();
  const ids = ordered([...LEAD_HARNESSES, ...s.machines.flatMap(machineHarnesses)]);
  const online = s.machines.some((m) => m.status === 'online');
  return <div class="view-body">
    <div class="page">
      <div class="page-head">
        <h1 class="page-title">{t('service.harnesses.harnesses')}</h1>
        <span class="grow" />
        <button type="button" class="btn" disabled={!online} onClick={() => scanAll(s)}>
          <Icon name="refresh-cw" size={14} />
          {t('service.machines.scan_harnesses_again')}
        </button>
      </div>
      <div data-main>
        {ids.map((harness) => {
          const machines = s.machines.filter((m) => machineHarnesses(m).includes(harness));
          const signedIn = machines.filter((m) => signInState(choiceOf(list, m.id, harness)).tone === 'success').length;
          return <section key={harness} id={'harness-' + harness} class="svc-harness svc-card" aria-label={harnessName(harness)}>
            <div class="section-head svc-card-head">
              <h2>{harnessName(harness)}</h2>
              <span class={cx('badge outline', !signedIn && 'warn')}>{t('harnesses.card.signed_in_on', { count: signedIn })}</span>
              <span class="grow" />
              <AddSignInButton harness={harness} />
            </div>
            {machines.map((m) => <MachineHarness key={m.id} machine={m} harness={harness} choice={choiceOf(list, m.id, harness)} />)}
            {machines.length === 0 && <div class="svc-seg"><p class="muted">{t('harnesses.card.on_no_machine')}</p></div>}
            <SignInsSeg s={s} harness={harness} />
          </section>;
        })}
      </div>
    </div>
  </div>;
}
