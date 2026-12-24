// Check U3 of the account usage design (docs/specs/2026-12-01-account-usage-design.md, "How part 4 is proven done"),
// in the browser against the real Go server (issue 1887): the bell warns once for an account above 90 percent, opens
// the account's row, and clears after a fresh reading below the threshold.
//
// The stack is the one of deploy/test/realserver. A copy of the stand-in plays the companion of Claude Code, through
// which the real runner reads the account's limits, and each reading is injected by a rescan of the machine. The
// paired check testAccountUsageReadings in src/server/integration/link/ proves the account watch that the bell reads.
import { expect, test } from '@playwright/test';
import { exact, readings, signIn } from './support';

const hours = (n: number) => new Date(Date.now() + n * 3_600_000);
const account = 'Personal';

test('U3: the bell warns once for an account of a real server above its limit, and clears after a lower reading', async ({ page, request }) => {
  await signIn(page);
  const bell = page.locator('.topbar .bell');
  const warning = page.getByRole('menuitem', { name: /Claude Code .*is close to its limit/ });

  // A reading below the threshold warns of nothing.
  await readings(request, { five_hour: { utilization: 42, resetsAt: hours(3) }, seven_day: { utilization: 40, resetsAt: hours(100) } });
  await page.goto('/#/usage');
  const accounts = page.getByRole('region', { name: 'Accounts', ...exact });
  const row = accounts.getByRole('row').filter({ has: page.getByRole('cell', { name: account, ...exact }) });
  await expect(row).toHaveAttribute('id', /^usg-acc-sign-in\/.+$/);
  const rowId = (await row.getAttribute('id'))!.slice('usg-acc-'.length);
  await expect(row).toContainText('58% left');
  await expect(bell).toHaveAccessibleName('No open requests');
  await bell.click();
  await expect(warning).toHaveCount(0);
  await page.keyboard.press('Escape');

  // A reading above 90 percent makes one bell entry for the affected window.
  await readings(request, { five_hour: { utilization: 92, resetsAt: hours(2) }, seven_day: { utilization: 40, resetsAt: hours(100) } });
  await expect(row).toContainText('8% left');
  await expect(bell).toHaveAccessibleName('1 · 1 account near its limit, No open requests');
  await bell.click();
  await expect(warning).toHaveCount(1);
  await expect(warning).toContainText('5 hours · 92 percent used');
  await page.keyboard.press('Escape');

  // A second report of the same window, which arrives with a change of the other window, adds no entry.
  await readings(request, { five_hour: { utilization: 92, resetsAt: hours(2) }, seven_day: { utilization: 45, resetsAt: hours(100) } });
  await expect(row).toContainText('55% left');
  await bell.click();
  await expect(warning).toHaveCount(1);
  await page.keyboard.press('Escape');

  // The entry opens the account's row.
  await page.goto('/#/home');
  await bell.click();
  await warning.click();
  await expect(page).toHaveURL(`/#/usage?account=${encodeURIComponent(rowId)}`);
  await expect(row).toHaveClass(/usg-here/);
  await expect(row).toContainText(account);
  await expect(row).toContainText('5 hours');

  // A fresh reading below the threshold clears the entry.
  await readings(request, { five_hour: { utilization: 30, resetsAt: hours(4) }, seven_day: { utilization: 45, resetsAt: hours(100) } });
  await expect(row).toContainText('70% left');
  await expect(bell).toHaveAccessibleName('No open requests');
  await bell.click();
  await expect(warning).toHaveCount(0);
});
