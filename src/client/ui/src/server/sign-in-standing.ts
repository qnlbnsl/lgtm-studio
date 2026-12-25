// What Studio knows about the sign-in that a start would use on one machine, before the start.
//
// The server decides about a start with the same facts (`Refusal` in the Sign-ins part). The page reads them first, so
// that the owner sees them at the choice of the harness. A sign-in that another machine refused after this machine last
// checked it is in doubt: the page asks this machine once and holds the start while the answer is on its way.
import { useEffect, useState } from 'preact/hooks';
import { timestampMs } from '@bufbuild/protobuf/wkt';
import type { State } from '../types';
import { currentChoices } from './agent-records';
import { choiceSignedIn, machineOnlySignIn } from './harness-signin';
import {
  SIGN_IN_HARNESSES, SignInMachineState, checkSignIn, checkedAt, machineEntry, ofHarness, preferredOn, registryIssue, signInsOffered, stateOn, usableOn,
  type SignIn, useSignIns,
} from './signins';
import type { SessionScope } from './sync';

/**
 * `refused` is a refusal by the provider, and `signed_out` a sign-out by the owner. `never` has no session on the machine,
 * and `machine_only` has one that Studio cannot use. `errored` is a check that errored at another step.
 * `silent` and `offline` are a check without an answer, which says nothing about the sign-in.
 */
export type StandingKind = 'works' | 'refused' | 'signed_out' | 'never' | 'machine_only' | 'unchecked' | 'errored' | 'preparing' | 'checking' | 'silent' | 'offline';
export interface Standing {
  kind: StandingKind;
  harness: string;
  runnerId: string;
  /** The sign-in that the start would use, or the one that keeps it from starting. */
  signIn?: SignIn;
  /** True while a start with it cannot work, or while the answer about it is on its way. */
  held: boolean;
}

const HELD: readonly StandingKind[] = ['refused', 'signed_out', 'never', 'machine_only', 'errored', 'preparing', 'checking'];

/** The time that a machine has to answer a check before the start is no longer held for it. */
const ANSWER_MS = 30_000;
interface Check { before: number; from: SignInMachineState; changed: number; ends: number }
const checksBySession = new WeakMap<SessionScope, Map<string, Check>>();
const listeners = new Set<() => void>();
const emit = () => { for (const listener of listeners) listener(); };
const changedAt = (signIn: SignIn): number => (signIn.secretChangedAt ? timestampMs(signIn.secretChangedAt) : 0);
const checkKey = (signIn: SignIn, runnerId: string) => signIn.id + '\0' + runnerId;

/** The check of a sign-in on a machine that has no answer yet. */
function openCheck(scope: SessionScope | null, signIn: SignIn, runnerId: string): Check | undefined {
  const check = scope && checksBySession.get(scope)?.get(checkKey(signIn, runnerId));
  if (!check) return;
  const entry = machineEntry(signIn, runnerId);
  return checkedAt(entry) === check.before && stateOn(signIn, runnerId) === check.from && changedAt(signIn) === check.changed ? check : undefined;
}

/** Asks one machine to check a sign-in. A machine that is asked already is not asked again. */
export function checkStanding(scope: SessionScope, signIn: SignIn, runnerId: string): void {
  const key = checkKey(signIn, runnerId);
  const checks = checksBySession.get(scope) ?? new Map<string, Check>();
  checksBySession.set(scope, checks);
  if ((openCheck(scope, signIn, runnerId)?.ends ?? 0) > Date.now()) return;
  const check: Check = { before: checkedAt(machineEntry(signIn, runnerId)), from: stateOn(signIn, runnerId), changed: changedAt(signIn), ends: Date.now() + ANSWER_MS };
  checks.set(key, check);
  emit();
  setTimeout(emit, ANSWER_MS + 20);
  checkSignIn(scope, signIn.id, runnerId).catch(() => {
    // The machine did not take the check, so no answer comes.
    if (checks.get(key) === check) check.ends = 0;
    emit();
  });
}

