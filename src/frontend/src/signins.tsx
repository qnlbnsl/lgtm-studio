import { RegistryCheckFailure } from '@lgtm/api/signins';
import { harnessId, useRegistry } from './server/registry';
// The sign-ins that the server holds, on the screens of a real workspace (stage 2, part 6, item s2-signin-web).
//
// The rows and dialogs follow the mock's accounts in screens/service.tsx (`SubRow`, `AddSubscription`,
// `HarnessSignIn`) and its sign-in terminal in live/signin.tsx. A sign-in belongs to a harness and may work on
// several machines, so its row shows each machine's state, and the actions of one machine name that machine.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { ComponentChildren } from 'preact';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { AgentState } from '@lgtm/api/agents';
import { Icon, ago, cx, go, href, useNow } from './lib';
import { HARNESSES, USAGE_WARN_PERCENT, byId, routeForAgent } from './data';
import * as act from './actions';
import { Dialog, Empty, Menu, registerDialog, type MenuItem } from './ui';
import { outputAddress, SignInPanel, usesAuthorizationCode, webAddress } from './live/signin';
import { currentChoices, harnessMissing, retainedAgent } from './server/agent-records';
import { captureSession, reason, type SessionScope } from './server/sync';
import { copyText } from './secure-context';
import { accountRestriction, clearAccountUsageRestriction, useAccountUsage, usageOffered, windowState,
  type AccountRestriction, type AccountView, type LimitView } from './server/usage';
import {
  SIGN_IN_HARNESSES, SignInAttemptState, SignInKind, SignInMachineState, SignInMethod, addSignIn, attemptOpen, bytes, cancelMachineSignIn,
  checkSignIn, checkedAt, followOutput, machineEntry, machineMethod, nameProblem, ofHarness, preferredOn, removeSignIn, replaceSignInSecret,
  sendInput, setPreferred, signInKind, signInsOffered, signOut, startMachineSignIn, stateOn, tokenShaped, updateSignIn, usableOn,
  needsRecheck, registryIssue, useSignInMethods, useSignIns, verifiedOn, workingOn, CREDENTIALS_BYTES, INPUT_BYTES, VARIABLE_BYTES,
  type PlatformFields, type SignIn, type SignInAttempt, type SignInSecret,
} from './server/signins';
import type { Agent, DialogState, Machine, State } from './types';
import { t } from './texts';
import { machineLoginUsable, suggestSignInName } from './server/harness-signin';

export { signInsOffered, useSignIns, preferredOn, workingOn, usableOn };

const harnessName = (id: string): string => HARNESSES[id]?.name ?? id;
const machineName = (s: State, id: string): string => byId(s.machines, id)?.name ?? id;
const KIND_WORD: Partial<Record<SignInKind, string>> = {
  [SignInKind.SUBSCRIPTION]: t('signins.kind.subscription'),
  [SignInKind.KEY]: t('signins.kind.key'),
  [SignInKind.PLATFORM]: t('signins.kind.platform'),
};
const PLATFORM_WORD = new Map([
  ['bedrock', t('signins.platform.bedrock')], ['vertex', t('signins.platform.vertex')], ['foundry', t('signins.platform.foundry')],
]);
const platformWord = (harness: string, platform: string): string =>
  harness === 'antigravity' && platform === 'vertex' ? t('signins.platform.antigravity_vertex') : PLATFORM_WORD.get(platform) ?? platform;
const kindWord = (harness: string, kind: SignInKind): string | undefined => {
  if (harness !== 'antigravity') return KIND_WORD[kind];
  if (kind === SignInKind.SUBSCRIPTION) return t('signins.kind.google');
  if (kind === SignInKind.KEY) return t('signins.key.gemini');
  return KIND_WORD[kind];
};
const replaceWord = (kind: SignInKind): string => {
  if (kind === SignInKind.KEY) return t('signins.replace_key');
  if (kind === SignInKind.PLATFORM) return t('signins.replace_credentials');
  return t('signins.replace_token');
};
const keyWord = (harness: string): string => {
  if (harness === 'antigravity') return t('signins.key.gemini');
  if (harness === 'cursor') return t('signins.key.cursor');
  return t('signins.kind.key');
};
// Claude Code folder sessions stay unavailable until renewal preserves the owner's sign-in (issue 2099).
const usesLoginFolder = (harness: string): boolean => harness === 'codex';
const hasPastedSubscription = (harness: string): boolean => harness === 'claude';

function subscriptionSecret(harness: string, value: string): SignInSecret | undefined {
  if (harness === 'claude' && tokenShaped(value.trim())) return { case: 'claudeToken', value: value.trim() };
  return undefined;
}

// ---- words -----------------------------------------------------------------------------------------
/** The word and tone of a sign-in's state on one machine. */
function checkFailureText(failure: RegistryCheckFailure | undefined) {
  switch (failure) {
    case RegistryCheckFailure.RUNTIME: return t('signins.check_runtime');
    case RegistryCheckFailure.ACCOUNT_HOME: return t('signins.check_home');
    case RegistryCheckFailure.OPEN_SESSION: return t('signins.check_session');
    case RegistryCheckFailure.START_PROCESS: return t('signins.check_process');
    case RegistryCheckFailure.INITIALIZE: return t('signins.check_initialize');
    case RegistryCheckFailure.AUTH_STATUS: return t('signins.check_status');
    case RegistryCheckFailure.AUTH_REQUIRED: return t('signins.check_auth_required');
    case RegistryCheckFailure.SAVE_REVISION: return t('signins.check_revision');
    default: return '';
  }
}

export function stateWord(state: SignInMachineState): { word: string; tone: 'success' | 'warn' | 'error' | null; dot: string } {
  switch (state) {
    case SignInMachineState.WORKS: return { word: t('signins.state.works'), tone: 'success', dot: 'working' };
    case SignInMachineState.REFUSED: return { word: t('signins.state.refused'), tone: 'error', dot: 'failed' };
    case SignInMachineState.NO_SESSION: return { word: t('signins.state.no_session'), tone: 'warn', dot: 'waiting' };
    case SignInMachineState.SIGNED_OUT: return { word: t('harnesses.state.signed_out'), tone: 'warn', dot: 'waiting' };
    default: return { word: t('signins.state.not_checked'), tone: null, dot: 'idle' };
  }
}
export function accountStateWord(account: SignIn, runnerId: string): ReturnType<typeof stateWord> {
  if (!account.enabled) return { word: t('service.sub_state.turned_off'), tone: null, dot: 'idle' };
  switch (registryIssue(account, runnerId)) {
    case 'auth': return { word: t('signins.state.auth_required'), tone: 'error', dot: 'failed' };
    case 'check': return { word: t('signins.state.check_failed'), tone: 'warn', dot: 'waiting' };
    case 'preparing': return { word: t('signins.state.preparing_profile'), tone: null, dot: 'waiting' };
    case 'profile': return { word: t('signins.state.missing_chat_profile'), tone: 'warn', dot: 'waiting' };
    default: return stateWord(stateOn(account, runnerId));
  }
}

const toneClass = (tone: string | null) => cx(tone === 'success' && 'success-text', tone === 'warn' && 'warn-text', tone === 'error' && 'error-text');

const ATTEMPT_WORD: Partial<Record<SignInAttemptState, string>> = {
  [SignInAttemptState.STARTING]: t('signins.signing_in'),
  [SignInAttemptState.WAITING_FOR_OWNER]: t('signins.attempt.waiting_for_approval'),
  [SignInAttemptState.SIGNED_IN]: t('harnesses.state.signed_in'),
  [SignInAttemptState.EXPIRED]: t('signins.attempt.timed_out'),
  [SignInAttemptState.CANCELLED]: t('signins.attempt.cancelled'),
  [SignInAttemptState.FAILED]: t('signins.attempt.refused'),
};

function describedHarness(m: Machine, harness: string): boolean {
  const scope = captureSession();
  return !!scope && (currentChoices(scope) ?? []).some((c) => c.runnerId === m.id && c.harness === harness);
}

/** True when a machine's scan found the harness, or the machine described it before a scan reported it missing. */
function hasHarness(m: Machine, harness: string): boolean {
  const described = describedHarness(m, harness);
  return !harnessMissing(m, harness, described) && (!!m.harnesses?.[harness] || described);
}
/** The machines with an inventory entry, a description, or a recorded state for this sign-in. */
function machinesOf(s: State, signIn: SignIn): Machine[] {
  if (signIn.registryId) return s.machines;
  return s.machines.filter((m) => m.harnesses?.[signIn.harness] !== undefined || describedHarness(m, signIn.harness) || machineEntry(signIn, m.id));
}

/** The agents whose start used the sign-in, as the agents watch reports them. */
export function agentsOf(s: State, scope: SessionScope | null, signInId: string): { agent: Agent; active: boolean }[] {
  if (!scope) return [];
  return s.agents.flatMap((agent) => {
    const record = retainedAgent(scope, agent.id)?.agent;
    if (record?.signInId !== signInId) return [];
    return [{ agent, active: record.state !== AgentState.STOPPED && record.state !== AgentState.FAILED }];
  });
}

/** The name of a sign-in, when the website knows it. */
export function signInName(list: readonly SignIn[], id: string | undefined): string | undefined {
  return id ? list.find((x) => x.id === id)?.name : undefined;
}

function fail(scope: SessionScope, e: unknown): void {
  if (scope.isCurrent()) act.toast(reason(e), 'error');
}

