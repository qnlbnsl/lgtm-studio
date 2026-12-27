import { expect, test } from '@playwright/test';
import { exact, plan, record, signIn, text } from './support';

test('the repository opens an independent import project from the Start importing panel', async ({ page, request }) => {
  await signIn(page);
  await page.getByRole('navigation', { name: 'Repositories', ...exact })
    .getByRole('link', { name: 'browser-repository', ...exact }).click();
  const assignments = ['products', 'dependencies'];
  // Each report and each decision of the owner can start one more turn, and each turn asks again.
  await plan(request, { turns: [[text('Discovery has begun.'), ...assignments.map(name => ({
    call: { tool: 'start_worker', result: name, arguments_file: name + '-arguments' },
  }))], ...Array.from({ length: 12 }, (_, i) => [{ call: { tool: 'ask_owner', result: 'product-choice-' + i, arguments: {
    question: 'The release workflow builds one of two applications.',
    import_choice: 'products', active_products: ['Website'],
    options: [{ label: 'Website', component_paths: ['site'], description: 'The release workflow builds the site.' },
      { label: 'Legacy app', component_paths: ['legacy'], description: 'The old release workflow was retired.' }],
  } } }])] });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\/center(?:\/discover)?$/);
  const steps = page.getByRole('list', { name: 'Import steps' });
  await expect(steps.getByRole('button', { name: /Discover/ })).toHaveAttribute('aria-current', 'step');
  await expect(page.getByRole('button', { name: 'Review deliverables', ...exact })).toBeDisabled();
  await page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: 'Deliverables', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\/deliverables$/);
  const draft = page.getByRole('complementary', { name: 'Import requirements' });
  await expect(draft).toContainText('The guide describes the repository');
  await expect(draft).not.toContainText(/Refine these requirements|Review the requirements|start_worker|Begin Define/);
  await expect(page.getByRole('button', { name: 'Approve requirements and start import', ...exact })).toHaveCount(0);
  await expect(page.getByText('Discovery and scope decisions are still pending.', exact)).toBeVisible();
  await expect(page.getByText('Discovery has begun.', exact)).toBeVisible();
  await expect(page.locator('[data-waiting-dock]')).toHaveCount(0);
  await page.getByRole('link', { name: 'Import center', ...exact }).click();
  await steps.getByRole('button', { name: /Discover/ }).click();
  await expect(page).toHaveURL(/\/center\/discover$/);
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
  const discovery = page.getByRole('region', { name: 'Discover', ...exact });
  await expect(discovery.getByText('Report ready', exact)).toHaveCount(2);
  await expect(discovery.getByRole('heading', { name: 'Found so far', ...exact })).toBeVisible();
  await expect(discovery.getByRole('link', { name: 'Products', ...exact })).toBeVisible();
  await expect(discovery.getByRole('link', { name: 'Dependencies', ...exact })).toBeVisible();
  const architecture = discovery.getByRole('link', { name: 'Architecture', ...exact });
  await expect(architecture).toBeVisible();
  // The scripted agent has no boundaries to submit. A folder map must never read as reviewed.
  await expect(architecture.locator('..')).toContainText('Partial map', { timeout: 30000 });
  await expect(discovery.getByRole('heading', { name: /map of .* is incomplete/ })).toBeVisible();
  await expect(discovery.getByText('Basic import complete', exact)).toHaveCount(0);
  // The reports alone open no choice. The lead left two explorers out, and the map is partial.
  await expect(steps.getByRole('button', { name: /Products/ })).toBeDisabled();
  const open = discovery.getByRole('region', { name: 'Progress', ...exact });
  await expect(open.getByRole('group', { name: 'Needs attention', ...exact })).toHaveCount(3);
  for (const part of ['interface', 'tests', 'architecture']) {
    const row = open.locator(`[data-part="${part}"]`);
    await row.getByRole('button', { name: 'Skip', ...exact }).click();
    await expect(row.getByRole('button', { name: 'Skip', ...exact })).toHaveCount(0);
  }
  await discovery.getByRole('button', { name: 'Choose products', ...exact }).click();
  const lead = page.getByRole('button', { name: 'Import lead', ...exact });
  await lead.click();
  const dock = page.locator('[data-waiting-dock]');
  await expect(dock.getByRole('checkbox', { name: /Website/ })).toBeChecked();
  await expect(dock.getByRole('checkbox', { name: /Legacy app/ })).not.toBeChecked();
  await dock.getByRole('checkbox', { name: /Legacy app/ }).check();
  await dock.getByRole('checkbox', { name: /Website/ }).uncheck();
  await dock.getByRole('button', { name: /Send/ }).click();
  await expect(dock).toHaveCount(0);
  await expect(steps.getByRole('button', { name: /Extras/ })).toBeEnabled();
  await steps.getByRole('button', { name: /Discover/ }).click();
  await expect(discovery.locator('span').filter({ hasText: /^Selected products · Legacy app$/ })).toBeVisible();
  await page.reload();
  await expect(discovery.locator('span').filter({ hasText: /^Selected products · Legacy app$/ })).toBeVisible();
});
