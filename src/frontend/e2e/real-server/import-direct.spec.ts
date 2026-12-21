import { expect, test } from '@playwright/test';
import { exact, plan, record, signIn, text } from './support';

test('the repository opens an independent import project after skipping setup', async ({ page, request }) => {
  await signIn(page);
  await page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact }).click();
  await page.getByRole('button', { name: 'Skip for now', ...exact }).click();
  await expect(page.getByText('Basic setup saved', exact)).toBeVisible();
  await page.getByRole('button', { name: 'Merge basic setup into main', ...exact }).click();
  await expect(page.getByText('Import when you need it, or send a message below.', exact)).toBeVisible();
  const assignments = ['products', 'dependencies'];
  await plan(request, { turns: [[text('Discovery has begun.'), ...assignments.map(name => ({
    call: { tool: 'start_worker', result: name, arguments_file: name + '-arguments' },
  })), { call: { tool: 'ask_owner', result: 'product-choice', arguments: {
    question: 'The release workflow builds one of two applications.',
    import_choice: 'products', active_products: ['Website'],
    options: [{ label: 'Website', description: 'The release workflow builds the site.' },
      { label: 'Legacy app', description: 'The old release workflow was retired.' }],
  } } }]] });
  await page.getByRole('button', { name: 'Start import', ...exact }).click();
  await expect(page).toHaveURL(/end-result/);
  const draft = page.getByRole('complementary', { name: 'Import requirements' });
  await expect(draft).toContainText('The guide describes the repository');
  await expect(draft).toContainText('Approval starts work on the agreed deliverables.');
  await expect(draft).not.toContainText(/Refine these requirements|Review the requirements|start_worker|Begin Define/);
  await expect(page.getByText('Discovery has begun.', exact)).toBeVisible();
  await expect(page.locator('[data-waiting-dock]')).toHaveCount(0);
  // Future starts use the worker plan. Both assignments share the pinned checkout.
  await plan(request, { turns: [[text('I checked the tracked paths.')]] });
  const workers = new Set<string>();
  for (const name of assignments) {
    const args = { discovery_part: name, role: 'explorer', task: 'Subject: Inspect ' + name + '\nRead the tracked paths.', work_area: 'backend',
      complexity: 'medium', complexity_reason: 'Inspect multiple tracked files.', read_only_boundary: true,
      required_capabilities: ['read_only_scouting'], permission_level: 'read_only', in_lead_checkout: true };
    expect((await request.post('/.harness/arguments?name=' + name + '-arguments', { data: args })).status()).toBe(204);
    const call = await record(request, name) as { result?: { isError?: boolean; content: { text: string }[] } };
    expect(call.result?.isError, JSON.stringify(call)).toBeFalsy();
    const worker = JSON.parse(call.result!.content[0]!.text);
    expect(worker.worker_id).toBeTruthy();
    expect(worker.name).toMatch(/^Explorer [12]$/);
    workers.add(worker.worker_id);
  }
  expect(workers.size).toBe(2);
  const discovery = page.getByRole('region', { name: 'Repository discovery' });
  await expect(discovery.getByText('Report ready', exact)).toHaveCount(2);
  await expect(discovery.getByRole('link', { name: 'Products', ...exact })).toBeVisible();
  await expect(discovery.getByRole('link', { name: 'Dependencies', ...exact })).toBeVisible();
  const architecture = discovery.getByRole('link', { name: 'Architecture', ...exact });
  await expect(architecture).toBeVisible();
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock.getByRole('checkbox', { name: /Website/ })).toBeChecked();
  await expect(dock.getByRole('checkbox', { name: /Legacy app/ })).not.toBeChecked();
  // The scripted agent has no boundaries to submit. A folder map must never read as reviewed.
  await expect(architecture.locator('..')).toContainText('Partial map', { timeout: 30000 });
  await page.reload();
  await expect(dock.getByRole('checkbox', { name: /Website/ })).toBeChecked();
  await dock.getByRole('checkbox', { name: /Legacy app/ }).check();
  await dock.getByRole('checkbox', { name: /Website/ }).uncheck();
  await dock.getByRole('button', { name: /Send/ }).click();
  await expect(dock).toHaveCount(0);
  await expect(discovery.getByText('Selected products · Legacy app', exact)).toBeVisible();
  await page.reload();
  await expect(discovery.getByText('Selected products · Legacy app', exact)).toBeVisible();
  await expect(dock).toHaveCount(0);
});