// ---- limits ----------------------------------------------------------------------------------------
function limitViews(signIn: SignIn): LimitView[] {
  return signIn.limits.map((l) => ({
    key: l.key, modelId: l.modelId, windowMinutes: l.windowMinutes, usedBasisPoints: l.usedBasisPoints,
    observedAt: l.observedAt ? timestampMs(l.observedAt) : 0, resetsAt: l.resetsAt ? timestampMs(l.resetsAt) : 0,
    signal: l.signal,
  }));
}
const until = (ts: number, now: number): string => ago(2 * now - ts, now);
function Window({ limit, now }: { limit: LimitView | undefined; now: number }) {
  const state = limit ? windowState(limit, now) : { kind: 'unknown' as const };
  if (state.kind === 'rejected') return <span class="error-text">{t('service.sub_state.limit_reached')}</span>;
  if (state.kind !== 'measured') return <span class="faint">{t('service.sub_row.not_reported')}</span>;
  const pct = Math.round(state.usedBasisPoints / 100);
  const tone = pct >= 100 ? 'full' : pct >= USAGE_WARN_PERCENT ? 'warn' : null;
  return <>
    <span class="svc-meter wide">
      <span class="progress" role="img" aria-label={t('service.meter.pct_percent_used', { pct })}><i class={tone ?? undefined} style={{ width: Math.min(100, pct) + '%' }} /></span>
      <span class={cx('num', tone === 'full' && 'error-text', tone === 'warn' && 'warn-text')}>{pct}%</span>
    </span>
    {limit!.resetsAt > 0 && <small class="muted">{t('service.sub_row.resets_in_until', { until: until(limit!.resetsAt, now) })}</small>}
  </>;
}

function useClearRestriction(scope: SessionScope, account: AccountView | undefined, restriction: AccountRestriction | null): MenuItem | false {
  const pending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [clearedRevision, setClearedRevision] = useState('');
  if (!account?.accountId || !account.observationRevision || !restriction) return false;
  return {
    id: 'clear-usage-restriction', label: t('service.sub_row.account_works_again'), icon: 'play',
    disabled: busy || clearedRevision === account.observationRevision,
    async onSelect() {
      if (pending.current || !scope.isCurrent()) return;
      pending.current = true;
      setBusy(true);
      try {
        const cleared = await clearAccountUsageRestriction(scope, account);
        if (cleared && scope.isCurrent()) {
          setClearedRevision(account.observationRevision);
          act.toast(t('service.sub_row.account_restriction_cleared'));
        }
      } catch (e) {
        fail(scope, e);
      } finally {
        pending.current = false;
        setBusy(false);
      }
    },
  };
}

function RestrictionStatus({ restriction }: { restriction: AccountRestriction }) {
  const near = restriction === 'near';
  return <span class={near ? 'warn-text' : 'error-text'}
    data-tip={restriction === 'denied' ? t('usage.live.provider_stopped_usage') : undefined}>
    {t(near ? 'service.sub_state.near_its_limit' : 'service.sub_state.limit_reached')}
  </span>;
}

function limitWindows(limits: LimitView[]) {
  return {
    five: limits.find((l) => l.windowMinutes === 300) ?? limits.find((l) => /five|5h|primary/i.test(l.key)),
    week: limits.find((l) => l.windowMinutes === 10080) ?? limits.find((l) => /seven|week|secondary/i.test(l.key)),
  };
}

function MachineAccountRow({ s, scope, account, now }: { s: State; scope: SessionScope; account: AccountView; now: number }) {
  const name = machineName(s, account.runnerId);
  const machine = byId(s.machines, account.runnerId);
  const missing = machine && harnessMissing(machine, account.harness, describedHarness(machine, account.harness));
  const restriction = accountRestriction(account, now);
  const clear = useClearRestriction(scope, account, restriction);
  const { five, week } = limitWindows(account.limits);
  return <div class={cx('svc-sub', restriction === 'near' && 'warn', restriction && restriction !== 'near' && 'error')} role="group" aria-label={name}>
    <div class="svc-sub-row">
      <div class="c-name"><b>{name}</b></div>
      <div class="c-state">
        {missing ? <>{t('signins.state.not_checked')} · <span class="muted">{t('service.add_subscription.name_is_not_installed_on_this', { name: harnessName(account.harness) })}</span></>
          : !machineLoginUsable(account.harness) ? <>
            {restriction && <><RestrictionStatus restriction={restriction} /> · </>}
            <span>{t('signins.machine_only')}</span>
          </> : restriction ? <RestrictionStatus restriction={restriction} /> : t('service.sub_state.signed_in')}
      </div>
      <div class="c-use" data-label={t('service.harnesses.5_hours')}><Window limit={five} now={now} /></div>
      <div class="c-use" data-label={t('service.harnesses.this_week')}><Window limit={week} now={now} /></div>
      <div class="c-agents" data-label={t('service.harnesses.agents')}><span class="faint">{t('service.sub_row.not_reported')}</span></div>
      <div class="c-model" data-label={t('service.harnesses.model_for_new_agents')}><span class="faint">{t('service.sub_row.not_reported')}</span></div>
      <div class="c-act">
        {clear && <Menu class="icon-btn sm" label={t('service.sub_row.actions_for_name', { name })} align="end"
          trigger={<Icon name="ellipsis" size={15} />} items={[clear]} />}
      </div>
    </div>
  </div>;
}

// ---- the list on the Harnesses page ---------------------------------------------------------------
/** The account rows of one harness on the Harnesses page of a real workspace. */
export function SignInsSeg({ s, harness }: { s: State; harness: string }) {
  const [scope] = useState(captureSession);
  const { rows, ready } = useSignIns(scope);
  const usage = useAccountUsage(scope, usageOffered());
  const now = useNow(30_000);
  if (!scope) return null;
  const configured = signInsOffered() && (SIGN_IN_HARNESSES.includes(harness) || rows.some((x) => x.harness === harness));
  const own = configured ? ofHarness(rows, harness) : [];
  const accounts = usage.rows.filter((row) => row.harness === harness);
  const local = accounts.filter((row) => !row.signInId && row.signedIn && row.accountId);
  if (!configured && local.length === 0) return null;
  return <div class="svc-seg" aria-label={t('service.harnesses.accounts')} role="group">
    <h3 class="svc-seg-title">{t('service.harnesses.accounts')}</h3>
    <div class="svc-subs" aria-busy={configured && !ready}>
      <div class="svc-sub-row svc-sub-head" aria-hidden="true">
        <div class="c-name">{t('service.harnesses.account')}</div>
        <div>{t('service.harnesses.status')}</div>
        <div>{t('service.harnesses.5_hours')}</div>
        <div>{t('service.harnesses.this_week')}</div>
        <div>{t('service.harnesses.agents')}</div>
        <div>{t('service.harnesses.model_for_new_agents')}</div>
        <div />
      </div>
      {own.map((x, i) => <SignInRow key={x.id} s={s} scope={scope} x={x} list={rows} first={i === 0} last={i === own.length - 1}
        now={now} account={accounts.find((row) => row.signInId === x.id)} />)}
      {local.map((account) => <MachineAccountRow key={account.id} s={s} scope={scope} account={account} now={now} />)}
      {ready && own.length === 0 && local.length === 0 && <Empty title={t('service.harnesses.no_name_account', { name: harnessName(harness) })} />}
    </div>
  </div>;
}

/** The button in a harness card's head that opens "Add account". */
export function AddSignInButton({ harness }: { harness: string }) {
  if (!signInsOffered() || !SIGN_IN_HARNESSES.includes(harness)) return null;
  return <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'sign-in-add', harness })}>
    <Icon name="plus" size={13} />
    {t('service.harnesses.add_account')}
  </button>;
}

function wanted(): string | null {
  return new URLSearchParams(location.hash.split('?')[1] || '').get('sign-in');
}

