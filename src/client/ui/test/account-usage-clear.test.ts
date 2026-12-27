import { expect, test } from 'vitest';
import { AccountLimitSignal } from '@lgtm/api/usage';
import { accountRestriction, type AccountRestriction, type AccountView, type LimitView } from '../src/server/usage';

test('only current limits that block ordinary selection offer a clear', () => {
  const now = Date.parse('2026-12-02T09:00:00Z');
  const row: AccountView = {
    id: 'host/claude', accountId: 'a'.repeat(64), runnerId: 'host', harness: 'claude', signedIn: true,
    signInId: undefined, observationRevision: '1', observedAt: 0, ordinaryUsageAllowed: undefined, limits: [],
  };
  const window: LimitView = {
    key: 'five_hour', modelId: undefined, windowMinutes: 300, usedBasisPoints: undefined,
    observedAt: now, resetsAt: 0, signal: AccountLimitSignal.UNSPECIFIED,
  };
  const hoursAgo = now - 2 * 60 * 60 * 1000;
  const withWindow = (patch: Partial<LimitView>) => ({ ...row, limits: [{ ...window, ...patch }] });
  const cases: [AccountView, AccountRestriction | null][] = [
    [{ ...row, ordinaryUsageAllowed: false }, 'denied'],
    [{ ...row, signedIn: false, ordinaryUsageAllowed: false }, null],
    [withWindow({ signal: AccountLimitSignal.REJECTED, observedAt: hoursAgo }), 'rejected'],
    [withWindow({ signal: AccountLimitSignal.REJECTED, resetsAt: now }), null],
    [withWindow({ signal: AccountLimitSignal.WARNING }), null],
    [withWindow({ usedBasisPoints: 10_000 }), 'rejected'],
    [withWindow({ usedBasisPoints: 9000 }), 'near'],
    [withWindow({ usedBasisPoints: 9000, observedAt: hoursAgo }), null],
    [withWindow({ usedBasisPoints: 8999 }), null],
  ];
  for (const [account, expected] of cases) expect(accountRestriction(account, now)).toBe(expected);
});
