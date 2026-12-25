// The sign-in of a harness where a start needs it: at the choice of the harness, on an import that stopped, and in the
// places that list what needs the owner. The facts come from server/sign-in-standing.ts.
import { useState } from 'preact/hooks';
import * as act from './actions';
import { HARNESSES } from './data';
import { cx, go, Icon } from './lib';
import { checkFailureText, hasHarness } from './signins';
import { checkedAt, machineEntry, registryIssue, SIGN_IN_HARNESSES, SignInMachineState, useSignIns, type SignIn } from './server/signins';
import { checkStanding, readStanding, type Standing, type StandingKind } from './server/sign-in-standing';
import { captureSession, type SessionScope } from './server/sync';
import { t } from './texts';
import type { DialogState, State } from './types';

const machineName = (s: State, id: string): string => s.machines.find((m) => m.id === id)?.name ?? id;
const harnessName = (id: string): string => HARNESSES[id]?.name ?? id;

const TEXT: Record<Exclude<StandingKind, 'machine_only'>, string> = {
  works: 'signins.standing.works', refused: 'signins.standing.refused', signed_out: 'signins.standing.signed_out', never: 'signins.standing.never',
  unchecked: 'signins.standing.unchecked', errored: 'signins.standing.errored', preparing: 'signins.standing.preparing',
  checking: 'signins.standing.checking', silent: 'signins.standing.silent', offline: 'signins.standing.offline',
};
const WORD: Record<StandingKind, string> = {
  works: 'signins.state.works', refused: 'signins.standing_word.refused', signed_out: 'signins.standing_word.signed_out', never: 'signins.standing_word.never',
  machine_only: 'signins.standing_word.machine_only', unchecked: 'signins.standing_word.unchecked', errored: 'signins.standing_word.errored',
  preparing: 'signins.standing_word.preparing', checking: 'signins.standing_word.checking', silent: 'signins.standing_word.silent', offline: 'signins.standing_word.silent',
};
/** The state of a sign-in in a few words, for a list of harnesses. */
export const standingWord = (kind: StandingKind): string => t(WORD[kind] as 'signins.state.works');

/** What is known about the sign-in, as one or two statements that name the harness and the machine. */
export function standingText(s: State, { kind, harness, runnerId, signIn }: Standing): string {
  if (kind === 'machine_only') return t('signins.standing.machine_only', { harness: harnessName(harness), machine: machineName(s, runnerId) });
  const text = t(TEXT[kind] as 'signins.standing.works', { harness: harnessName(harness), machine: machineName(s, runnerId), name: signIn?.name ?? '' });
  const why = kind === 'errored' && signIn ? checkFailureText(machineEntry(signIn, runnerId)?.checkFailure) : '';
  return why ? text + ' ' + why : text;
}

/** The kinds that a new sign-in ends, and the kinds that another check can end. */
const NEEDS_SIGN_IN: readonly StandingKind[] = ['refused', 'signed_out', 'never', 'machine_only'];
const NEEDS_CHECK: readonly StandingKind[] = ['errored', 'silent', 'unchecked'];

/** Sign in, or check again, for what is known about a sign-in. `returnTo` is the dialog that opens again afterwards. */
export function StandingActions({ s, scope, standing, primary, returnTo }: {
  s: State; scope: SessionScope; standing: Standing; primary?: boolean; returnTo?: (() => DialogState) | undefined;
}) {
  const { kind, harness, runnerId, signIn } = standing;
  const online = s.machines.find((m) => m.id === runnerId)?.status === 'online';
  const machine = machineName(s, runnerId);
  const signInHere = () => act.openDialog({
    ...(signIn ? { type: 'sign-in-machine', signIn: signIn.id, machine: runnerId } : { type: 'sign-in-add', harness, machine: runnerId }),
    ...(returnTo && { returnTo: returnTo() }),
  });
  // A token without an account can work again after a refusal, so it also offers a check.
  const check = signIn && (NEEDS_CHECK.includes(kind) || kind === 'refused' && !signIn.registryId);
  return <>
    {check && <button type="button" class="btn sm" disabled={!online} onClick={() => checkStanding(scope, signIn, runnerId)}>{t('service.harness_sign_in.check_again')}</button>}
    {NEEDS_SIGN_IN.includes(kind) && <button type="button" class={cx('btn sm', primary && 'primary')} disabled={!online} onClick={signInHere}>{t('signins.sign_in_on', { machine })}</button>}
  </>;
}

const TONE: Partial<Record<StandingKind, string>> = { refused: 'error', works: '', checking: '', preparing: '' };

/** The state of the sign-in at the choice of a harness. It shows nothing for a sign-in that works. */
export function StandingNotice({ s, scope, standing, returnTo }: {
  s: State; scope: SessionScope | null; standing: Standing | undefined; returnTo?: () => DialogState;
}) {
  if (!scope || !standing || standing.kind === 'works') return null;
  const tone = TONE[standing.kind] ?? 'warn';
  const waiting = standing.kind === 'checking' || standing.kind === 'preparing';
  return <div class={cx('callout sign-in-notice', tone)} role="status" data-standing={standing.kind}>
    <Icon name={waiting ? 'loader-circle' : 'key-round'} size={15} class={waiting ? 'auth-spin' : undefined} />
    <span class="grow">{standingText(s, standing)}</span>
    <span class="sign-in-notice-actions"><StandingActions s={s} scope={scope} standing={standing} returnTo={returnTo} /></span>
  </div>;
}

/** A harness that has a sign-in in Studio and is on the machine, and that is not offered because of its sign-in there. */
export function harnessesInNeed(scope: SessionScope | null, s: State, rows: readonly SignIn[], runnerId: string, offered: readonly string[]): Standing[] {
  const machine = s.machines.find((m) => m.id === runnerId);
  if (!scope || !machine) return [];
  return SIGN_IN_HARNESSES.filter((id) => !offered.includes(id) && rows.some((x) => x.enabled && x.harness === id) && hasHarness(machine, id))
    .map((id) => readStanding(scope, s, rows, id, runnerId)).filter(({ kind }) => kind !== 'works');
}
export function useHarnessesInNeed(scope: SessionScope | null, s: State, runnerId: string, offered: readonly string[]): Standing[] {
  const { rows } = useSignIns(scope);
  return harnessesInNeed(scope, s, rows, runnerId, offered);
}

// ---- the bell and Home -------------------------------------------------------------------------------
export interface RefusedSignIn { id: string; label: string; hint: string; harness: string; harnessName: string; account: string; at: number; onSelect: () => void }

/** One entry for each sign-in that is turned on and that the provider refused, with the machines where it did. */
export function useRefusedSignIns(s: State): RefusedSignIn[] {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  return rows.filter((x) => x.enabled).flatMap((x) => {
    const refused = s.machines.map((m) => ({ m, entry: machineEntry(x, m.id) }))
      .filter(({ m, entry }) => x.registryId ? registryIssue(x, m.id) === 'auth' : entry?.state === SignInMachineState.REFUSED);
    if (!refused.length) return [];
    const machines = refused.map(({ m }) => m.name).join(', ');
    return [{
      id: 'sign-in:' + x.id, harness: x.harness, harnessName: harnessName(x.harness), account: x.name,
      label: t('signins.bell.refused', { harness: harnessName(x.harness), machines }),
      hint: t('signins.bell.account', { name: x.name }),
      at: Math.min(...refused.map(({ entry }) => checkedAt(entry))),
      onSelect: () => go('/harnesses?sign-in=' + x.id + '&machine=' + refused[0]!.m.id),
    }];
  }).sort((a, b) => a.at - b.at);
}