function SignInRow({ s, scope, x, list, first, last, now, account }: {
  s: State; scope: SessionScope; x: SignIn; list: SignIn[]; first: boolean; last: boolean; now: number; account: AccountView | undefined;
}) {
  const here = wanted() === x.id;
  const [open, setOpen] = useState(here);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { if (here) ref.current?.scrollIntoView({ block: 'center' }); }, [here]);
  const machines = machinesOf(s, x);
  const missing = new Set(machines.filter((m) => !x.registryId && harnessMissing(m, x.harness, describedHarness(m, x.harness))).map((m) => m.id));
  const available = machines.filter((m) => !missing.has(m.id));
  const machineWord = (m: Machine) => missing.has(m.id) ? stateWord(SignInMachineState.NOT_CHECKED) : accountStateWord(x, m.id);
  const missingText = t('service.add_subscription.name_is_not_installed_on_this', { name: harnessName(x.harness) });
  const agents = agentsOf(s, scope, x.id);
  const active = agents.filter((a) => a.active).length;
  const kind = signInKind(x);
  const subscription = kind === SignInKind.SUBSCRIPTION;
  const antigravity = x.harness === 'antigravity';
  const kindLine = [kindWord(x.harness, kind), x.platform && platformWord(x.harness, x.platform)].filter(Boolean).join(' · ');
  const works = available.some((m) => verifiedOn(x, m.id));
  const canSignOut = !!x.registryId || works || (!subscription && (machines.length === 0 || available.some((m) => usableOn(x, m.id))));
  const needs = available.filter((m) => !usableOn(x, m.id) || stateOn(x, m.id) === SignInMachineState.REFUSED);
  const unverified = needs.some((m) => needsRecheck(x, m.id));
  const preparing = available.some((m) => registryIssue(x, m.id) === 'preparing');
  const signInTarget = needs.find((m) => registryIssue(x, m.id) === 'auth')
    ?? (!works && !unverified && !preparing ? needs[0] : undefined);
  const preferredHere = available.filter((m) => machineEntry(x, m.id)?.preferred);
  const accounts = [...new Set(x.machines.map((e) => e.account).filter(Boolean))].join(', ');
  const choices = currentChoices(scope) ?? [];
  const models = new Map<string, string>();
  for (const c of choices) {
    if (c.harness !== x.harness || c.result.case !== 'description') continue;
    if (antigravity && (c.signInId !== x.id || !c.result.value.signedIn)) continue;
    for (const m of c.result.value.models) if (!models.has(m.id)) models.set(m.id, m.label || m.id);
  }
  if (x.defaultModelId && !models.has(x.defaultModelId)) models.set(x.defaultModelId, x.defaultModelId);
  const { five, week } = limitWindows(account?.limits ?? (subscription && !antigravity ? limitViews(x) : []));
  const restriction = account ? accountRestriction(account, now) : null;
  const clear = useClearRestriction(scope, account, restriction);
  const run = (work: Promise<unknown>) => { void work.catch((e) => fail(scope, e)); };
  const items: (MenuItem | false)[] = [
    ...available.filter((m) => usableOn(x, m.id)).map((m): MenuItem => {
      const marked = !!machineEntry(x, m.id)?.preferred;
      return { label: t('service.sub_row.use_for_new_agents_on_name', { name: m.name }), icon: 'star', checked: marked, disabled: !x.enabled,
        onSelect: () => run(setPreferred(scope, x.id, m.id, !marked)) };
    }),
    { label: x.enabled ? t('service.sub_row.turn_off') : t('service.sub_row.turn_on'), icon: x.enabled ? 'pause' : 'play', hint: x.enabled ? t('service.sub_row.no_agent_starts_on_it_running') : null,
      onSelect: () => run(updateSignIn(scope, x.id, { enabled: !x.enabled })) },
    { label: t('service.sub_row.rename'), icon: 'pencil', onSelect: () => act.openDialog({
      type: 'rename', title: t('signins.rename_title'), value: x.name, waitForReply: true,
      taken: list.filter((y) => y.harness === x.harness && y.id !== x.id).map((y) => y.name),
      onRename: (v: string) => updateSignIn(scope, x.id, { name: v }).then(() => true, (e) => { fail(scope, e); return false; }),
    }) },
    !first && { label: t('signins.move_up'), icon: 'arrow-up', onSelect: () => run(updateSignIn(scope, x.id, { position: Math.max(0, x.position - 1) })) },
    !last && { label: t('signins.move_down'), icon: 'arrow-down', onSelect: () => run(updateSignIn(scope, x.id, { position: x.position + 1 })) },
    available.length > 0 && { label: t('service.sub_row.check_sign_in_again'), icon: 'refresh-cw', onSelect: () => run(checkSignIn(scope, x.id)) },
    clear,
    (!x.registryId && (!subscription || hasPastedSubscription(x.harness))) && { label: replaceWord(kind), icon: 'key-round', onSelect: () => act.openDialog({ type: 'sign-in-machine', signIn: x.id, token: true }) },
    { sep: true },
    ...(subscription ? (antigravity ? available : needs).map((m): MenuItem => ({
      label: t(antigravity && verifiedOn(x, m.id) ? 'signins.sign_in_again_on' : 'signins.sign_in_on', { machine: m.name }),
      icon: 'log-in', onSelect: () => act.openDialog({ type: 'sign-in-machine', signIn: x.id, machine: m.id }),
    })) : []),
    canSignOut && { label: t('service.sub_row.sign_out'), icon: 'log-out', onSelect: () => act.confirm({
      title: t('service.sub_row.sign_out_of_name_2', { name: harnessName(x.harness), name_2: x.name }), body: t('signins.sign_out_body'),
      action: t('service.sub_row.sign_out'), onConfirm: () => run(signOut(scope, x.id)),
    }) },
    { label: t('service.sub_row.remove'), icon: 'trash-2', danger: true, onSelect: () => act.openDialog({ type: 'sign-in-remove', signIn: x.id }) },
  ];
  const worst = !x.enabled ? null : machines.map(machineWord).find((w) => w.tone === 'error' || w.tone === 'warn');
  return <div ref={ref} id={'sign-in-' + x.id} role="group" aria-label={x.name}
    class={cx('svc-sub', worst?.tone === 'warn' && 'warn', worst?.tone === 'error' && 'error', !x.enabled && 'dim', here && 'usg-here')}>
    <div class="svc-sub-row">
      <div class="c-name">
        <button type="button" class={cx('svc-twist', open && 'open')} aria-expanded={open}
          aria-label={open ? t('service.sub_row.hide_agents_on_name', { name: x.name }) : t('service.sub_row.show_agents_on_name', { name: x.name })} onClick={() => setOpen(!open)}>
          <Icon name="chevron-right" size={13} />
        </button>
        <div class="col">
          <span class="row" style="gap:6px">
            <b>{x.name}</b>
            {preferredHere.length > 0 && x.enabled && <span class="badge outline" data-tip={t('service.sub_row.new_name_agents_on_name_2_2', { name: harnessName(x.harness), name_2: preferredHere.map((m) => m.name).join(', ') })}>{t('service.sub_row.default')}</span>}
          </span>
          <span class="muted" style="font-size:var(--text-sm)">{kindLine}</span>
          <span class="muted truncate" style="font-size:var(--text-sm)">{[accounts, machines.map((m) => m.name).join(', ')].filter(Boolean).join(' · ')}</span>
        </div>
      </div>
      <div class="c-state">
        {x.enabled && restriction && <RestrictionStatus restriction={restriction} />}
        {x.attempt && (!x.registryId || x.attempt.state !== SignInAttemptState.SIGNED_IN || verifiedOn(x, x.attempt.runnerId)) && <AttemptSummary attempt={x.attempt} />}
        {!x.enabled ? <span class="row" style="gap:6px"><i class="dot idle" /><span>{t('service.sub_state.turned_off')}</span></span>
          : machines.map((m) => { const w = machineWord(m);
            return <span key={m.id} class="row" style="gap:6px" data-machine={m.id}>
              <i class={cx('dot', w.dot)} />
              <span class={toneClass(w.tone)} style={w.tone && w.tone !== 'success' ? 'font-weight:var(--weight-medium)' : ''}>{machines.length > 1 ? m.name + ' · ' + w.word : w.word}</span>
              {missing.has(m.id) && <span class="muted">{missingText}</span>}
            </span>; })}
        {x.enabled && unverified && <button type="button" class="link" style="justify-self:start" onClick={() => run(checkSignIn(scope, x.id))}>
          {t('service.sub_row.check_sign_in_again')}
        </button>}
      </div>
      <div class="c-use" data-label={t('service.harnesses.5_hours')}><Window limit={five} now={now} /></div>
      <div class="c-use" data-label={t('service.harnesses.this_week')}><Window limit={week} now={now} /></div>
      <div class="c-agents" data-label={t('service.harnesses.agents')}>
        {agents.length ? <>
          <button type="button" class="link" onClick={() => setOpen(true)}>{t('signins.used_by', { count: agents.length })}</button>
          <span class="muted">{(" " + t('service.sub_row.active_running', { active }))}</span>
        </> : <span class="faint">{t('service.sub_row.none')}</span>}
      </div>
      <div class="c-model" data-label={t('service.harnesses.model_for_new_agents')}>
        <select class="select" aria-label={t('service.sub_row.model_for_new_agents_on_name', { name: x.name })} value={x.defaultModelId ?? ''}
          onChange={(e) => run(updateSignIn(scope, x.id, { defaultModelId: e.currentTarget.value }))}>
          <option value="">{t('service.harnesses.harness_default')}</option>
          {[...models].map(([id, label]) => <option key={id} value={id}>{label}</option>)}
        </select>
      </div>
      <div class="c-act">
        {signInTarget && <button type="button" class="btn sm primary" onClick={() => act.openDialog({ type: 'sign-in-machine', signIn: x.id, machine: signInTarget.id })}>{t('service.sub_row.sign_in')}</button>}
        <Menu class="icon-btn sm" label={t('service.sub_row.actions_for_name', { name: x.name })} align="end" width={250} trigger={<Icon name="ellipsis" size={15} />}
          items={items.filter((i): i is MenuItem => !!i)} />
      </div>
    </div>
    {open && <div class="svc-sub-agents">
      <ul class="svc-lines" aria-label={t('signins.machines')}>
        {machines.map((m) => { const e = missing.has(m.id) ? undefined : machineEntry(x, m.id); const w = machineWord(m); const at = checkedAt(e);
          return <li key={m.id}>
            <i class={cx('dot', w.dot)} />
            <b>{m.name}</b>
            <span class={toneClass(w.tone)}>{w.word}</span>
            {missing.has(m.id) && <span class="muted">{missingText}</span>}
            {e?.state === SignInMachineState.REFUSED && checkFailureText(e.checkFailure) && <span>{checkFailureText(e.checkFailure)}</span>}
            {e?.account && <span class="muted truncate">{e.account}</span>}
            {at > 0 && <span class="faint">{ago(at, now)}</span>}
          </li>; })}
      </ul>
      {agents.length === 0 ? <span class="muted">{t('signins.no_agent_uses_it')}</span> : agents.map(({ agent }) => <a key={agent.id} class="list-row" href={href(routeForAgent(s, agent))}>
        <b style="font-weight:var(--weight-medium)">{agent.name}</b>
        <span class="muted truncate grow">{byId(s.projects, agent.project)?.name ?? ''}</span>
      </a>)}
    </div>}
  </div>;
}

