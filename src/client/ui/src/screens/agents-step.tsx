// One searchable directory combines installed agents and the Agent Client Protocol (ACP) registry.
//
// The connected server supplies the published registry and the accounts verified on each runner.
import { useEffect, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { HarnessDescriptionFailure, type HarnessChoice } from '@lgtm/api/agents';
import { RunnerIsolationState } from '@lgtm/api/runners';
import { Icon, cx, useNow, useStore } from '../lib';
import { HARNESS_ORDER, HARNESSES } from '../data';
import * as act from '../actions';
import { GITHUB_MARK } from '../brands';
import { currentChoices, currentMachine, harnessMissing } from '../server/agent-records';
import { choiceSignedIn, localModelProblem, machineOnlySignIn } from '../server/harness-signin';
import { harnessSettingsOffered } from '../server/harness-settings';
import { approveRunner, captureSession, reason, type SessionScope } from '../server/sync';
import { canInstall } from '../harnesses';
import { accountStateWord, useSignIns, workingAnywhere } from '../signins';
import { harnessId, useRegistry } from '../server/registry';
import { SignInAttemptState, SignInMachineState, type RegistryAgent } from '@lgtm/api/signins';
import { attemptOpen, registryIssue, registryProblemOn, type SignIn } from '../server/signins';
import { DEFAULT_ROLES } from './tests';
import { nameTaken } from './add-runner';
import { WaitingMachines, offeredName, startsLate } from './service';
import { SUPPORTED, type Supported } from './harness-catalog';
import type { JoiningRunner, Machine, State } from '../types';
import { t } from '../texts';
import { ComputerRequests } from './computers';
import { welcomePath } from '../welcome';

/** One agent on the machine. `line` says how it runs, and the state decides the end of the row. */
export interface AgentRowView {
  id: string; name: string; line?: ComponentChildren; mono?: boolean;
  state: 'ready' | 'signin' | 'waiting' | 'installing' | 'checking' | 'preparing' | 'error';
  /** The word of an error, such as "Adapter missing". */
  stateText?: string;
  onConfigure?: () => void; onSignIn?: () => void; onCancel?: () => void;
  /** Adds another account of a ready agent, such as a second subscription. */
  onAddAccount?: () => void;
  /** What shows under the row while a sign-in waits, such as a one-time code. */
  body?: ComponentChildren;
}
/**
 * One agent of the registry that is not on the machine. `line` says how it installs, and `detail` adds its licence in
 * the tooltip. Without `onAdd` its button is disabled.
 */
export interface RegistryCardView { id: string; name: string; line?: string; detail?: string; onAdd?: () => void; soon?: boolean }

function Spinner({ size = 14 }: { size?: number }) { return <Icon name="loader-circle" size={size} class="auth-spin" />; }

/** The mark of an agent: the GitHub mark for GitHub Copilot, a terminal for a custom command, and a bot otherwise. */
function AgentMark({ id, size = 16 }: { id: string; size?: number }) {
  if (id === 'copilot') {
    return <svg class="icon" width={size} height={size} viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d={GITHUB_MARK} /></svg>;
  }
  return <Icon name={id.startsWith('custom-') ? 'square-terminal' : 'bot'} size={size} />;
}

/** How a registry agent installs and its version, for a card, and the same with its licence, for the card's tooltip. */
export const installLine = (x: Supported): Pick<RegistryCardView, 'line' | 'detail'> => ({
  line: t(x.from === 'npm' ? 'setup.agents.npm' : 'setup.agents.download', { version: x.version }),
  detail: t(x.from === 'npm' ? 'harness_catalog.registry.npm' : 'harness_catalog.registry.download', { version: x.version, licence: x.licence }),
});

/** The machines that the agent group names: this computer on the Personal path, one machine, or a count. */
export function agentsWhere(machines: readonly Machine[]): string {
  if (welcomePath() === 'personal' && machines.some((m) => m.role === 'master')) return t('setup.agents.on_this_computer');
  if (machines.length === 1) return t('setup.agents.on_machine', { machine: machines[0]!.name });
  if (machines.length > 1) return t('setup.agents.on_machines', { count: machines.length });
  return t('setup.agents.on_this_computer');
}

function RowEnd({ r }: { r: AgentRowView }) {
  const signIn = r.onSignIn && <button type="button" class="btn sm" onClick={r.onSignIn}>{t('auth.first_run.sign_in')}</button>;
  switch (r.state) {
    case 'ready': return <><span class="gs-state ok"><Icon name="circle-check" size={14} />{t('setup.agents.ready')}</span>
      {r.onAddAccount && <button type="button" class="btn sm ghost" onClick={r.onAddAccount} aria-label={t('setup.agents.add_account_name', { name: r.name })}>
        <Icon name="plus" size={14} /><span>{t('setup.agents.add_account')}</span>
      </button>}</>;
    case 'installing': return <span class="gs-state off"><Spinner />{t('auth.first_run.installing')}</span>;
    case 'waiting': return <button type="button" class="btn sm ghost" onClick={r.onCancel}>{t('auth.first_run.cancel')}</button>;
    case 'preparing': return <span class="gs-state off" role="status"><Spinner />{t('signins.state.preparing_profile')}</span>;
    case 'checking': return <><span class="gs-state off"><Spinner />{t('setup.agents.checking')}</span>{signIn}</>;
    case 'error': return <><span class="gs-state err"><Icon name="circle-alert" size={14} />{r.stateText}</span>{signIn}</>;
    default: return <><span class="gs-state warn"><Icon name="circle-alert" size={14} />{t('setup.agents.needs_sign_in')}</span>{signIn}</>;
  }
}

/**
 * The agent step's lists. `above` holds what comes before the agents, such as a machine that waits for approval, and
 * `empty` replaces the rows when no agent is on the machine. A custom ACP agent is offered with `onCustom`, and
 * `customSoon` marks it as not built on this server.
 */
export function AgentsStep({ where, rows, registry, onCustom, customSoon, busy, empty, above }: {
  where: string; rows: AgentRowView[]; registry: RegistryCardView[]; onCustom?: () => void; customSoon?: boolean;
  busy?: boolean; empty?: ComponentChildren; above?: ComponentChildren;
}) {
  const [search, filter] = useState('');
  const [sort, order] = useState('name');
  const { agents } = useStore();
  const week = 7 * 86400000;
  const now = Date.now();
  const usage = new Map<string, { total: number; trend: number }>();
  for (const a of agents) {
    const entry = usage.get(a.harness) ?? { total: 0, trend: 0 };
    entry.total++;
    const age = now - a.startedAt;
    if (age >= 0 && age < 2 * week) entry.trend += age < week ? 1 : -1;
    usage.set(a.harness, entry);
  }
  const needle = search.trim().toLowerCase();
  type Entry = AgentRowView | RegistryCardView;
  const rank = (x: Entry) => {
    if (sort === 'popular') return usage.get(x.id)?.total ?? 0;
    if (sort === 'trending') return usage.get(x.id)?.trend ?? 0;
    if (sort === 'recommended') return 'state' in x ? (x.state === 'ready' ? 3 : x.state === 'error' ? 0 : 2) : x.onAdd && !x.soon ? 1 : 0;
    return 0;
  };
  const results = [...rows, ...registry].filter(x => (x.name + ' ' + x.id).toLowerCase().includes(needle))
    .sort((a, b) => rank(b) - rank(a) || a.name.localeCompare(b.name, undefined, { sensitivity: 'base', numeric: true }));
  const ready = rows.filter((r) => r.state === 'ready').length;
  const need = rows.filter((r) => r.state === 'signin').length;
  const summary = [where, rows.length > 0 && t('setup.agents.ready_count', { count: ready }), need > 0 && t('setup.agents.need_count', { count: need })];
  return <>
    {above}
    <p class="gs-sect">{summary.filter(Boolean).join(' · ')}</p>
    <div class="agent-filters">
      <input type="search" class="input" placeholder={t('agents_step.agents_step.search_agents')} aria-label={t('agents_step.agents_step.search_agents')} value={search} onInput={e => filter(e.currentTarget.value)} />
      <select class="select" aria-label={t('agents_step.agents_step.sort_agents')} value={sort} onChange={e => order(e.currentTarget.value)}>
        <option value="name">{t('agents_step.agents_step.name')}</option>
        <option value="recommended">{t('agents_step.agents_step.recommended')}</option>
        <option value="popular">{t('agents_step.agents_step.popular_here')}</option>
        <option value="trending">{t('agents_step.agents_step.trending_here')}</option>
      </select>
    </div>
    {sort !== 'name' && <p class="gs-hint">{sort === 'recommended' ? t('agents_step.agents_step.ready_agents_first_then_agents_available')
      : sort === 'popular' ? t('agents_step.agents_step.ranked_by_agent_sessions_in_this')
      : t('agents_step.agents_step.change_in_session_starts_over_the')}</p>}
    {!rows.length && empty && <div class="gs-hint">{empty}</div>}
    <ul class="gs-rows" aria-label={t('agents_step.agents_step.agents')}>
      {results.map(r => 'state' in r ? <li key={r.id} class="gs-row" data-installed>
        <span class="gs-tile"><AgentMark id={r.id} /></span>
        <span><b>{r.name}</b>{r.line && <small class={cx(r.mono && 'mono')}>{r.line}</small>}</span>
        <span class="gs-end"><RowEnd r={r} />{r.onConfigure && <button type="button" class="btn sm" onClick={r.onConfigure}>{t('harnesses.local.configure')}</button>}</span>
        {r.body && <div class="gs-row-body">{r.body}</div>}
      </li> : <li key={r.id} class="gs-row" data-available>
        <span class="gs-tile"><AgentMark id={r.id} /></span>
        <span title={r.detail ?? r.line}><b>{r.name}</b>{r.soon ? <small>{t('setup.welcome.coming_soon')}</small> : r.line && <small>{r.line}</small>}</span>
        <button type="button" class="btn sm" disabled={!r.onAdd || busy || r.soon} onClick={r.onAdd}
          aria-label={t(r.soon ? 'setup.agents.add_name_soon' : 'harness_catalog.registry.add_name', { name: r.name })}>
          <Icon name="plus" size={14} /><span>{t('harness_catalog.registry.add')}</span>
        </button>
      </li>)}
    </ul>
    {!results.length && needle && <p role="status">{t('agents_step.agents_step.no_matching_agents') + ' '}<button type="button" class="link" onClick={() => filter('')}>{t('agents_step.agents_step.clear_search')}</button></p>}
    <div class="gs-agents-foot">
      <button type="button" class="btn ghost sm" disabled={!onCustom || busy || customSoon} onClick={onCustom}>
        <Icon name="plus" size={14} /><span>{t('harness_catalog.custom.title')}</span>
      </button>
      {customSoon && <span class="gs-tag">{t('setup.welcome.coming_soon')}</span>}
    </div>
    <p class="gs-hint">{t('harness_catalog.registry.source')}</p>
  </>;
}

// ---- a server --------------------------------------------------------------------------------------------------
/** The adapters that run a harness through ACP, by harness. Antigravity CLI and Cursor speak ACP themselves. */
const ADAPTERS: Record<string, string> = { claude: 'claude-agent-acp', codex: 'codex-acp' };

const choiceOf = (list: readonly HarnessChoice[], runnerId: string, harness: string) =>
  list.find((c) => c.runnerId === runnerId && c.harness === harness);

/** True when the machine reported that its sandbox program is missing or refused, so that it runs no agent. */
function sandboxMissing(scope: SessionScope | null, m: Machine): boolean {
  const state = scope && currentMachine(scope, m.id)?.isolation?.state;
  return state === RunnerIsolationState.MISSING || state === RunnerIsolationState.REFUSED;
}

/** True when the machine's scan found the harness, or the machine described it before a scan reported it missing. */
function hasHarness(m: Machine, harness: string, choices: readonly HarnessChoice[]): boolean {
  const described = !!choiceOf(choices, m.id, harness);
  return !harnessMissing(m, harness, described) && (!!m.harnesses?.[harness] || described);
}

/**
 * The state of a harness across the machines that have it. A harness is ready when a sign-in of the server works on a
 * machine, or when its description names a login Studio can use. Claude Code's machine login alone is insufficient.
 * A harness without a usable sign-in needs one, even when its description failed. A missing adapter is shown as itself.
 */
function harnessState(harness: string, machines: Machine[], choices: readonly HarnessChoice[], signIns: readonly SignIn[], works: boolean):
  Pick<AgentRowView, 'state' | 'stateText'> & { signIn: boolean } {
  const results = machines.map((m) => choiceOf(choices, m.id, harness)?.result);
  if (harness === 'opencode') {
    if (machines.some(m => m.status === 'online' && choiceSignedIn(choiceOf(choices, m.id, harness)))) return { state: 'ready', signIn: false };
    const failed = results.find((result, i) => machines[i]?.status === 'online' &&
      result?.case === 'description' && result.value.localModelFailure);
    const failure = failed?.case === 'description' ? failed.value.localModelFailure : undefined;
    return { state: 'error', stateText: localModelProblem(failure), signIn: false };
  }
  if (works) return { state: 'ready', signIn: false };
  if (signIns.some((account) => account.enabled && account.harness === harness &&
    machines.some((m) => registryIssue(account, m.id) === 'preparing'))) {
    return { state: 'preparing', signIn: false };
  }
  let problem = '';
  for (const machine of machines) {
    const choice = choiceOf(choices, machine.id, harness);
    const account = registryProblemOn(signIns, harness, machine.id, choice?.signInId);
    if (account) problem ||= accountStateWord(account, machine.id).word;
    else if (choiceSignedIn(choice)) return { state: 'ready', signIn: false };
  }
  if (problem) return { state: 'error', stateText: problem, signIn: true };
  if (machines.some((m) => machineOnlySignIn(choiceOf(choices, m.id, harness)))) return { state: 'signin', signIn: true };
  if (results.some((r) => r?.case === 'failure' && r.value === HarnessDescriptionFailure.ADAPTER_MISSING)) {
    return { state: 'error', stateText: t('harnesses.state.adapter_missing'), signIn: false };
  }
  const held = signIns.some((x) => x.harness === harness && x.enabled);
  if (!held || results.some((r) => (r?.case === 'description' && !r.value.signedIn) || (r?.case === 'failure' && r.value === HarnessDescriptionFailure.SIGNED_OUT))) {
    return { state: 'signin', signIn: true };
  }
  if (results.some((r) => r?.case === 'failure')) return { state: 'error', stateText: t('harnesses.state.description_errored'), signIn: true };
  // A sign-in of the server exists, and the machine describes the harness with it after a change, so the answer is coming.
  return { state: 'checking', signIn: true };
}

/** What the server reports about the agents: one row for each harness on a machine, and the agents to add. */
export function serverAgents(s: State, scope: SessionScope | null, signIns: readonly SignIn[], catalogue: readonly RegistryAgent[] = []): {
  rows: AgentRowView[]; registry: RegistryCardView[]; ready: string[];
} {
  const choices = (scope && currentChoices(scope)) ?? [];
  const machines = s.machines;
  const reported = machines.flatMap((m) => [...Object.keys(m.harnesses ?? {}), ...choices.filter((c) => c.runnerId === m.id).map((c) => c.harness)]);
  const ids = [...new Set([...HARNESS_ORDER, ...reported, ...signIns.map((account) => account.harness)])];
  const rows: AgentRowView[] = [];
  const registry: RegistryCardView[] = [];
  for (const harness of ids) {
    const on = machines.filter((m) => hasHarness(m, harness, choices) || signIns.some((account) => account.registryId && account.harness === harness && (account.attempt?.runnerId === m.id || account.machines.some((check) => check.runnerId === m.id && check.state === SignInMachineState.WORKS))));
    const name = HARNESSES[harness]?.name ?? catalogue.find((entry) => harnessId(entry) === harness)?.name ?? SUPPORTED[harness]?.name ?? harness;
    if (!on.length) {
      if (!HARNESS_ORDER.includes(harness)) continue;
      // The server installs a lead harness on an online machine whose scan did not find it.
      const installer = harnessSettingsOffered() ? machines.find((m) => canInstall(m, harness)) : undefined;
      registry.push({
        id: harness, name, ...(SUPPORTED[harness] && installLine(SUPPORTED[harness])),
        onAdd: installer && (() => act.openDialog({ type: 'real-harness-install', harness, machine: installer.id })),
      });
      continue;
    }
    const first = on.find((m) => m.role === 'master') ?? on[0]!;
    const program = scope && currentMachine(scope, first.id)?.harnesses.find((h) => h.harness === harness);
    const version = program?.version || first.harnesses?.[harness] || undefined;
    const result = choiceOf(choices, first.id, harness)?.result;
    const adapterVersion = result?.case === 'description' ? result.value.adapterVersion : '';
    const adapter = ADAPTERS[harness];
    const line = adapter && adapterVersion ? t('setup.agents.through_adapter', { adapter, version: adapterVersion })
      : version ? t('auth.first_run.version', { version }) : adapterVersion ? t('auth.first_run.version', { version: adapterVersion }) : undefined;
    const { signIn, ...state } = harnessState(harness, on, choices, signIns, workingAnywhere(s, signIns, harness));
    const signsIn = on.find((m) => m.status === 'online' && m.role === 'master') ?? on.find((m) => m.status === 'online') ?? first;
    const signer = signsIn.id;
    const thisComputer = welcomePath() === 'personal' && signsIn.role === 'master';
    rows.push({
      id: harness, name, ...state,
      // A machine without its sandbox runs no agent, so the row names the sandbox instead of a sign-in.
      ...(on.every((m) => sandboxMissing(scope, m)) && { state: 'error' as const, stateText: t('setup.agents.no_sandbox_state') }),
      line: on.length > 1 && line ? line + ' · ' + t('setup.agents.on_machines', { count: on.length }) : line,
      // The step signs the agent in on the machine that it names: this computer on the Personal path.
      onSignIn: signIn ? () => act.openDialog({ type: 'agent-sign-in', harness, thisComputer, machine: signer }) : undefined,
      onConfigure: harness === 'opencode' && harnessSettingsOffered() && on.some(m => m.status === 'online')
        ? () => act.openDialog({ type: 'real-harness-install', harness, machine: signer, configure: true }) : undefined,
      onAddAccount: signIn || harness === 'opencode' ? undefined : () => act.openDialog({ type: 'agent-sign-in', harness, thisComputer, machine: signer, another: true }),
      body: signIn && on.some((m) => machineOnlySignIn(choiceOf(choices, m.id, harness))) ? <p>{t('signins.machine_only')}</p> : undefined,
    });
  }
  if (catalogue.length) {
    for (const entry of catalogue) {
      const id = harnessId(entry);
      const row = rows.find((r) => r.id === id);
      const accounts = signIns.filter((account) => account.enabled && account.registryId === entry.id);
      const onlineAttempts = accounts.filter((account) => account.attempt && machines.some((m) =>
        m.status === 'online' && m.id === account.attempt?.runnerId));
      const retry = onlineAttempts.find((account) => attemptOpen(account.attempt))
        ?? onlineAttempts.find((account) => account.attempt?.state === SignInAttemptState.FAILED);
      const online = machines.some((m) => m.status === 'online');
      const open = online ? () => act.openDialog({ type: 'agent-sign-in', harness: id, registryId: entry.id,
        registryName: entry.name, another: row?.state === 'ready',
        ...(row?.state !== 'ready' && retry && { signIn: retry.id, machine: retry.attempt?.runnerId }) }) : undefined;
      const card = registry.find((c) => c.id === id);
      if (card) card.onAdd = open;
      else if (!row) registry.push({ id, name: entry.name, line: entry.version, onAdd: open });
      if (row?.state === 'ready') row.onAddAccount = open;
      else if (row && row.state !== 'preparing') {
        row.onSignIn = open;
        const client = machines.find((m) => m.id === retry?.attempt?.runnerId);
        if (retry?.attempt?.state === SignInAttemptState.FAILED && client && !sandboxMissing(scope, client)) {
          row.state = 'error';
          row.stateText = t('signins.attempt.refused');
          row.body = retry.attempt.errorMessage && <p role="status">{retry.attempt.errorMessage}</p>;
        }
      }
    }
  } else {
    for (const [id, x] of Object.entries(SUPPORTED)) {
      if (!ids.includes(id)) registry.push({ id, name: x.name, ...installLine(x), soon: true });
    }
  }
  return { rows, registry, ready: rows.filter((r) => r.state === 'ready').map((r) => r.id) };
}

/**
 * The computer that hosts the server joins Studio with a token from the server's own command, and the server marks it.
 * On the Personal path that computer is the one the owner chose to run Studio on, so the agent step approves it with
 * the name and roles that the approval card offers, instead of showing the card. Any other machine keeps the card.
 * The step approves only when exactly one waiting machine is marked and no approved machine hosts the server.
 */
function useHostApproval(s: State, personal: boolean): { host: JoiningRunner | undefined; error: string } {
  const marked = personal && !s.machines.some((m) => m.role === 'master') ? s.joining.filter((j) => j.hostsServer) : [];
  const host = marked.length === 1 ? marked[0] : undefined;
  const tried = useRef(new Set<string>());
  const [errors, setErrors] = useState<Record<string, string>>({});
  useEffect(() => {
    if (!host || host.start || tried.current.has(host.id)) return;
    const scope = captureSession();
    if (!scope?.isCurrent()) return;
    tried.current.add(host.id);
    const name = offeredName(host.host);
    if (!name || nameTaken(s, name)) {
      setErrors((e) => ({ ...e, [host.id]: t('service.pair_machine.a_machine_already_has_that_name') }));
      return;
    }
    approveRunner(scope, host.id, name, DEFAULT_ROLES).catch((e: unknown) => {
      if (scope.isCurrent()) setErrors((all) => ({ ...all, [host.id]: reason(e) }));
    });
  }, [host?.id]);
  // Once approved, the list of waiting machines shows its first start.
  return host && !host.start ? { host, error: errors[host.id] ?? '' } : { host: undefined, error: '' };
}

/** The agent step on a server: the agents that the server reports, and the approval of a machine that waits. */
export function ServerAgents({ s }: { s: State }) {
  const [scope] = useState(captureSession);
  const { rows: signIns } = useSignIns(scope);
  const catalogue = useRegistry(scope);
  const { rows, registry } = serverAgents(s, scope, signIns, catalogue.agents);
  const { host, error } = useHostApproval(s, welcomePath() === 'personal');
  const approving = host && !error;
  const others = approving ? s.joining.filter((j) => j.id !== host.id) : s.joining;
  const now = useNow(1000);
  const scanning = s.machines.some((m) => m.status === 'online' && m.harnesses == null);
  const noSandbox = s.machines.filter((m) => m.status === 'online' && sandboxMissing(scope, m));
  const above = <>
    {catalogue.loading && <p role="status">{t('signins.loading_registry')}</p>}
    {catalogue.error && <p role="alert">{catalogue.error} <button type="button" class="btn sm" onClick={catalogue.retry}>{t('signins.retry')}</button></p>}
    {noSandbox.length > 0 && <p class="gs-hint err" role="alert">{welcomePath() === 'personal' && noSandbox.some((m) => m.role === 'master')
      ? t('setup.agents.no_sandbox_here') : t('setup.agents.no_sandbox_on', { machine: noSandbox.map((m) => m.name).join(', ') })}</p>}
    {approving && <p class="gs-hint" role="status"><Spinner />{t('setup.agents.approving', { host: host.host })}</p>}
    {host && error && <p class="gs-hint err" role="alert">{t('setup.agents.approve_failed', { host: host.host, reason: error })}</p>}
    {others.length > 0 && <WaitingMachines s={s} joining={others} />}
    <ComputerRequests s={s} openOnly />
  </>;
  const empty = scanning || approving || s.joining.some((j) => j.start && !startsLate(j.start.since, now)) ? <span class="gs-state off"><Spinner />{t('setup.agents.looking')}</span>
    : s.joining.some((j) => !j.start) ? t('setup.agents.after_approval')
    // The list above says that the only machine has not connected.
    : s.joining.length && !s.machines.length ? undefined : t('auth.first_run.no_harness_detected');
  if (catalogue.loading || catalogue.error) return above;
  return <AgentsStep where={agentsWhere(s.machines)} rows={rows} registry={registry} customSoon empty={empty} above={above} />;
}
