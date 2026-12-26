// What Studio knows about the sign-in that a start would use on one machine, before the start.
//
// The server decides about a start with the same facts (`StartStanding` in the Sign-ins part), and the page shows them at
// the choice of the harness. Both follow one rule: only a refusal that is known for the sign-in that would be used holds a
// start. A sign-in without an answer from this machine is checked there, and all checks together hold the start for at most
// 30 seconds, also when another harness takes over in the meantime. The server accepts a start after that, and the lead waits for the answer.
import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import { HarnessDescriptionFailure } from '@lgtm/api/agents';
import type { State } from '../types';
import { currentChoices } from './agent-records';
import { choiceSignedIn, machineOnlySignIn } from './harness-signin';
import {
  SIGN_IN_HARNESSES, SignInMachineState, checkSignIn, checkedAt, machineEntry, ofHarness, preferredOn, registryIssue, signInsOffered, stateOn, usableOn,
  type SignIn, useSignIns,
} from './signins';
import type { SessionScope } from './sync';

/**
 * `refused` is a refusal by the provider, and `signed_out` a sign-out by the owner. `off` is a picked sign-in that is
 * turned off. `never` has no session on the machine, and `machine_only` has one that Studio cannot use. `errored` is a check that errored at another step. `checking` waits for
 * an answer of the machine, and `unknown` has none.
 */
export type StandingKind = 'works' | 'refused' | 'signed_out' | 'off' | 'never' | 'machine_only' | 'errored' | 'checking' | 'unknown';
export interface Standing {
  kind: StandingKind;
  harness: string;
  runnerId: string;
  /** The sign-in that the start would use, or the one that keeps it from starting. */
  signIn?: SignIn;
  /** Count all accounts of this harness, even when the owner picked one. */
  multiple: boolean;
  /** True when the server would start with this sign-in now, also while an answer about it is on its way. */
  usable: boolean;
  /** True while a start with it cannot work, and for a short time while the answer about it is on its way. */
  held: boolean;
}

/** The refusals that are known. */
const REFUSALS: readonly StandingKind[] = ['refused', 'signed_out', 'off', 'never', 'machine_only'];
export const isRefusal = (kind: StandingKind | undefined): boolean => !!kind && REFUSALS.includes(kind);

// Measure elapsed time on the monotonic clock so a wall clock correction cannot prolong either wait.
const HOLD_MS = 30_000;
// CheckSignIn returns no command id. Only profile preparation has a pending flag on the watch.
// Bound an unanswered check by describeLifetime in the server's signins package.
const CHECK_MS = 5 * 60_000;
interface Check { mark: string; ends: number }
/** `holds` ends the wait for one sign-in, and `limits` the wait of one place that starts agents, over all its sign-ins. */
interface Session { holds: Map<string, number>; limits: Map<string, number>; checks: Map<string, Check> }
const sessions = new WeakMap<SessionScope, Session>();
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };
const sessionOf = (scope: SessionScope): Session => {
  const session = sessions.get(scope) ?? { holds: new Map<string, number>(), limits: new Map<string, number>(), checks: new Map<string, Check>() };
  sessions.set(scope, session);
  return session;
};
const keyOf = (signIn: SignIn, runnerId: string) => signIn.id + '\0' + runnerId;
/** Identifies the last reported state of the account on this machine. */
function markOf(signIn: SignIn, runnerId: string): string {
  const entry = machineEntry(signIn, runnerId);
  return [checkedAt(entry), entry?.state, entry?.checkFailure, entry?.profilePending, entry?.description?.signedIn,
    entry?.refusedElsewhere, signIn.secretChangedAt ? timestampMs(signIn.secretChangedAt) : 0].join(' ');
}

/** Renewal clears the old result before the machine sends its answer. Keep the original deadline. */
function observeCheck(session: Session, signIn: SignIn, runnerId: string): Check | undefined {
  // Turning off an account invalidates its checks on every machine.
  if (!signIn.enabled) {
    for (const key of session.checks.keys()) {
      if (!key.startsWith(signIn.id + '\0')) continue;
      session.checks.delete(key);
      session.holds.set(key, 0);
    }
    return;
  }
  const key = keyOf(signIn, runnerId);
  const check = session.checks.get(key);
  if (!check) return;
  const mark = markOf(signIn, runnerId);
  if (check.mark === mark || stateOn(signIn, runnerId) === SignInMachineState.NOT_CHECKED) {
    check.mark = mark;
    return check;
  }
  session.checks.delete(key);
}