// ---- the sign-in terminal --------------------------------------------------------------------------
/** Terminal attempts belong to the dialog. A waiting Codex device sign-in outlives it. */
function useAttempt(scope: SessionScope | null, attempt: SignInAttempt | undefined, harness: string, method = machineMethod(harness)) {
  const device = method === SignInMethod.DEVICE_CODE;
  const [started, setStarted] = useState<SignInAttempt>();
  const [output, setOutput] = useState<Uint8Array[]>([]);
  const [address, setAddress] = useState('');
  const [methods, setMethods] = useState<string[]>([]);
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  const sequence = useRef(0);
  const queue = useRef<Promise<void>>(Promise.resolve());
  const follow = useRef<AbortController | null>(null);
  const starting = useRef(false);
  const mounted = useRef(true);
  // A start reply can arrive between removal of the dialog and passive cleanup.
  // Stop accepting private output as part of the unmount itself.
  useLayoutEffect(() => () => { mounted.current = false; follow.current?.abort(); }, []);
  const own = started && attempt?.id === started.id ? attempt : started;
  const current = own ?? (device && attempt && attemptOpen(attempt) ? attempt : undefined);
  const running = !!current && attemptOpen(current);
  const start = async (signInId: string, runnerId: string) => {
    if (!scope || starting.current || (running && !error)) return;
    starting.current = true;
    setPending(true);
    setError('');
    try {
      if (running && current) await cancelMachineSignIn(scope, current.id);
      follow.current?.abort();
      setStarted(undefined);
      setAddress('');
      setMethods([]);
      setOutput([]);
      sequence.current = 0;
      const begun = await startMachineSignIn(scope, signInId, runnerId, method);
      if (!begun) return;
      // Closing the dialog does not end an attempt. A late start reply belongs to the sign-in
      // watch, which keeps the attempt and its eventual outcome visible after this hook unmounts.
      if (!mounted.current) return;
      setStarted(begun);
      if (device) return;
      const controller = new AbortController();
      follow.current = controller;
      const decoder = new TextDecoder();
      let cursorText = '';
      let advertisedAddress = false;
      void followOutput(scope, begun.id, controller.signal, (data) => {
        setOutput((pieces) => [...pieces, data]);
        if (!advertisedAddress && (harness === 'cursor' || method === SignInMethod.REGISTRY)) {
          cursorText = (cursorText + decoder.decode(data, { stream: true })).slice(-16384);
          const found = outputAddress(cursorText);
          if (found) setAddress(found);
        }
      }, (found) => {
        advertisedAddress = true;
        setMethods([]);
        setAddress(webAddress(found));
      }, setMethods).catch((e) => {
        if (!controller.signal.aborted && scope.isCurrent()) setError(reason(e));
      });
    } catch (e) {
      if (mounted.current && scope.isCurrent()) setError(reason(e));
    } finally {
      starting.current = false;
      if (mounted.current) setPending(false);
    }
  };
  const enqueue = (input: Parameters<typeof sendInput>[3]) => {
    const controller = follow.current;
    if (!scope || !own || !running || !controller || controller.signal.aborted) return;
    const next = ++sequence.current;
    queue.current = queue.current.then(async () => {
      if (!controller.signal.aborted) await sendInput(scope, own.id, next, input);
    }).catch((e) => {
      if (!controller.signal.aborted && scope.isCurrent()) {
        controller.abort();
        setError(reason(e));
      }
    });
  };
  const write = (text: string | Uint8Array, authorizationCode = false) => {
    const data = typeof text === 'string' ? new TextEncoder().encode(text) : text;
    for (let i = 0; i < data.length; i += INPUT_BYTES) enqueue({ data: data.subarray(i, i + INPUT_BYTES), authorizationCode });
  };
  const stop = () => {
    if (scope && current && running) void cancelMachineSignIn(scope, current.id).catch((e) => {
      if (mounted.current && scope.isCurrent()) setError(reason(e));
    });
  };
  // Closing a dialog stops following its private terminal, but the runner keeps exchanging the
  // sign-in. Its outcome arrives through the sign-in watch and remains visible in the list.
  const leave = () => { follow.current?.abort(); };
  const panel = own && !device ? { stop, write, output, running, resize: (cols: number, rows: number) => enqueue({ cols, rows }) } : undefined;
  return { start, stop, leave, panel, own, address, device, running, pending, error, methods, choose(index: number) {
    const choice = index + 1;
    setMethods([]);
    enqueue({ registryChoice: choice, data: new TextEncoder().encode(choice + "\r") });
  } };
}

function failedAttempt(attempt: SignInAttempt | undefined): string {
  if (!attempt) return '';
  if (attempt.state === SignInAttemptState.FAILED) return attempt.errorMessage || t('signins.program_ended');
  if (attempt.state === SignInAttemptState.EXPIRED || attempt.state === SignInAttemptState.CANCELLED) return ATTEMPT_WORD[attempt.state] ?? '';
  return '';
}

function TerminalAttempt({ terminal, harness, signIn, account, retry }: {
  terminal: ReturnType<typeof useAttempt>; harness: string; signIn?: SignIn; account: string; retry: () => void;
}) {
  if (terminal.device) return null;
  const own = terminal.own;
  const failure = terminal.error || (terminal.pending ? '' : failedAttempt(own));
  if (!own && !failure && !terminal.pending) return null;
  if (!own && terminal.pending) return <p class="muted" role="status">{t('live.signin.terminal_panel.starting_sign_in')}</p>;
  return <>{terminal.running && terminal.methods.length > 0 && <div class="signin-step-actions">
    {terminal.methods.map((label, index) => <button type="button" class={cx('btn', index === 0 && 'primary')} onClick={() => terminal.choose(index)}>{label}</button>)}
  </div>}<SignInPanel key={own?.id} terminal={terminal.panel} address={terminal.address}
    registry={harness === 'registry'} guided={usesAuthorizationCode(harness)} harness={harness === 'registry' ? account : harness === 'antigravity' ? t('signins.google') : harnessName(harness)} retry={retry} error={failure}
    success={own?.state === SignInAttemptState.SIGNED_IN}
    account={(own && signIn && machineEntry(signIn, own.runnerId)?.account) || account} /></>;
}

/** The button that ends a waiting device sign-in. */
function CancelAttempt({ attempt }: { attempt: ReturnType<typeof useAttempt> }) {
  if (!attempt.device || !attempt.running) return null;
  return <button type="button" class="btn" onClick={attempt.stop}>{t('signins.cancel_sign_in')}</button>;
}

// ---- Add account -----------------------------------------------------------------------------------
type Folder = 'existing' | 'separate' | 'advanced';
function machinesWith(s: State, harness: string): Machine[] {
  return s.machines.filter((m) => hasHarness(m, harness));
}

function useCredentialDraft(kind: SignInKind | undefined, platform: PlatformFields | undefined) {
  const [key, setKey] = useState('');
  const [draft, setDraft] = useState<{ platform: string; values: Record<string, string>; file?: File }>();
  const current = platform && draft?.platform === platform.platform ? draft : undefined;
  const values = current?.values ?? {};
  const variables = (platform?.variables ?? []).flatMap((name) => {
    const value = values[name];
    return value ? [{ name, value }] : [];
  });
  const credentials = platform?.credentialsFile ? current?.file : undefined;
  const keyValid = tokenShaped(key);
  const fileTooLarge = !!credentials && credentials.size > CREDENTIALS_BYTES;
  const longVariable = variables.find(({ value }) => bytes(value) > VARIABLE_BYTES)?.name;
  const error = kind === SignInKind.KEY && key && !keyValid ? t('signins.key_shape')
    : fileTooLarge ? t('signins.credentials_too_large')
    : longVariable ? t('signins.variable_too_long', { name: longVariable }) : '';
  return {
    key, setKey, values, error,
    setVariable(name: string, value: string) {
      if (platform) setDraft({ ...current, platform: platform.platform, values: { ...values, [name]: value } });
    },
    setFile(file: File | undefined) {
      if (platform) setDraft({ platform: platform.platform, values, file });
    },
    ready: kind === SignInKind.KEY ? keyValid : !!platform && !error,
    clear() { setKey(''); setDraft(undefined); },
    async secret(): Promise<SignInSecret> {
      if (kind === SignInKind.KEY) return { case: 'apiKey', value: key };
      const credentialsFile = credentials ? new Uint8Array(await credentials.arrayBuffer()) : undefined;
      return { case: 'platform', value: { platform: platform!.platform, variables, credentialsFile } };
    },
  };
}