function kindOf(signIn: SignIn, runnerId: string): StandingKind {
  switch (registryIssue(signIn, runnerId)) {
    case 'auth': return 'refused';
    case 'check': return 'errored';
    case 'preparing': return 'preparing';
    case 'profile': return 'unchecked';
  }
  switch (stateOn(signIn, runnerId)) {
    case SignInMachineState.WORKS: return 'works';
    case SignInMachineState.REFUSED: return 'refused';
    case SignInMachineState.SIGNED_OUT: return 'signed_out';
    case SignInMachineState.NO_SESSION: return 'never';
    default: return 'unchecked';
  }
}
const RANK: readonly StandingKind[] = ['refused', 'errored', 'unchecked', 'preparing', 'signed_out', 'never'];

/** True when the sign-in needs an answer from this machine before a start: it is in doubt, or an account was never checked here. */
function doubtful(signIn: SignIn, runnerId: string, kind: StandingKind): boolean {
  return kind === 'works' ? !!machineEntry(signIn, runnerId)?.refusedElsewhere : kind === 'unchecked' && !!signIn.registryId;
}

/**
 * What is known about a harness on a machine. `picked` names one of its sign-ins; without it, the sign-in is the one that
 * the server would choose, and otherwise the one that says most about why none can start.
 */
export function readStanding(scope: SessionScope | null, s: State, rows: readonly SignIn[], harness: string, runnerId: string, picked?: string): Standing {
  const online = s.machines.find((m) => m.id === runnerId)?.status === 'online';
  const own = ofHarness(rows, harness).filter((x) => x.enabled && (!picked || x.id === picked));
  const choice = scope ? currentChoices(scope)?.find((c) => c.runnerId === runnerId && c.harness === harness) : undefined;
  const finish = (kind: StandingKind, signIn?: SignIn): Standing => ({ kind, harness, runnerId, ...(signIn && { signIn }), held: HELD.includes(kind) });
  // Without a session of Studio on the machine, a start uses the machine's own login.
  if (own.every((x) => kindOf(x, runnerId) === 'never')) {
    if (choiceSignedIn(choice) || choice?.result.case !== 'description' && !own.length) return finish('works');
    if (machineOnlySignIn(choice)) return finish('machine_only', own[0]);
    return finish(own.length ? 'never' : 'signed_out', own[0]);
  }
  const usable = own.filter((x) => usableOn(x, runnerId) && kindOf(x, runnerId) !== 'refused');
  const signIn = preferredOn(usable, harness, runnerId)
    ?? [...own].sort((a, b) => RANK.indexOf(kindOf(a, runnerId)) - RANK.indexOf(kindOf(b, runnerId)))[0]!;
  const kind = kindOf(signIn, runnerId);
  const check = openCheck(scope, signIn, runnerId);
  if (check && check.ends > Date.now()) return finish('checking', signIn);
  if (doubtful(signIn, runnerId, kind)) {
    if (!online) return finish('offline', signIn);
    // The check of the first look begins in an effect. The start is held from the first moment.
    return finish(check ? 'silent' : 'checking', signIn);
  }
  return finish(kind, signIn);
}

/** Follows what is known about a harness on a machine, and asks the machine when the sign-in is in doubt. */
export function useStanding(scope: SessionScope | null, s: State, harness: string | undefined, runnerId: string, picked?: string): Standing | undefined {
  const { rows, ready } = useSignIns(harness ? scope : null);
  const [, redraw] = useState(0);
  useEffect(() => {
    const listener = () => redraw((n) => n + 1);
    listeners.add(listener);
    return () => { listeners.delete(listener); };
  }, []);
  const standing = scope && harness && runnerId && ready && signInsOffered() && SIGN_IN_HARNESSES.includes(harness)
    ? readStanding(scope, s, rows, harness, runnerId, rows.some((x) => x.id === picked && x.harness === harness) ? picked : undefined) : undefined;
  const { signIn, kind } = standing ?? {};
  const ask = kind === 'checking' && !!scope && !!signIn && !openCheck(scope, signIn, runnerId);
  useEffect(() => { if (ask) checkStanding(scope!, signIn!, runnerId); }, [ask, scope, signIn?.id, runnerId]);
  return standing;
}
