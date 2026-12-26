// The sign-in of a harness where a start needs it: at the choice of the harness, on an import that stopped, and in the
// places that list what needs the owner. The facts come from server/sign-in-standing.ts.
import { useState } from 'preact/hooks';
import * as act from './actions';
import { HARNESSES } from './data';
import { cx, go, Icon } from './lib';
import { checkFailureText, hasHarness } from './signins';
import { checkedAt, machineEntry, registryIssue, SIGN_IN_HARNESSES, SignInMachineState, updateSignIn, useSignIns, type SignIn } from './server/signins';
import { checkStanding, isRefusal, readStanding, type Standing, type StandingKind } from './server/sign-in-standing';
import { captureSession, reason, type SessionScope } from './server/sync';
import { t } from './texts';
import type { DialogState, State } from './types';

const machineName = (s: State, id: string): string => s.machines.find((m) => m.id === id)?.name ?? id;
const harnessName = (id: string): string => HARNESSES[id]?.name ?? id;

const TEXT: Record<Exclude<StandingKind, 'machine_only'>, string> = {
  works: 'signins.standing.works', refused: 'signins.standing.refused', signed_out: 'signins.standing.signed_out', never: 'signins.standing.never',
  off: 'signins.standing.off', errored: 'signins.standing.errored', checking: 'signins.standing.checking', unknown: 'signins.standing.unknown',
};
const WORD: Record<StandingKind, string> = {
  works: 'signins.state.works', refused: 'signins.standing_word.refused', signed_out: 'signins.standing_word.signed_out', never: 'signins.standing_word.never',
  off: 'service.sub_state.turned_off', machine_only: 'signins.standing_word.machine_only', errored: 'signins.standing_word.errored', checking: 'signins.standing_word.checking',
  unknown: 'signins.standing_word.unknown',
};
/** The state of a sign-in in a few words, for a list of harnesses. */
export const standingWord = (kind: StandingKind): string => t(WORD[kind] as 'signins.state.works');

/** What is known about the sign-in, as one or two statements that name the harness. */
export function standingText(s: State, { kind, harness, runnerId, signIn, multiple }: Standing): string {
  if (kind === 'machine_only') return t('signins.standing.machine_only', { harness: harnessName(harness), machine: machineName(s, runnerId) });
  const named = { harness: harnessName(harness), name: signIn?.name ?? '', account: multiple && signIn ? ' ' + signIn.name : '' };
  // A check that errored is a fault of the machine. Every other state belongs to the account.
  const text = kind === 'errored' ? t('signins.standing.errored', { ...named, machine: machineName(s, runnerId) }) : t(TEXT[kind] as 'signins.standing.works', named);
  const why = kind === 'errored' && signIn ? checkFailureText(machineEntry(signIn, runnerId)?.checkFailure) : '';
  return why ? text + '. ' + why : text;
}

/** Sign in, turn on, or check again, for what is known about a sign-in. `returnTo` is the dialog that opens again afterwards. */
export function StandingActions({ s, scope, standing, primary, returnTo }: {
  s: State; scope: SessionScope; standing: Standing; primary?: boolean; returnTo?: (() => DialogState) | undefined;
}) {
  const { kind, harness, runnerId, signIn } = standing;
  const online = s.machines.find((m) => m.id === runnerId)?.status === 'online';
  const signInHere = () => act.openDialog({
    ...(signIn ? { type: 'sign-in-machine', signIn: signIn.id, machine: runnerId } : { type: 'sign-in-add', harness, machine: runnerId }),
    ...(returnTo && { returnTo: returnTo() }),
  });
  // A token without an account can work again after a refusal, so it also offers a check.
  const check = signIn && (kind === 'errored' || kind === 'unknown' || kind === 'refused' && !signIn.registryId);
  return <>
    {check && <button type="button" class="btn sm" disabled={!online} onClick={() => checkStanding(scope, signIn, runnerId)}>{t('service.harness_sign_in.check_again')}</button>}
    {kind === 'off' && signIn ? <button type="button" class={cx('btn sm', primary && 'primary')} onClick={() => {
      updateSignIn(scope, signIn.id, { enabled: true }).catch((e) => { if (scope.isCurrent()) act.toast(reason(e), 'error'); });
    }}>{t('service.sub_row.turn_on')}</button>
      : isRefusal(kind) && <button type="button" class={cx('btn sm', primary && 'primary')} disabled={!online} onClick={signInHere}>{t('service.sub_row.sign_in')}</button>}
  </>;
}

const TONE: Partial<Record<StandingKind, string>> = { refused: 'error', works: '', checking: '' };

/** The state of the sign-in at the choice of a harness. It shows nothing for a sign-in that works. */
export function StandingNotice({ s, scope, standing, returnTo }: {
  s: State; scope: SessionScope | null; standing: Standing | undefined; returnTo?: () => DialogState;
}) {
  if (!scope || !standing || standing.kind === 'works') return null;
  const tone = TONE[standing.kind] ?? 'warn';
  const waiting = standing.kind === 'checking';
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
    .flatMap((id) => readStanding(scope, s, rows, id, runnerId) ?? []).filter(({ kind }) => kind !== 'works');
}
export function useHarnessesInNeed(scope: SessionScope | null, s: State, runnerId: string, offered: readonly string[]): Standing[] {
  const { rows } = useSignIns(scope);
  return harnessesInNeed(scope, s, rows, runnerId, offered);
}

// ---- the bell and Home -------------------------------------------------------------------------------
export interface RefusedSignIn { id: string; label: string; hint: string; harness: string; harnessName: string; account: string; at: number; onSelect: () => void }

/** One entry for each sign-in that is turned on and that the provider refused on a machine that has its harness. */
export function useRefusedSignIns(s: State): RefusedSignIn[] {
  const [scope] = useState(captureSession);
  const { rows } = useSignIns(scope);
  return rows.filter((x) => x.enabled).flatMap((x) => {
    const refused = s.machines.filter((m) => hasHarness(m, x.harness)).map((m) => ({ m, entry: machineEntry(x, m.id) }))
      .filter(({ m, entry }) => x.registryId ? registryIssue(x, m.id) === 'auth' : entry?.state === SignInMachineState.REFUSED);
    if (!refused.length) return [];
    return [{
      id: 'sign-in:' + x.id, harness: x.harness, harnessName: harnessName(x.harness), account: x.name,
      label: t('signins.bell.refused', { harness: harnessName(x.harness) }),
      hint: t('signins.bell.account', { name: x.name }),
      at: Math.min(...refused.map(({ entry }) => checkedAt(entry))),
      onSelect: () => go('/harnesses?sign-in=' + x.id + '&machine=' + refused[0]!.m.id),
    }];
  }).sort((a, b) => a.at - b.at);
}