function CredentialFields({ harness, kind, platform, draft, pending }: {
  harness: string; kind: SignInKind | undefined; platform: PlatformFields | undefined; draft: ReturnType<typeof useCredentialDraft>; pending: boolean;
}) {
  return <>
    {kind === SignInKind.KEY && <div class="field">
      <label for="si-key">{keyWord(harness)}</label>
      <input id="si-key" class="input mono" type="password" autocomplete="off" spellcheck={false}
        disabled={pending} value={draft.key} onInput={(e) => draft.setKey(e.currentTarget.value)} />
    </div>}
    {platform?.variables.map((name, i) => <div class="field" key={name}>
      <label for={'si-variable-' + i}>{name}</label>
      <input id={'si-variable-' + i} class="input mono"
        {...(platform.secretVariables.includes(name) ? { type: 'password' as const } : { type: 'text' as const })}
        autocomplete="off" spellcheck={false} disabled={pending} value={draft.values[name] ?? ''}
        onInput={(e) => draft.setVariable(name, e.currentTarget.value)} />
    </div>)}
    {platform?.credentialsFile && <div class="field">
      <label for="si-credentials">{t('signins.credentials_file')}</label>
      <input id="si-credentials" class="input" type="file" disabled={pending}
        onChange={(e) => draft.setFile(e.currentTarget.files?.[0])} />
    </div>}
    {draft.error && <p class="error-text" role="alert">{draft.error}</p>}
  </>;
}

function AddSignIn({ s, d }: { s: State; d: DialogState }) {
  const harness: string = d.harness;
  const antigravity = harness === 'antigravity';
  const [scope] = useState(captureSession);
  const { rows, ready } = useSignIns(scope);
  const candidates = machinesWith(s, harness);
  const [name, setName] = useState(() => suggestSignInName(harness, rows));
  const editedName = useRef(false);
  useEffect(() => { if (!editedName.current) setName(suggestSignInName(harness, rows)); }, [rows, harness]);
  const [machine, setMachine] = useState<string>(d.machine ?? candidates.find((m) => m.status === 'online')?.id ?? '');
  const [folder, setFolder] = useState<Folder>('separate');
  const [home, setHome] = useState('');
  const [secretText, setSecretText] = useState('');
  const [added, setAdded] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const [pickedKind, setKind] = useState(SignInKind.SUBSCRIPTION);
  const [pickedPlatform, setPlatform] = useState('');
  const methods = useSignInMethods(scope, harness);
  const kinds = (methods?.kinds ?? []).filter((kind) => KIND_WORD[kind] && (kind !== SignInKind.PLATFORM || methods?.platforms.length));
  const kind = added ? SignInKind.SUBSCRIPTION : kinds.includes(pickedKind) ? pickedKind : kinds[0];
  const subscription = kind === SignInKind.SUBSCRIPTION;
  const platforms = kind === SignInKind.PLATFORM ? methods?.platforms ?? [] : [];
  const platform = platforms.find((p) => p.platform === pickedPlatform) ?? platforms[0];
  const credentials = useCredentialDraft(kind, platform);
  const signIn = rows.find((x) => x.id === added);
  const terminal = useAttempt(scope, signIn?.attempt, harness);
  const m = byId(candidates, machine);
  const loginFolder = usesLoginFolder(harness);
  const problem = nameProblem(name, harness, rows, added ?? undefined);
  const nameWhy = problem === 'empty' ? t('service.add_subscription.give_the_account_a_name') : problem === 'taken' ? t('service.add_subscription.this_harness_already_has_an_account')
    : problem === 'long' ? t('signins.name_too_long') : '';
  const machineWhy = !m ? t('signins.no_machine', { name: harnessName(harness) })
    : m.status !== 'online' ? t('service.add_subscription.name_is_offline', { name: m.name })
    : loginFolder && folder === 'advanced' && !home.trim().startsWith('/') ? t('service.add_subscription.use_an_absolute_login_folder') : '';
  const [manualToken, setManualToken] = useState(false);
  const pastes = subscription && hasPastedSubscription(harness) && manualToken;
  const secret = pastes ? subscriptionSecret(harness, secretText) : undefined;
  const why = nameWhy || (!ready ? t('signins.accounts_loading') : subscription ? machineWhy : '');
  // A separate Codex sign-in has no secret to paste. Its session comes from the device sign-in on the chosen machine.
  const device = harness === 'codex' && folder === 'separate';
  const close = () => { terminal.leave(); act.closeDialog(); };
  const current = () => !!scope?.isCurrent();
  // The record comes first, so that an attempt has a sign-in to store into. A second click reuses it.
  const ensure = async (material?: SignInSecret): Promise<string | undefined> => {
    if (added) return added;
    editedName.current = true;
    const made = await addSignIn(scope!, harness, name.trim(), material);
    if (made) setAdded(made.id);
    return made?.id;
  };
  const attempt = signIn?.attempt?.runnerId === machine ? signIn.attempt : undefined;
  const verified = !!signIn && verifiedOn(signIn, machine);
  const inTerminal = !verified && !terminal.device && !!(terminal.own || terminal.error || terminal.pending);
  const attemptBusy = attemptOpen(attempt) || terminal.pending || terminal.running;
  const blocked = inTerminal || !kind || !!why || pending || (subscription
    ? attemptBusy || (pastes && !secret)
    : !credentials.ready);
  const terminalWhy = why || (pending ? t('signins.saving') : attemptBusy ? t('signins.attempt_in_progress') : '');
  const submitWhy = why || (!kind ? t(methods === undefined ? 'signins.methods_loading' : 'signins.methods_unavailable')
    : pending ? t('signins.saving') : attemptBusy ? t('signins.attempt_in_progress')
    : subscription && pastes && !secret ? t(secretText ? 'signins.enter_token' : 'signins.paste_or_terminal')
    : !subscription && !credentials.ready ? credentials.error || t('signins.enter_key') : '');
  const submit = async () => {
    if (!scope || blocked) return;
    setPending(true); setError('');
    try {
      if (!subscription) {
        await addSignIn(scope, harness, name.trim(), await credentials.secret());
        if (current()) act.closeDialog();
        return;
      }
      if (secret) {
        if (added) await replaceSignInSecret(scope, added, secret);
        else await ensure(secret);
        if (current()) act.closeDialog();
        return;
      }
      const id = await ensure();
      if (id && current() && (device || !loginFolder)) await terminal.start(id, machine);
      else if (id && current()) await startMachineSignIn(scope, id, machine, SignInMethod.EXISTING_FOLDER, folder === 'advanced' ? home.trim() : undefined);
    } catch (e) { if (current()) setError(reason(e)); } finally { if (current()) setPending(false); }
  };
  const startFromDialog = async (importExisting = false) => {
    if (!scope || !subscription || nameWhy || machineWhy || pending || (attemptBusy && !terminal.error)) return;
    setPending(true); setError('');
    try {
      const id = await ensure();
      if (!id || !current()) return;
      if (importExisting) await startMachineSignIn(scope, id, machine, SignInMethod.EXISTING_FOLDER);
      else await terminal.start(id, machine);
    } catch (e) { if (current()) setError(reason(e)); } finally { if (current()) setPending(false); }
  };
  return <Dialog title={t('service.add_subscription.add_account_name', { name: harnessName(harness) })} size={inTerminal ? 'signin-wide' : ''}
    onClose={pending ? () => {} : close} onSubmit={submit} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{verified ? t('service.add_subscription.done') : t('service.add_subscription.cancel')}</button>
      {!inTerminal && !verified && (!subscription || pastes || (loginFolder && folder !== 'separate')) && <>
        {blocked && <span id="si-submit-why">{submitWhy}</span>}
        <button type="submit" class="btn primary" disabled={blocked} aria-describedby={blocked ? 'si-submit-why' : undefined}>{t('service.add_subscription.add_account')}</button>
      </>}
    </>}>
    {!inTerminal && !verified && <>
    {kinds.length > 0 && <div class="field">
      <label for="si-kind">{t('signins.kind')}</label>
      <select id="si-kind" class="select" value={kind} disabled={!!added || pending} onChange={(e) => {
        setKind(Number(e.currentTarget.value)); setPlatform(''); setSecretText(''); credentials.clear(); setError('');
      }}>
        {kinds.map((option) => <option key={option} value={option}>{kindWord(harness, option)}</option>)}
      </select>
    </div>}
    {!kind && <p role="status" class="muted">{t(methods === undefined ? 'signins.methods_loading' : 'signins.methods_unavailable')}</p>}
    <div class="field">
      <label for="si-name">{t('service.add_subscription.name')}</label>
      <input id="si-name" class="input" value={name} disabled={pending || !!added} onInput={(e) => { editedName.current = true; setName(e.currentTarget.value); }} autofocus />
      {nameWhy && <span class="error">{nameWhy}</span>}
    </div>
    {platform && <div class="field">
      <label for="si-platform">{t('signins.kind.platform')}</label>
      <select id="si-platform" class="select" value={platform.platform} disabled={pending} onChange={(e) => {
        setPlatform(e.currentTarget.value); credentials.clear(); setError('');
      }}>
        {platforms.map((option) => <option key={option.platform} value={option.platform}>{platformWord(harness, option.platform)}</option>)}
      </select>
    </div>}
    {!subscription && <CredentialFields key={platform?.platform ?? kind} harness={harness} kind={kind} platform={platform} draft={credentials} pending={pending} />}
    {subscription && <>
    <div class="field">
      <label for="si-machine">{t('service.add_subscription.machine')}</label>
      <select id="si-machine" class="select" value={machine} disabled={pending || attemptBusy} onChange={(e) => setMachine(e.currentTarget.value)}>
        {!m && <option value="" />}
        {candidates.map((x) => <option key={x.id} value={x.id} disabled={x.status !== 'online'}>{x.name}{x.status !== 'online' ? (" " + t('service.add_subscription.offline')) : ''}</option>)}
      </select>
    </div>
    {loginFolder && <fieldset class="signin-folders" disabled={pending || terminal.running}>
      <legend>{t('service.add_subscription.login_folder')}</legend>
      <label><input type="radio" name="si-folder" value="existing" checked={folder === 'existing'} onChange={() => setFolder('existing')} />{t('service.add_subscription.use_my_existing_sign_in')}</label>
      <label><input type="radio" name="si-folder" value="separate" checked={folder === 'separate'} onChange={() => setFolder('separate')} />{t('service.add_subscription.a_separate_sign_in')}</label>
      <details open={folder === 'advanced'}>
        <summary>{t('service.add_subscription.advanced_login_folder')}</summary>
        <label><input type="radio" name="si-folder" checked={folder === 'advanced'} onChange={() => setFolder('advanced')} />{t('service.add_subscription.use_an_absolute_folder')}</label>
        <input id="si-home" aria-label={t('service.add_subscription.absolute_login_folder')} class="input mono" value={home} onInput={(e) => { setFolder('advanced'); setHome(e.currentTarget.value); }} />
      </details>
    </fieldset>}
    {hasPastedSubscription(harness) && <details onToggle={(event) => setManualToken(event.currentTarget.open)}>
      <summary>{t('signins.manual_token')}</summary>
      {pastes && <SubscriptionSecretField value={secretText} onInput={setSecretText} invalid={!!secretText && !secret} pending={pending || attemptBusy} />}
    </details>}
    <div class="row" style="gap:8px;flex-wrap:wrap">
      <button type="button" class="btn primary" disabled={!!terminalWhy} aria-describedby={terminalWhy ? 'si-terminal-why' : undefined} onClick={() => void startFromDialog()}>
        {t('service.add_subscription.sign_in_here')}
      </button>
      {antigravity && <button type="button" class="btn" disabled={!!terminalWhy} aria-describedby={terminalWhy ? 'si-terminal-why' : undefined} onClick={() => void startFromDialog(true)}>
        {t('service.add_subscription.use_my_existing_sign_in')}
      </button>}
      {terminalWhy && <span id="si-terminal-why">{terminalWhy}</span>}
    </div>
    {attempt && <AttemptLine attempt={attempt} />}
    <CancelAttempt attempt={terminal} />
    {terminal.device && terminal.error && <p role="alert" class="error-text">{terminal.error}</p>}
    </>}
    </>}
    {verified && <p role="status">{t('service.sub_state.signed_in')}</p>}
    {subscription && !verified && <TerminalAttempt terminal={terminal} harness={harness} signIn={signIn} account={name.trim()}
      retry={() => void startFromDialog()} />}
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}
function AddHarnessAccount({ s, d }: { s: State; d: DialogState }) {
  const [scope] = useState(captureSession);
  const registry = useRegistry(scope);
  const entry = registry.agents.find((agent) => harnessId(agent) === d.harness);
  if (entry) return <AgentSignIn s={s} d={{ ...d, registryId: entry.id, registryName: entry.name, another: true }} />;
  if (scope && signInsOffered() && (!registry.loaded || registry.error)) return <Dialog title={t('service.harnesses.add_account')} onClose={act.closeDialog}>
    {registry.error ? <p role="alert">{registry.error} <button type="button" class="btn sm" onClick={registry.retry}>{t('signins.retry')}</button></p>
      : <p role="status">{t('signins.accounts_loading')}</p>}
  </Dialog>;
  return <AddSignIn s={s} d={d} />;
}
registerDialog('sign-in-add', AddHarnessAccount);