/** Asks one machine to check a sign-in. A machine that is asked already is not asked again. */
export function checkStanding(scope: SessionScope, signIn: SignIn, runnerId: string): void {
  const session = sessionOf(scope);
  const { holds, checks } = session;
  const key = keyOf(signIn, runnerId);
  const open = observeCheck(session, signIn, runnerId);
  const now = performance.now();
  if (!signIn.enabled || open && open.ends > now) return;
  const mark = markOf(signIn, runnerId);
  const check: Check = { mark, ends: now + CHECK_MS };
  checks.set(key, check);
  if (!holds.has(key)) {
    holds.set(key, now + HOLD_MS);
    setTimeout(emit, HOLD_MS + 20);
  }
  emit();
  setTimeout(emit, CHECK_MS + 1000);
  // The server already started the profile check. Its deadline still applies if the watch goes quiet.
  if (!open && registryIssue(signIn, runnerId) === 'preparing') return;
  checkSignIn(scope, signIn.id, runnerId).catch(() => {
    // The machine did not take the check, so no answer comes.
    if (checks.get(key) === check) { checks.delete(key); holds.set(key, 0); }
    emit();
  });
}

/** What the last answer of the machine says. `unknown` is an answer that the machine still owes. */
function answered(signIn: SignIn, runnerId: string): StandingKind {
  switch (registryIssue(signIn, runnerId)) {
    case 'auth': return 'refused';
    case 'check': return 'errored';
    case 'preparing': case 'profile': return 'unknown';
  }
  switch (stateOn(signIn, runnerId)) {
    case SignInMachineState.WORKS: return machineEntry(signIn, runnerId)?.refusedElsewhere ? 'unknown' : 'works';
    case SignInMachineState.REFUSED: return 'refused';
    case SignInMachineState.SIGNED_OUT: return 'signed_out';
    case SignInMachineState.NO_SESSION: return 'never';
    default: return 'unknown';
  }
}

/** A sign-in without an answer from this machine, or that another machine refused since. A token without an account is tried as it is. */
const owesAnswer = (signIn: SignIn, runnerId: string): boolean => answered(signIn, runnerId) === 'unknown' &&
  (!!signIn.registryId || stateOn(signIn, runnerId) === SignInMachineState.WORKS);

function accountStanding(scope: SessionScope | null, signIn: SignIn, runnerId: string, online: boolean, asks: boolean, limit = Infinity): Pick<Standing, 'kind' | 'held'> {
  const kind = answered(signIn, runnerId);
  const refusal = isRefusal(kind);
  const key = keyOf(signIn, runnerId);
  const session = scope ? sessionOf(scope) : undefined;
  if (session && (refusal || kind === 'works')) session.holds.delete(key);
  if (!online) {
    if (session?.checks.delete(key)) session.holds.set(key, 0);
    return { kind, held: refusal };
  }
  const now = performance.now();
  const check = session?.checks.get(key);
  const hold = session?.holds.get(key);
  // The check of the first look begins in an effect. The start is held from the first moment.
  const first = asks && hold === undefined && owesAnswer(signIn, runnerId);
  const checking = check ? check.ends > now : asks && registryIssue(signIn, runnerId) === 'preparing';
  if (first || checking) return { kind: 'checking', held: refusal || limit > now && (first || (hold ?? 0) > now) };
  return { kind, held: refusal };
}

/** The states of the accounts of a harness of which none can be used now, the one that lets a start wait first. */
const RANK: readonly StandingKind[] = ['works', 'checking', 'unknown', 'errored', 'refused', 'signed_out', 'never'];

/**
 * What is known about a harness on a machine. `picked` names one of its sign-ins. Without it, the sign-in is the one that
 * the server would choose, and one that can start is enough for the harness. Nothing is known, and nothing returned, of a
 * harness without a sign-in in Studio about which the machine says nothing. `asks` is true for a caller that asks the
 * machine for the answers that it owes, and `limit` is the time at which its wait ends.
 */
