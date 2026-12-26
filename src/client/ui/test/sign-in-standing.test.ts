import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RegistryCheckFailure, SignInMachineState as Machine, SignInSchema } from '@lgtm/api/signins';
import { h, render } from 'preact';
import { act } from 'preact/test-utils';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { standingText } from '../src/sign-in-notice';
import { checkStanding, readStanding, useStanding } from '../src/server/sign-in-standing';
import * as signIns from '../src/server/signins';
import type { SessionScope } from '../src/server/sync';
import type { State } from '../src/types';

afterEach(() => { vi.restoreAllMocks(); vi.useRealTimers(); });

function fixture() {
  vi.useFakeTimers();
  const check = vi.spyOn(signIns, 'checkSignIn').mockResolvedValue(undefined);
  const scope = {} as SessionScope;
  const s = emptyState() as State;
  const machine = { id: 'runner', name: 'buildserver', status: 'online' } as State['machines'][number];
  s.machines.push(machine);
  const account = create(SignInSchema, { id: 'one', harness: 'codex', name: 'Work', registryId: 'codex-acp', enabled: true,
    machines: [{ runnerId: machine.id, state: Machine.NOT_CHECKED }] });
  const rows = [account];
  const read = () => readStanding(scope, s, rows, 'codex', machine.id, account.id, true)!;
  return { s, scope, machine, account, check, entry: account.machines[0]!, rows, read, text: () => standingText(s, read()),
    ask: () => checkStanding(scope, account, machine.id) };
}

it('ends the hold after 30 seconds, deduplicates a long check and expires it at five minutes', () => {
  const { ask, check, read } = fixture();
  ask();
  vi.advanceTimersByTime(29_999);
  expect(read()).toMatchObject({ kind: 'checking', held: true });
  vi.advanceTimersByTime(1);
  expect(read()).toMatchObject({ kind: 'checking', held: false });
  vi.advanceTimersByTime(269_999);
  ask();
  expect(check).toHaveBeenCalledOnce();
  expect(read().kind).toBe('checking');
  vi.advanceTimersByTime(1);
  expect(read()).toMatchObject({ kind: 'unknown', held: false });
  ask();
  expect(check).toHaveBeenCalledTimes(2);
  expect(read()).toMatchObject({ kind: 'checking', held: false });
});

it('keeps the original check and deadline through credential renewal until an answer arrives', () => {
  const { s, scope, account, entry, ask, read, check } = fixture();
  Object.assign(entry, { state: Machine.WORKS, checkedAt: timestampFromMs(1), refusedElsewhere: true, description: { signedIn: true } });
  ask();
  vi.advanceTimersByTime(125_000);
  account.secretChangedAt = timestampFromMs(2);
  Object.assign(entry, { state: Machine.NOT_CHECKED, checkedAt: undefined, description: undefined, refusedElsewhere: false });
  expect(read()).toMatchObject({ kind: 'checking', held: false });
  ask();
  expect(check).toHaveBeenCalledOnce();
  Object.assign(entry, { state: Machine.WORKS, checkedAt: timestampFromMs(3), description: { signedIn: true } });
  expect(read().kind).toBe('works');
  // A later renewal cannot revive the check that just finished.
  entry.state = Machine.NOT_CHECKED;
  expect(readStanding(scope, s, [account], 'codex', 'runner')?.kind).toBe('unknown');
});

it('does not restart the five minutes on a credential renewal', () => {
  const { account, ask, read } = fixture();
  ask();
  vi.advanceTimersByTime(299_000);
  account.secretChangedAt = timestampFromMs(2);
  expect(read().kind).toBe('checking');
  vi.advanceTimersByTime(1_000);
  expect(read().kind).toBe('unknown');
});

it.each([true, false])('ends the pending check when the account is turned off (picked: %s)', picked => {
  const { s, scope, account, rows, machine, ask, read, check } = fixture();
  ask();
  account.enabled = false;
  const off = readStanding(scope, s, rows, 'codex', picked ? machine.id : 'other', picked ? account.id : undefined);
  expect(off?.kind).toBe(picked ? 'off' : undefined);
  account.enabled = true;
  expect(read()).toMatchObject({ kind: 'unknown', held: false });
  ask();
  expect(check).toHaveBeenCalledTimes(2);
});