function SubscriptionSecretField({ value, onInput, invalid, pending }: {
  value: string; onInput: (v: string) => void; invalid: boolean; pending: boolean;
}) {
  return <div class="field">
    <label for="si-token">{t('signins.token')}</label>
    <input id="si-token" class="input mono" type="password" autocomplete="off" spellcheck={false}
      value={value} disabled={pending} onInput={(e) => onInput(e.currentTarget.value)} />
    {invalid && <span class="error">{t('signins.token_shape')}</span>}
  </div>;
}

function AttemptLine({ attempt }: { attempt: SignInAttempt }) {
  const word = ATTEMPT_WORD[attempt.state];
  if (!word) return null;
  // A device sign-in shows a code to type on the provider's page. Copy puts it on the clipboard, and opening the page
  // copies it too, so the person only pastes.
  const copyCode = () => {
    const code = attempt.userCode;
    if (!code) return;
    copyText(code).then(() => act.toast(t('signins.copied', { code })), () => {});
  };
  const tone = attempt.state === SignInAttemptState.SIGNED_IN ? 'success-text' : attempt.state === SignInAttemptState.FAILED || attempt.state === SignInAttemptState.EXPIRED ? 'error-text' : 'muted';
  return <div class="col" style="gap:4px">
    <p role="status" class={tone}>{word}</p>
    {attempt.state === SignInAttemptState.FAILED && attempt.errorMessage && <p class={tone}>{attempt.errorMessage}</p>}
    {attemptOpen(attempt) && attempt.verificationUrl?.startsWith('https://') && <p><a class="link" href={attempt.verificationUrl} target="_blank" rel="noopener noreferrer" referrerpolicy="no-referrer" onClick={copyCode}>{attempt.verificationUrl}</a></p>}
    {attemptOpen(attempt) && attempt.userCode && <p class="row" style="gap:8px;align-items:center">{t('signins.code')} <b class="mono">{attempt.userCode}</b>
      <button type="button" class="btn sm ghost" aria-label={t('signins.copy_code_label', { code: attempt.userCode })} onClick={copyCode}><Icon name="copy" size={14} /><span>{t('signins.copy_code')}</span></button></p>}
  </div>;
}

function AttemptSummary({ attempt }: { attempt: SignInAttempt }) {
  const word = ATTEMPT_WORD[attempt.state];
  if (!word) return null;
  const open = attemptOpen(attempt);
  const tone = attempt.state === SignInAttemptState.SIGNED_IN ? 'success-text'
    : attempt.state === SignInAttemptState.FAILED || attempt.state === SignInAttemptState.EXPIRED ? 'error-text' : 'muted';
  return <span class={cx('row', 'attempt-summary', tone)} style="gap:6px" role="status">
    {open && <Icon name="loader-circle" size={14} class="auth-spin" />}
    <span>{word}{attempt.state === SignInAttemptState.FAILED && attempt.errorMessage ? ` · ${attempt.errorMessage}` : ''}</span>
  </span>;
}