export function readStanding(scope: SessionScope | null, s: State, rows: readonly SignIn[], harness: string, runnerId: string, picked?: string, asks = false, limit?: number): Standing | undefined {
  const online = s.machines.find((m) => m.id === runnerId)?.status === 'online';
  const accounts = ofHarness(rows, harness);
  // The server discards answers for disabled accounts. Observe them before filtering for the start.
  if (scope) {
    const session = sessionOf(scope);
    for (const account of accounts) observeCheck(session, account, runnerId);
  }
  const own = accounts.filter((x) => picked ? x.id === picked : x.enabled);
  if (picked && !own.length) return undefined;
  const choice = scope ? currentChoices(scope)?.find((c) => c.runnerId === runnerId && c.harness === harness) : undefined;
  const of = (kind: StandingKind, signIn: SignIn | undefined, held = isRefusal(kind)): Standing =>
    ({ kind, harness, runnerId, held, multiple: accounts.length > 1, usable: kind === 'works', ...(signIn && { signIn }) });
  if (picked && !own[0]!.enabled) return of('off', own[0]);
  // Without a session of Studio on the machine, a start uses the machine's own login, unless the owner picked a sign-in.
  if (own.every((x) => answered(x, runnerId) === 'never')) {
    if (!picked && choiceSignedIn(choice)) return of('works', undefined);
    if (machineOnlySignIn(choice)) return of('machine_only', own[0]);
    if (own.length) return of('never', own[0]);
    const signedOut = choice?.result.case === 'description' || choice?.result.case === 'failure' && choice.result.value === HarnessDescriptionFailure.SIGNED_OUT;
    return signedOut ? of('signed_out', undefined) : undefined;
  }
  const usable = preferredOn(own.filter((x) => usableOn(x, runnerId) && !isRefusal(answered(x, runnerId))), harness, runnerId);
  if (usable) {
    const { kind, held } = accountStanding(scope, usable, runnerId, online, asks, limit);
    return { ...of(kind, usable, held), usable: true };
  }
  const best = own.map((x) => ({ signIn: x, ...accountStanding(scope, x, runnerId, online, asks, limit) }))
    .sort((a, b) => Number(isRefusal(a.kind)) - Number(isRefusal(b.kind)) || RANK.indexOf(a.kind) - RANK.indexOf(b.kind))[0]!;
  return of(best.kind, best.signIn, best.held);
}

/**
 * Follows what is known about a harness on a machine, and asks the machine for each answer that it still owes. `place` names
 * what is started. Its wait is one, whichever harness and sign-in it turns to.
 */
export function useStanding(scope: SessionScope | null, s: State, place: string, harness: string | undefined, runnerId: string, picked?: string): Standing | undefined {
  const { rows, seen } = useSignIns(harness ? scope : null);
  const [, redraw] = useState(0);
  useEffect(() => {
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    return () => { listeners.delete(listener); };
  }, []);
  const known = !!scope && !!harness && !!runnerId && seen && signInsOffered() && SIGN_IN_HARNESSES.includes(harness);
  const spot = place + '\0' + runnerId;
  const standing = known ? readStanding(scope, s, rows, harness, runnerId, picked, true, sessionOf(scope).limits.get(spot)) : undefined;
  const online = s.machines.find((m) => m.id === runnerId)?.status === 'online';
  const ask = !known || !online ? [] : ofHarness(rows, harness).filter(x => {
    if (!x.enabled || picked && x.id !== picked || !owesAnswer(x, runnerId)) return false;
    const { holds, checks } = sessionOf(scope);
    const key = keyOf(x, runnerId);
    return !holds.has(key) || registryIssue(x, runnerId) === 'preparing' && !checks.has(key);
  });
  useEffect(() => {
    for (const signIn of ask) checkStanding(scope!, signIn, runnerId);
  }, [ask.map(x => x.id + markOf(x, runnerId)).join(' '), scope, runnerId]);
  const phase = standing?.kind === 'works' ? 'works' : standing?.kind === 'checking' && standing.held ? 'waits' : '';
  useEffect(() => {
    if (!scope || !phase) return;
    const { limits } = sessionOf(scope);
    if (phase === 'works') limits.delete(spot);
    else if (!limits.has(spot)) {
      limits.set(spot, performance.now() + HOLD_MS);
      setTimeout(emit, HOLD_MS + 20);
    }
  }, [scope, spot, phase]);
  return standing;
}
