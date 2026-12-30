// The owner starts a direct import. The import lead turns the owner's request into three checks, and the saved Extras approve them. The leads and the two reviewers use the scripted adapter.
import { expect, test, type APIRequestContext } from '@playwright/test';
import { exact, plan, record, release, signIn, text, wait } from './support';

// Each call holds until the previous board update supplies its real identifier.
const startWorker = (name: string) => ({ call: { tool: 'start_worker', result: name, arguments_file: name + '-arguments' } });

async function startAgent(request: APIRequestContext, name: string, args: Record<string, unknown>) {
  expect((await request.post('/.harness/arguments?name=' + name + '-arguments', { data: args })).status()).toBe(204);
  const call = await record(request, name) as { result?: { isError?: boolean; content: { text: string }[] } };
  expect(call.result?.isError, JSON.stringify(call)).toBeFalsy();
  const worker = JSON.parse(call.result!.content[0]!.text);
  expect(worker.worker_id).toBeTruthy();
  expect(worker.harness).toBe(args.role === 'team_lead' ? 'claude' : 'codex');
  return worker.worker_id as string;
}

test('an approved import requires all three checks even without child tasks', async ({ page, request }) => {
  await signIn(page);
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  const repo = tree.getByRole('link', { name: 'browser-repository', ...exact });
  await expect(repo).toBeVisible();
  const title = 'The guide describes the repository';
  await repo.click();
  const exclusion = 'Leave the source files untouched.';
  const checks = ['Identify the tracked file.', 'Report its contents.', 'Preserve the checkout.'];
  const parts = ['products', 'dependencies', 'interface', 'tests'];
  await plan(page.request, { turns: [[
    { call: { tool: 'read_import_extras', result: 'initial-extras', arguments: {} } },
    ...parts.flatMap(part => [
      startWorker(part),
      { call: { tool: 'stop_worker', result: 'stop-' + part, arguments_file: 'stop-' + part } },
    ]),
    wait('discovery-settled'),
    { call: { tool: 'set_read_up', result: 'single', arguments: { text: 'One product in src/tracked.', single_product: true } } },
    wait('extras-saved'),
    { call: { tool: 'read_import_extras', result: 'extras', arguments: {} } },
    { call: { tool: 'write_end_result', result: 'requirements', arguments: {
      import_scope_ready: true,
      statements: [{ number: 1, scope: { guide: true }, text: checks.map(check => '- ' + check).join('\n') }, { text: exclusion, exclusion: true }],
    } } },
    text('The three checks are ready.'),
    startWorker('team'), startWorker('partial'), startWorker('complete'),
  ], [text('Waiting for verification.')]] });
  await page.getByRole('button', { name: 'Start importing', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\/center/);
  await record(request, 'initial-extras');
  // Release each scout after its report so the team and reviewers can reuse the slots.
  // This stack offers Codex for read-only scouting as well as independent review.
  await plan(request, { codex: true, turns: [[text('I checked src/tracked. It contains fixture.')]] });
  const steps = page.getByRole('list', { name: 'Import steps' });
  await steps.getByRole('button', { name: /Discover/ }).click();
  const discovery = page.getByRole('region', { name: 'Discover', ...exact });
  for (const part of parts) {
    const worker = await startAgent(request, part, {
      discovery_part: part, role: 'explorer', task: 'Subject: Inspect ' + part + '\nRead the tracked file.', work_area: 'backend',
      complexity: 'medium', complexity_reason: 'Inspect the tracked file.', read_only_boundary: true,
      required_capabilities: ['read_only_scouting'], permission_level: 'read_only', in_lead_checkout: true,
    });
    await expect(discovery.locator('a[href$="/conversation/' + worker + '"]').locator('..')).toContainText('Report ready');
    expect((await request.post('/.harness/arguments?name=stop-' + part, { data: { worker_id: worker } })).status()).toBe(204);
  }
  // The scripted agent submits no boundaries, so the owner goes on without a complete map.
  const map = discovery.locator('[data-part="architecture"]');
  await map.getByRole('button', { name: 'Skip', ...exact }).click({ timeout: 30000 });
  await expect(map).toContainText('Skipped');
  await release(request, 'discovery-settled');
  const extras = steps.getByRole('button', { name: /Extras/ });
  await expect(extras).toBeEnabled({ timeout: 30000 });
  await extras.click();
  const save = page.getByRole('button', { name: 'Save and start import', ...exact });
  await expect(save).toBeEnabled();
  const skip = page.getByRole('button', { name: 'Skip all extras', ...exact });
  if (await skip.count() && await skip.isEnabled()) await skip.click();
  await save.click();
  await expect(page.getByRole('radio', { name: /^Now for/, checked: true })).toHaveCount(0);
  await expect(save).toHaveCount(0);
  await release(request, 'extras-saved');
  // No approval follows. The confirmed scope of the lead starts the work.
  await page.getByRole('navigation', { name: 'Project views', ...exact }).getByRole('link', { name: 'Deliverables', ...exact }).click();
  const deliverables = page.getByRole('complementary', { name: 'Import deliverables', ...exact });
  await expect(deliverables).toContainText(checks[2]!, { timeout: 30000 });
  await expect(deliverables).toContainText('approved by Extras at');
  const project = /#\/p\/([^/?]+)/.exec(page.url())![1];
  const acceptance = page.getByRole('region', { name: 'Acceptance' });
  await expect(acceptance).toContainText('0 of 3 verified');
  await page.goto('/#/p/' + project + '/board');
  const card = page.locator('.sprint-card');
  await expect(card.getByRole('heading')).toHaveText(title);
  await card.getByRole('link', { name: '0 of 3 verified' }).click();
  const panel = page.getByRole('tabpanel', { name: 'Acceptance' });
  await expect(panel.getByText('Waiting for evidence', exact)).toHaveCount(3);
  for (const check of checks) await expect(panel).toContainText(check);
  const sprint = /\/sprint\/([^/?]+)/.exec(page.url())![1];
  const ids = await panel.locator('[data-check-id]').evaluateAll(rows => rows.map(row => row.getAttribute('data-check-id')));
  expect(new Set(ids).size).toBe(3);
  await page.getByRole('tab', { name: 'Tasks', ...exact }).click();
  await expect(page.getByText('No tasks', exact)).toBeVisible();
  await page.getByRole('tab', { name: 'Acceptance', ...exact }).click();

  await plan(request, { turns: [[
    { call: { tool: 'read_design_record', result: 'team-design', arguments: { kind: 'design' } } },
    { call: { tool: 'ask_owner', result: 'team-question', arguments: { question: 'Share the Design view?' } } },
    { call: { tool: 'move_sprint', result: 'inventory', arguments: {
      sprint_id: sprint, to_phase_id: 'decompose', output: 'Inspect the only tracked source file, src/tracked. No edits.',
    } } },
    { call: { tool: 'move_sprint', result: 'split', arguments: {
      sprint_id: sprint, to_phase_id: 'execute', output: 'Solo: One line in a single tracked file.',
    } } },
    { call: { tool: 'move_sprint', result: 'integrated', arguments: {
      sprint_id: sprint, to_phase_id: 'collect', output: 'The file contains fixture. There are no changes to integrate.',
    } } },
    { call: { tool: 'move_sprint', result: 'submitted', arguments: {
      sprint_id: sprint, to_phase_id: 'verify', output: 'The original tracked file contains fixture. No edits.',
    } } },
  ]] });
  const team = await startAgent(request, 'team', { role: 'team_lead', sprint_id: sprint, work_area: 'backend', task: title });
  const design = await record(request, 'team-design') as { result: { isError: boolean; content: { text: string }[] } };
  expect(design.result.isError).toBe(false);
  expect(JSON.parse(design.result.content[0]!.text)).toMatchObject({ revision: 0, fragment: '' });
  const question = await record(request, 'team-question') as { result: { isError: boolean; content: { text: string }[] } };
  expect(question.result.isError).toBe(true);
  expect(question.result.content[0]!.text).toContain('Only the import lead asks the owner.');
  for (const step of ['inventory', 'split', 'integrated', 'submitted']) {
    const transition = await record(request, step) as { result: { isError: boolean } };
    expect(transition.result.isError, step + ' ' + JSON.stringify(transition)).toBe(false);
  }
  await expect(panel.getByText('Under review', exact)).toHaveCount(3);
  const evidence = ['One tracked file, src/tracked.', 'The only line reads fixture.', 'The tracked file is unchanged.'];
  // The complete verdict comes after the notice preview's 4,096-byte limit.
  const verdict = (n: number) => text((n === ids.length ? 'x'.repeat(4097) + '\n' : '') + JSON.stringify({
    pass: true, findings: [], checks: ids.slice(0, n).map((id, i) => ({ id, evidence: evidence[i] })),
  }));
  const review = { role: 'reviewer', reviewed_subject_id: team, work_area: 'backend', task: 'Verify the inventory.',
    complexity: 'medium', complexity_reason: 'Inspect the checkout and all three requirements.', permission_level: 'read_only' };
  await plan(request, { codex: true, turns: [[verdict(1)]] });
  const first = await startAgent(request, 'partial', review);
  // A newly launched reviewer may appear idle before it receives its opening turn.
  await page.goto('/#/p/' + project + '/conversation/' + first);
  await expect(page.getByText(/One tracked file, src\/tracked/).first()).toBeVisible({ timeout: 15000 });
  await page.goto('/#/p/' + project + '/agents');
  const idle = page.getByRole('region', { name: 'Idle', ...exact });
  await expect(idle.locator('a.name[href$="/conversation/' + first + '"]')).toBeVisible();
  const journal = await (await request.get('/.harness/record?name=reviewer-journal')).text();
  await page.goto('/#/p/' + project + '/sprint/' + sprint + '/acceptance');
  await expect(panel.getByText('Under review', exact)).toHaveCount(3);
  await expect(panel).toContainText('0 of 3 verified');
  await plan(request, { codex: true, turns: [[
    { call: { tool: 'read_design_record', result: 'reviewer-mockups', arguments: { kind: 'mockups' } } },
    verdict(3),
  ]] });
  const next = await startAgent(request, 'complete', review);
  expect(next).not.toBe(first);
  const read = await record(request, 'reviewer-mockups') as { result: { isError: boolean; content: { text: string }[] } };
  expect(read.result.isError).toBe(false);
  expect(JSON.parse(read.result.content[0]!.text)).toMatchObject({ revision: 0, fragment: '' });
  await expect(panel).toContainText('3 of 3 verified');
  for (const proof of evidence) await expect(panel).toContainText(proof);
  await page.reload();
  await expect(panel).toContainText('3 of 3 verified');
  // The candidate is the fourth sprint output, after inventory, the split and execution.
  await expect(panel.getByText('Submission 4', exact)).toHaveCount(3);
  for (const proof of evidence) await expect(panel).toContainText(proof);
  expect(journal.includes(exclusion), 'The reviewer received the exclusion').toBe(true);
  for (const id of ids) expect(journal.includes(id!), 'The reviewer received ' + id).toBe(true);
});