// ---- Sign in to an agent, from the first run -------------------------------------------------------
// The first run's Agents step signs an agent in on the computer that the step names, as the onboarding mock's "Sign in
// to an agent" screen does. It asks for no account name and no machine. The sign-in takes the agent's name, and the
// Sign-ins page's other ways in, such as an API key or a cloud platform, stay one link away.
type AgentWay = 'existing' | 'login';
function AgentSignIn({ s, d }: { s: State; d: DialogState }) {
  const harness: string = d.harness;
  const registryId: string | undefined = d.registryId;
  const name = d.registryName || harnessName(harness);
  const [scope] = useState(captureSession);
  const { rows, ready } = useSignIns(scope);
  const [selectedMachine, setMachine] = useState(d.machine || s.machines.find((m) => m.status === 'online')?.id);
  const m = byId(s.machines, selectedMachine as string);
  const machine = m?.id ?? '';
  const [made, setMade] = useState<string | null>(d.signIn ?? null);
  // Another account always gets a sign-in of its own. Otherwise a subscription sign-in of the harness that does not
  // work yet is signed in again, instead of adding a second one.
  const [another, setAnother] = useState(!!d.another);
  const signIn = rows.find((x) => x.id === made)
    ?? (made || another ? undefined : rows.find((x) => x.enabled && x.harness === harness && (!registryId || x.registryId === registryId) && signInKind(x) === SignInKind.SUBSCRIPTION));
  const [customName, setCustomName] = useState<string | null>(null);
  let suggested = name;
  for (let n = 2; nameProblem(suggested, harness, rows) === 'taken'; n++) suggested = `${name} ${n}`;
  const label = customName ?? suggested;
  const problem = registryId && !made && !signIn && nameProblem(label, harness, rows);
  const own = signIn?.attempt?.runnerId === machine ? signIn.attempt : undefined;
  const terminal = useAttempt(scope, own, harness, registryId ? SignInMethod.REGISTRY : machineMethod(harness));
  const [pending, setPending] = useState<AgentWay | null>(null);
  const [error, setError] = useState('');
  const current = () => !!scope?.isCurrent();
  const offline = !m || m.status !== 'online';
  const state = signIn && m ? stateOn(signIn, m.id) : undefined;
  const works = !!signIn && verifiedOn(signIn, machine);
  const unverified = signIn && needsRecheck(signIn, machine);
  const saved = own?.state === SignInAttemptState.SIGNED_IN;
  const preparing = signIn && registryIssue(signIn, machine) === 'preparing';
  const verifying = preparing || (saved && state === SignInMachineState.NOT_CHECKED);
  const busy = !!problem || !ready || verifying || !!pending || terminal.pending || terminal.running || (!registryId && attemptOpen(own));
  const inTerminal = !saved && !terminal.device && !!(terminal.own || terminal.error || terminal.pending);
  const close = () => { terminal.leave(); act.closeDialog(); };
  const ensure = async (): Promise<string | undefined> => {
    if (made) return made;
    if (signIn) return signIn.id;
    const x = await addSignIn(scope!, harness, label.trim(), undefined, registryId);
    if (x) setMade(x.id);
    return x?.id;
  };
  const start = async (which: AgentWay) => {
    if (!scope || offline || busy) return;
    setPending(which); setError('');
    try {
      const id = await ensure();
      if (!id || !current()) return;
      if (which === 'existing') await startMachineSignIn(scope, id, machine, SignInMethod.EXISTING_FOLDER);
      else {
        if (registryId && own && attemptOpen(own) && !terminal.own) await cancelMachineSignIn(scope, own.id);
        await terminal.start(id, machine);
      }
    } catch (e) { if (current()) setError(reason(e)); } finally { if (current()) setPending(null); }
  };
  const where = d.thisComputer ? t('setup.agents.on_this_computer') : t('setup.agents.on_machine', { machine: m?.name ?? '' });
  // The sign-in on the computer is one account, so another account signs in anew. Claude Code's is left out until the
  // runner can give an agent the session without signing out the owner's login folder (issue 2099).
  const existing = !registryId && !another && (harness === 'antigravity' || harness === 'codex');
  const way = (icon: string, title: string, detail: string, action: string, which: AgentWay) => <li class="gs-row">
    <span class="gs-tile"><Icon name={icon} size={15} /></span>
    <span><b>{title}</b><small>{detail}</small></span>
    <span class="gs-end">{pending === which || (which === 'login' && terminal.running && terminal.device)
      ? <span class="gs-state off"><Icon name="loader-circle" size={14} class="auth-spin" />{t('setup.agents.signin.waiting')}</span>
      : <button type="button" class="btn sm" disabled={offline || busy} onClick={() => void start(which)}>{action}</button>}</span>
  </li>;
  const addAnother = () => { terminal.leave(); setMade(null); setCustomName(null); setAnother(true); setError(''); };
  return <Dialog title={t(another ? 'setup.agents.signin.title_another' : 'setup.agents.signin.title', { name })} size={inTerminal ? 'signin-wide' : ''} onClose={pending ? () => {} : close} foot={<>
    {!registryId && !works && !inTerminal && <button type="button" class="btn ghost" disabled={busy}
      onClick={() => { terminal.leave(); act.openDialog({ type: 'sign-in-add', harness, machine }); }}>
      {t('setup.agents.signin.other_ways')}
    </button>}
    {works && <button type="button" class="btn ghost" onClick={addAnother}>{t('setup.agents.signin.add_another')}</button>}
    <button type="button" class={cx('btn', (works || preparing) && 'primary')} disabled={!!pending} onClick={close}>
      {t(works || preparing ? 'service.harness_sign_in.done' : 'service.add_subscription.cancel')}
    </button>
  </>}>
    {registryId && !inTerminal && s.machines.length > 1 && <div class="field">
      <label for="registry-runner">{t('service.add_subscription.machine')}</label>
      <select class="select" id="registry-runner" value={machine} disabled={busy}
        onChange={(event) => { setMachine(event.currentTarget.value); setError(''); }}>
        {s.machines.map((client) => <option key={client.id} value={client.id} disabled={client.status !== 'online'}>{client.name}</option>)}
      </select>
    </div>}
    {works || preparing ? <ul class="gs-rows" style="border-top:0"><li class="gs-row">
      <span class="gs-tile ok"><Icon name="circle-check" size={15} /></span>
      <span><b>{t('setup.agents.signin.signed_in', { name: signIn?.name ?? name })}</b>
        <small>{[where, signIn && m && machineEntry(signIn, m.id)?.account].filter(Boolean).join(' · ')}</small></span>
      {works && <span class="gs-end"><span class="gs-state ok"><Icon name="circle-check" size={14} />{t('setup.agents.ready')}</span></span>}
    </li></ul> : !inTerminal && <>
      {registryId && !signIn && !made && <div class="field">
        <label for="registry-account-name">{t('service.add_subscription.name')}</label>
        <input id="registry-account-name" class="input" value={label} disabled={!!pending} onInput={(event) => setCustomName(event.currentTarget.value)} />
        {problem && <small role="status">{t(problem === 'taken' ? 'service.add_subscription.this_harness_already_has_an_account' : problem === 'long' ? 'signins.name_too_long' : 'service.add_subscription.give_the_account_a_name')}</small>}
      </div>}
      {(!registryId || s.machines.length <= 1) && <p class="muted">{where}</p>}
      <ul class="gs-rows" aria-label={t('setup.agents.signin.ways')}>
        {existing && way('monitor', t(d.thisComputer ? 'setup.agents.signin.existing_here' : 'setup.agents.signin.existing_on', { machine: m?.name ?? '' }),
          t('setup.agents.signin.existing_detail', { name }), t('setup.agents.signin.existing_action'), 'existing')}
        {registryId ? way('external-link', name, t('signins.registry_login_detail'), t('auth.first_run.sign_in'), 'login') : terminal.device
          ? way('external-link', t('setup.agents.signin.device', { name }), t('setup.agents.signin.device_detail'), t('auth.first_run.sign_in'), 'login')
          : way('square-terminal', t('setup.agents.signin.terminal'), t('setup.agents.signin.terminal_detail', { name }), t('setup.agents.signin.terminal_action'), 'login')}
      </ul>
      {m && offline && <p class="error-text">{t('service.add_subscription.name_is_offline', { name: m.name })}</p>}
      {own && !saved && <AttemptLine attempt={own} />}
      <CancelAttempt attempt={terminal} />
    </>}
    {verifying && <p role="status">{t(preparing ? 'signins.state.preparing_profile' : 'setup.agents.checking')}</p>}
    {!inTerminal && signIn && (unverified || state === SignInMachineState.REFUSED) && <p role="alert">
      {state === SignInMachineState.REFUSED
        ? checkFailureText(machineEntry(signIn, machine)?.checkFailure) || t('signins.account_check_refused')
        : t('signins.state.missing_chat_profile')}
      {unverified && scope && <> · <button type="button" class="link" disabled={busy || offline}
        onClick={() => void checkSignIn(scope, signIn.id).catch((e) => fail(scope, e))}>{t('service.sub_row.check_sign_in_again')}</button></>}
    </p>}
    {!saved && !works && !preparing && <TerminalAttempt terminal={terminal} harness={registryId ? 'registry' : harness} signIn={signIn} account={signIn?.name ?? name} retry={() => void start('login')} />}
    {(error || (terminal.device && terminal.error)) && <p role="alert" class="error-text">{error || terminal.error}</p>}
  </Dialog>;
}
function SelectedAgentSignIn({ s, d }: { s: State; d: DialogState }) {
  const [scope] = useState(captureSession);
  const discover = !d.registryId && !d.signIn;
  const registry = useRegistry(discover ? scope : null);
  if (discover && (registry.loading || registry.error)) return <Dialog title={t('auth.first_run.sign_in')} onClose={act.closeDialog}>
    {registry.error ? <p role="alert">{registry.error} <button type="button" class="btn sm" onClick={registry.retry}>{t('signins.retry')}</button></p>
      : <p role="status">{t('signins.loading_registry')}</p>}
  </Dialog>;
  const entry = registry.agents.find((agent) => harnessId(agent) === d.harness);
  return <AgentSignIn s={s} d={entry ? { ...d, registryId: entry.id, registryName: entry.name } : d} />;
}
registerDialog('agent-sign-in', SelectedAgentSignIn);

// ---- Sign in on a machine, or Replace --------------------------------------------------------------
function MachineSignIn({ s, d }: { s: State; d: DialogState }) {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  const x = rows.find((y) => y.id === d.signIn);
  if (!scope || !x) return <Dialog title={t('service.harness_sign_in.sign_in_name', { name: '' })} onClose={act.closeDialog}><p class="muted">{t('signins.gone')}</p></Dialog>;
  if (x.registryId) return <AgentSignIn s={s} d={{...d, harness:x.harness, registryId:x.registryId, signIn:x.id}} />;
  return signInKind(x) === SignInKind.SUBSCRIPTION ? <SubscriptionSignIn key={x.id} s={s} d={d} scope={scope} x={x} />
    : <ReplaceCredentials key={x.id} scope={scope} x={x} />;
}
registerDialog('sign-in-machine', MachineSignIn);

function ReplaceCredentials({ scope, x }: { scope: SessionScope; x: SignIn }) {
  const kind = signInKind(x);
  const cloud = kind === SignInKind.PLATFORM;
  const methods = useSignInMethods(cloud ? scope : null, x.harness);
  const platform = methods?.platforms.find((p) => p.platform === x.platform);
  const draft = useCredentialDraft(kind, platform);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const label = replaceWord(kind);
  const submit = async () => {
    if (!draft.ready || pending) return;
    setPending(true); setError('');
    try {
      await replaceSignInSecret(scope, x.id, await draft.secret());
      if (scope.isCurrent()) act.closeDialog();
    } catch (e) {
      if (scope.isCurrent()) setError(reason(e));
    } finally {
      if (scope.isCurrent()) setPending(false);
    }
  };
  return <Dialog title={t('signins.replace_title', { action: label, name: x.name })} onClose={() => { if (!pending) act.closeDialog(); }} onSubmit={submit} foot={<>
    <button type="button" class="btn" disabled={pending} onClick={act.closeDialog}>{t('service.add_subscription.cancel')}</button>
    <button type="submit" class="btn primary" disabled={!draft.ready || pending}>{label}</button>
  </>}>
    {cloud && x.platform && <p>{platformWord(x.harness, x.platform)}</p>}
    {cloud && !platform && <p role="status" class="muted">{t(methods === undefined ? 'signins.methods_loading' : 'signins.methods_unavailable')}</p>}
    <CredentialFields harness={x.harness} kind={kind} platform={platform} draft={draft} pending={pending} />
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}