it.each([30_020, 301_000])('redraws a quiet page after a backward clock correction at %i milliseconds', elapsed => {
  const { s, scope, rows, machine } = fixture();
  vi.spyOn(signIns, 'signInsOffered').mockReturnValue(true);
  vi.spyOn(signIns, 'useSignIns').mockReturnValue({ rows, seen: true, ready: true });
  const root = document.createElement('div');
  function Notice() {
    const standing = useStanding(scope, s, 'import', 'codex', machine.id)!;
    return h('span', null, standing.kind, standing.held ? ' held' : ' released');
  }
  try {
    act(() => render(h(Notice, {}), root));
    expect(root.textContent).toBe('checking held');
    const now = Date.now;
    vi.spyOn(Date, 'now').mockImplementation(() => now() - 500);
    // Let each scheduled redraw see the time at which it fired, without a manual render.
    act(() => { vi.advanceTimersByTime(30_000); });
    act(() => { vi.advanceTimersByTime(20); });
    if (elapsed > 30_020) {
      act(() => { vi.advanceTimersByTime(269_980); });
      act(() => { vi.advanceTimersByTime(1_000); });
    }
    expect(root.textContent).toBe(elapsed === 30_020 ? 'checking released' : 'unknown released');
  } finally {
    act(() => render(null, root));
  }
});

it('follows profile preparation without sending another check and expires a silent watch', async () => {
  const { ask, entry, check, read } = fixture();
  Object.assign(entry, { state: Machine.WORKS, profilePending: true });
  ask();
  expect(check).not.toHaveBeenCalled();
  vi.advanceTimersByTime(90_000);
  expect(read()).toMatchObject({ kind: 'checking', held: false });
  vi.advanceTimersByTime(210_000);
  expect(read().kind).toBe('unknown');
  check.mockRejectedValueOnce(Error('Unavailable'));
  ask();
  expect(check).toHaveBeenCalledOnce();
  // The expired preparation of the old row is not followed again after a retry that failed.
  await Promise.resolve();
  expect(read()).toMatchObject({ kind: 'unknown', held: false });
});

it('ends a check on disconnect and on a rejected request', async () => {
  const { machine, ask, check, read } = fixture();
  ask();
  machine.status = 'offline';
  expect(read().kind).toBe('unknown');
  machine.status = 'online';
  expect(read()).toMatchObject({ kind: 'unknown', held: false });
  check.mockRejectedValueOnce(Error('Unavailable'));
  ask();
  await Promise.resolve();
  expect(read()).toMatchObject({ kind: 'unknown', held: false });
});

it('accepts an answer after two minutes and a successful retry of the same account', () => {
  const { ask, read, entry } = fixture();
  ask();
  vi.advanceTimersByTime(125_000);
  expect(read().kind).toBe('checking');
  Object.assign(entry, { checkedAt: timestampFromMs(1), state: Machine.REFUSED, checkFailure: RegistryCheckFailure.RUNTIME });
  expect(read().kind).toBe('errored');
  ask();
  expect(read().kind).toBe('checking');
  Object.assign(entry, { checkedAt: timestampFromMs(2), state: Machine.WORKS, description: { signedIn: true } });
  expect(read()).toMatchObject({ kind: 'works', held: false });
});

it.each([false, true])('names only accounts that need distinguishing (multiple accounts: %s)', multiple => {
  const { ask, entry, machine, rows, text } = fixture();
  rows.push(create(SignInSchema, { id: 'two', harness: multiple ? 'codex' : 'claude', name: 'Home' }));
  const who = multiple ? 'Codex sign-in Work' : 'Codex sign-in';
  machine.status = 'offline';
  expect(text()).toBe(who + ' on buildserver not checked yet');
  machine.status = 'online';
  ask();
  expect(text()).toBe('Checking ' + who + ' on buildserver…');
  Object.assign(entry, { state: Machine.REFUSED, checkFailure: RegistryCheckFailure.RUNTIME });
  expect(text()).toBe(who + ' check errored on buildserver. The runner could not prepare the harness runtime.');
  entry.checkFailure = RegistryCheckFailure.UNSPECIFIED;
  expect(text()).toBe(who + ' check errored on buildserver');
  entry.checkFailure = RegistryCheckFailure.AUTH_REQUIRED;
  expect(text()).toBe(who + ' refused on buildserver');
});
