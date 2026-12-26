import { create } from '@bufbuild/protobuf';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { RegistryCheckFailure, SignInMachineState as Machine, SignInSchema } from '@lgtm/api/signins';
import { afterEach, expect, it, vi } from 'vitest';
import { emptyState } from '../src/data';
import { standingText } from '../src/sign-in-notice';
import { checkStanding, readStanding } from '../src/server/sign-in-standing';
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
  return { machine, check, entry: account.machines[0]!, rows, read, text: () => standingText(s, read()),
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

it('follows profile preparation without sending another check and expires a silent watch', () => {
  const { ask, entry, check, read } = fixture();
  Object.assign(entry, { state: Machine.WORKS, profilePending: true });
  ask();
  expect(check).not.toHaveBeenCalled();
  vi.advanceTimersByTime(90_000);
  expect(read()).toMatchObject({ kind: 'checking', held: false });
  vi.advanceTimersByTime(210_000);
  expect(read().kind).toBe('unknown');
  ask();
  expect(check).toHaveBeenCalledOnce();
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