function SubscriptionSignIn({ s, d, scope, x }: { s: State; d: DialogState; scope: SessionScope; x: SignIn }) {
  const candidates = machinesWith(s, x.harness);
  const [machine, setMachine] = useState<string>(d.machine ?? candidates.find((m) => m.status === 'online')?.id ?? '');
  const [secretText, setSecretText] = useState('');
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const antigravity = x.harness === 'antigravity';
  // An attempt belongs to one machine, so the dialog of another machine does not take it up.
  const own = x.attempt?.runnerId === machine ? x.attempt : undefined;
  const terminal = useAttempt(scope, own, x.harness);
  const m = byId(candidates, machine);
  const close = () => { terminal.leave(); act.closeDialog(); };
  const offline = !m || m.status !== 'online';
  const run = async (work: () => Promise<unknown>, closes = false) => {
    if (pending) return;
    setPending(true); setError('');
    try { await work(); if (closes && scope.isCurrent()) act.closeDialog(); } catch (e) { if (scope.isCurrent()) setError(reason(e)); } finally { if (scope.isCurrent()) setPending(false); }
  };
  const pastes = hasPastedSubscription(x.harness);
  const secret = subscriptionSecret(x.harness, secretText);
  const action = replaceWord(SignInKind.SUBSCRIPTION);
  const title = t('service.harness_sign_in.sign_in_name', { name: x.name });
  const attemptBusy = terminal.pending || terminal.running || attemptOpen(own);
  const inTerminal = !terminal.device && !!(terminal.own || terminal.error || terminal.pending);
  const start = () => void terminal.start(x.id, machine);
  return <Dialog title={title} size={inTerminal ? 'signin-wide' : ''} onClose={pending ? () => {} : close}
    onSubmit={() => { if (!inTerminal && secret && !attemptBusy) void run(() => replaceSignInSecret(scope, x.id, secret), true); }} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('service.harness_sign_in.done')}</button>
      {!inTerminal && candidates.length > 0 && (m || d.token) && <button type="button" class="btn" disabled={pending || attemptBusy} onClick={() => void run(() => checkSignIn(scope, x.id))}>{t('service.harness_sign_in.check_again')}</button>}
      {!inTerminal && d.token && pastes && <button type="submit" class="btn primary" disabled={pending || attemptBusy || !secret}>{action}</button>}
    </>}>
    {!inTerminal && <>
    {!d.token && <div class="field">
      <label for="si-machine">{t('service.add_subscription.machine')}</label>
      <select id="si-machine" class="select" value={machine} disabled={pending || attemptBusy} onChange={(e) => setMachine(e.currentTarget.value)}>
        {!m && <option value="" />}
        {candidates.map((y) => <option key={y.id} value={y.id} disabled={y.status !== 'online'}>{y.name}{y.status !== 'online' ? (" " + t('service.add_subscription.offline')) : ''}</option>)}
      </select>
    </div>}
    {d.token && pastes && <SubscriptionSecretField value={secretText} onInput={setSecretText} invalid={!!secretText && !secret} pending={pending || attemptBusy} />}
    {!d.token && <div class="row" style="gap:8px;flex-wrap:wrap">
      <button type="button" class="btn primary" disabled={offline || pending || attemptBusy} onClick={start}>
        {t('service.harness_sign_in.sign_in_here')}
      </button>
      {(antigravity || usesLoginFolder(x.harness)) && <button type="button" class="btn" disabled={offline || pending || attemptBusy} onClick={() => void run(() => startMachineSignIn(scope, x.id, machine, SignInMethod.EXISTING_FOLDER))}>
        {t('service.add_subscription.use_my_existing_sign_in')}
      </button>}
    </div>}
    {own && !d.token && <AttemptLine attempt={own} />}
    <CancelAttempt attempt={terminal} />
    </>}
    {!d.token && <TerminalAttempt terminal={terminal} harness={x.harness} signIn={x} account={x.name} retry={start} />}
    {(error || terminal.device && terminal.error) && <p role="alert" class="error-text">{error || terminal.error}</p>}
  </Dialog>;
}

// ---- Remove ------------------------------------------------------------------------------------------
function RemoveSignIn({ s, d }: { s: State; d: DialogState }) {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  const x = rows.find((y) => y.id === d.signIn);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState('');
  const active = scope && x ? agentsOf(s, scope, x.id).filter((a) => a.active) : [];
  const remove = async () => {
    if (!scope || !x || pending) return;
    setPending(true); setError('');
    try { await removeSignIn(scope, x.id); if (scope.isCurrent()) act.closeDialog(); } catch (e) { if (scope.isCurrent()) setError(reason(e)); } finally { if (scope.isCurrent()) setPending(false); }
  };
  const close = () => { if (!pending) act.closeDialog(); };
  return <Dialog title={x ? t('service.sub_row.remove_name_2', { name: harnessName(x.harness), name_2: x.name }) : t('signins.remove_sign_in')} onClose={close} onSubmit={remove} foot={<>
      <button type="button" class="btn" disabled={pending} onClick={close}>{t('service.add_subscription.cancel')}</button>
      <button type="submit" class="btn danger" disabled={!x || pending} aria-busy={pending}>{t('signins.remove_sign_in')}</button>
    </>}>
    {!x ? <p class="muted">{t('signins.gone')}</p> : <>
      <p style="line-height:1.55">{active.length ? t('signins.remove_stops', { count: active.length }) : t('signins.remove_no_agents')}</p>
      {active.length > 0 && <ul class="col" style="gap:4px" aria-label={t('signins.agents_that_stop')}>
        {active.map(({ agent }) => <li key={agent.id} class="row">
          <Icon name="triangle-alert" size={14} class="warn-text" />
          <a class="link" href={href(routeForAgent(s, agent))} onClick={() => act.closeDialog()}>{agent.name}</a>
          <span class="muted truncate">{byId(s.projects, agent.project)?.name ?? ''}</span>
        </li>)}
      </ul>}
    </>}
    {error && <p role="alert" class="error-text">{error}</p>}
  </Dialog>;
}
registerDialog('sign-in-remove', RemoveSignIn);

// ---- New project ---------------------------------------------------------------------------------------
/**
 * The sign-ins that a new project's lead may use: the enabled sign-ins of its harness that can be used on its machine.
 * The owner's pick holds while it is in the list, and otherwise the preferred one is chosen. Without the service, or
 * for a harness whose sign-ins the server does not hold yet, nothing is chosen.
 */
export function useLeadSignIn(harness: string, runnerId: string, picked: string | undefined): { rows: SignIn[]; id: string | undefined; shown: boolean } {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  const own = useMemo(() => ofHarness(rows, harness).filter((x) => x.enabled && usableOn(x, runnerId)), [rows, harness, runnerId]);
  const shown = !!scope && signInsOffered() && SIGN_IN_HARNESSES.includes(harness);
  const id = own.some((x) => x.id === picked) ? picked : preferredOn(rows, harness, runnerId)?.id;
  return { rows: own, id: shown ? id : undefined, shown };
}
/** The menu of the lead's sign-in in New project. */
export function LeadSignInMenu({ lead, onPick, trigger }: {
  lead: ReturnType<typeof useLeadSignIn>; onPick: (id: string) => void; trigger: (label: string) => ComponentChildren;
}) {
  if (!lead.shown) return null;
  const current = lead.rows.find((x) => x.id === lead.id);
  return <Menu class="pick" label={t('signins.lead_account')} disabled={!lead.rows.length} trigger={trigger(current?.name ?? t('signins.no_account'))}
    items={lead.rows.map((x) => ({ label: x.name, checked: x.id === lead.id, onSelect: () => onPick(x.id) }))} />;
}

// ---- the note of a refused start ------------------------------------------------------------------------
/** The note of a start that the harness refused: it names the sign-in and opens it, and offers "Sign in on {machine}". */
export function RefusedStartNote({ s, signInId, runnerId }: { s: State; signInId: string; runnerId: string }) {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  const x = rows.find((y) => y.id === signInId);
  if (!x) return null;
  const machine = machineName(s, runnerId);
  return <div class="callout warn" role="note" aria-label={t('signins.refused_note_label')}>
    <Icon name="key-round" size={15} />
    <span class="grow">{t('signins.refused_note', { name: <a class="link" href={href('/harnesses?sign-in=' + x.id)}>{x.name}</a>, machine })}</span>
    <button type="button" class="btn sm" onClick={() => act.openDialog({ type: 'sign-in-machine', signIn: x.id, machine: runnerId })}>{t('signins.sign_in_on', { machine })}</button>
  </div>;
}

// ---- the first run ---------------------------------------------------------------------------------------
/** True when a sign-in of the harness works on some machine. */
export function workingAnywhere(s: State, rows: readonly SignIn[], harness: string): boolean {
  return s.machines.some((m) => workingOn(rows, harness, m.id) > 0);
}

/** Opens the Harnesses page at a sign-in. */
export const openSignIn = (id: string): void => go('/harnesses?sign-in=' + id);

// ---- a machine's details ---------------------------------------------------------------------------------
/** How many sign-ins of a harness work on a machine, beside the harness on the machine's details. */
export function MachineSignInCount({ harness, machine }: { harness: string; machine: Machine }) {
  const [scope] = useState(captureSession);
  const { rows, ready } = useSignIns(scope);
  if (!ready || !SIGN_IN_HARNESSES.includes(harness) || harnessMissing(machine, harness, describedHarness(machine, harness))) return null;
  return <span class="muted" data-sign-ins={harness}>· {t('signins.machine_count', { count: workingOn(rows, harness, machine.id) })}</span>;
}
