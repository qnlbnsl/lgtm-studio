import { fileURLToPath } from 'node:url';
import { AccountLimitSignal } from '@lgtm/api/usage';
import { expect, test } from '@playwright/test';
import type { AccountRestriction, AccountView, LimitView } from '../src/server/usage';
import { serveAgentProbe } from './support/agent-server';
import type {} from './support/account-usage-clear.probe';

test('only current limits that block ordinary selection offer a clear', async ({ page }) => {
  const now = Date.parse('2026-12-02T09:00:00Z');
  const row: AccountView = {
    id: 'host/claude', accountId: 'a'.repeat(64), clientId: 'host', harness: 'claude', signedIn: true,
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
  const site = await serveAgentProbe(fileURLToPath(new URL('./support/account-usage-clear.probe.ts', import.meta.url)));
  try {
    await page.goto(site.origin);
    const results = await page.evaluate(({ accounts, now }) =>
      accounts.map((account) => window.accountRestriction(account, now)), { accounts: cases.map(([row]) => row), now });
    expect(results).toEqual(cases.map(([, expected]) => expected));
  } finally {
    await site.stop();
  }
});
