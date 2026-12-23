// Check P7 of the permissions design (docs/specs/2026-12-01-permissions-design.md, "How the part is proven done"),
// in the browser against the real Go server (issue 1887). The owner answers from every place on the website.
//
// The stack is the one of deploy/test/realserver: the server with its PostgreSQL, a real runner, and the stand-in of
// src/server/integration/link/ as the adapter of Claude Code. The stand-in asks for permission in the shape of the pinned adapter,
// and the spec reads what the stand-in received through the controls of the harness. The checks P1 to P6 in
// src/server/integration/link/stage_one_permissions_test.go prove the server's side of the same calls without a browser.
import { expect, test, type Page } from '@playwright/test';
import { askCommand, exact, plan, record, release, signIn, text, wait } from './support';

async function openNavigation(page: Page) {
  const open = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await open.isVisible() && !await page.locator('.drawer-open').count()) await open.click();
}

async function closeNavigation(page: Page) {
  if (await page.locator('.drawer-open').count()) {
    await page.locator('.drawer-scrim').click({ position: { x: page.viewportSize()!.width - 1, y: 500 } });
  }
}

/** Creates a project through New project and returns its identifier and its name. */
async function newProject(page: Page, goal: string, level: string): Promise<{ id: string; name: string }> {
  // The website on a server opens New project from a repository's row of the tree.
  await openNavigation(page);
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await tree.getByRole('link', { name: 'browser-repository', ...exact }).hover();
  await tree.getByRole('button', { name: 'New project in browser-repository', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  // The owner's default level of a new lead is what New project chooses first.
  await expect(dialog.getByRole('combobox', { name: 'Permission', ...exact })).toHaveValue(level);
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill(goal);
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  const id = /#\/p\/([^/?]+)/.exec(page.url())![1]!;
  await closeNavigation(page);
  // These short goals are also the project names shown in the breadcrumb.
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toContainText(goal);
  return { id, name: goal };
}

/** The bell's button, whose name counts the open requests. */
const bell = (page: Page) => page.locator('.topbar .bell');

for (const width of [1440, 390]) {
  test(`P7: the owner answers requests of a real server from every place on the website at ${width} pixels`, async ({ page, request, context }) => {
    await page.setViewportSize({ width, height: 900 });
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await signIn(page);

    // Each width shares the server, so restore the switch that the previous walk turned off.
    await page.goto('/#/settings?section=stall-watch');
    const standingRules = page.getByRole('switch', { name: 'Standing rules answer requests', ...exact });
    // Until the settings watch delivers its snapshot, the switch is disabled and displays off.
    await expect(standingRules).toBeEnabled();
    if (await standingRules.getAttribute('aria-checked') === 'false') await standingRules.click();
    await expect(standingRules).toHaveAttribute('aria-checked', 'true');
    await expect(standingRules).toBeEnabled();

    // Settings → Defaults stores the default levels on the server, and a fresh page reads them back.
    await page.goto('/#/settings?section=defaults');
    const leads = page.getByRole('radiogroup', { name: 'Level of a new project lead', ...exact });
    const workers = page.getByRole('radiogroup', { name: 'Level of a worker', ...exact });
    await leads.getByRole('radio', { name: /^Ask before every change/ }).check();
    await expect(leads.getByRole('radio', { name: /^Ask before every change/ })).toBeChecked();
    await workers.getByRole('radio', { name: /^Edit files without asking/ }).check();
    await expect(workers.getByRole('radio', { name: /^Edit files without asking/ })).toBeChecked();
    await page.reload();
    await expect(leads.getByRole('radio', { name: /^Ask before every change/ })).toBeChecked();
    await expect(workers.getByRole('radio', { name: /^Edit files without asking/ })).toBeChecked();

    // The first lead asks to run go test in its folder, and later goes on step by step.
    await plan(request, { turns: [[
      askCommand(`alpha-first-${width}`, 'toolu_alpha_first', 'go test ./src/x', { folder: true }),
      askCommand(`alpha-rule-${width}`, 'toolu_alpha_rule', 'go test ./src/y'),
      wait(`rules-off-${width}`),
      askCommand(`alpha-off-${width}`, 'toolu_alpha_off', 'go test ./src/z'),
      wait(`read-only-${width}`),
      askCommand(`alpha-level-${width}`, 'toolu_alpha_level', 'make build'),
      text('Alpha is done.'),
    ]] });
    await page.goto('/#/home');
    const alpha = await newProject(page, `Run the parser tests at ${width} pixels`, 'Ask before every change');
    await expect(bell(page)).toHaveAccessibleName(/1 open request/);

    // The second lead asks later, so the first request is the oldest.
    await plan(request, { turns: [[askCommand(`beta-first-${width}`, 'toolu_beta_first', 'make lint'), text('Beta is done.')]] });
    await page.goto('/#/home');
    const beta = await newProject(page, `Lint the website at ${width} pixels`, 'Ask before every change');
    await expect(bell(page)).toHaveAccessibleName(/2 open requests/);

    // The lead's level is the default that New project chose.
    await page.goto(`/#/p/${alpha.id}/settings/agents`);
    await expect(page.getByRole('combobox', { name: 'Project lead', ...exact })).toHaveValue('Ask before every change');

    // Needs attention lists both, and opens a request's card in place.
    await page.goto('/#/home');
    await expect(page.getByRole('button', { name: 'Show go test ./src/x', ...exact })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Show make lint', ...exact })).toBeVisible();
    await page.getByRole('button', { name: 'Show go test ./src/x', ...exact }).click();
    await expect(page.getByRole('region', { name: 'Approval: go test ./src/x', ...exact }).locator('pre.code').first()).toHaveText('go test ./src/x');

    // The tree counts the open request of each project.
    await openNavigation(page);
    const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
    const expand = tree.getByRole('button', { name: 'Expand browser-repository', ...exact });
    if (await expand.count()) await expand.click();
    await expect(tree.locator('.tree-row.project', { hasText: alpha.name }).locator('.state')).toHaveText('1');
    await expect(tree.locator('.tree-row.project', { hasText: beta.name }).locator('.state')).toHaveText('1');
    await closeNavigation(page);

    // The Command center lists the project's open request, and the lead's column has the Waiting dock.
    await page.goto(`/#/p/${alpha.id}/center`);
    await expect(page.locator('.cc-grid').getByRole('link', { name: /go test \.\/src\/x/ })).toBeVisible();
    await expect(page.locator('.cc-grid').getByRole('link', { name: /make lint/ })).toHaveCount(0);
    const dock = page.locator('[data-waiting-dock]');
    // The lead's Command center column, which holds the dock, is shown at desktop widths.
    if (width === 1440) await expect(dock.getByRole('button', { name: /Waiting on 1 answer/ })).toBeVisible();

    // Questions lists the request.
    await page.goto(`/#/p/${alpha.id}/questions`);
    await expect(page.locator('nav.qv-list .qv-row').filter({ hasText: 'go test ./src/x' })).toBeVisible();

    // The bell lists the oldest request first, and opens it as a card in the lead's thread.
    await bell(page).click();
    const entries = page.getByRole('menuitem').filter({ hasText: /go test \.\/src\/x|make lint/ });
    await expect(entries).toHaveText([/go test \.\/src\/x/, /make lint/]);
    await entries.first().click();
    await expect(page).toHaveURL(/conversation\/[^?]+\?req=/);
    const card = page.getByRole('region', { name: 'Approval: go test ./src/x', ...exact });
    await expect(card).toBeVisible();

    // The owner copies the command and the folder of the session.
    await card.getByRole('button', { name: 'Copy the command', ...exact }).click();
    await expect(card.getByRole('button', { name: 'Copied the command', ...exact })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('go test ./src/x');
    await card.getByRole('button', { name: 'Copy the folder', ...exact }).click();
    await expect(card.getByRole('button', { name: 'Copied the folder', ...exact })).toBeVisible();
    const folder = await page.evaluate(() => navigator.clipboard.readText());
    // The lead works in a worktree of the repository, and the card shows the start of its folder.
    expect(folder).toMatch(/^\/.+\/repositories\/worktrees\/.+/);
    const shown = (await card.locator('pre.code').nth(1).textContent())!.replace(/…$/, '');
    expect(shown.length).toBeGreaterThan(8);
    expect(folder.startsWith(shown)).toBe(true);

    // The owner allows always for the project, with the rule for commands that start with go test.
    await card.getByRole('radio', { name: 'Commands that start with go test', ...exact }).check();
    await card.getByRole('button', { name: 'More ways to allow', ...exact }).click();
    await page.getByRole('menuitem', { name: 'Always allow', ...exact }).click();
    const answered = page.getByRole('region', { name: 'Answered: go test ./src/x', ...exact });
    await expect(answered.getByText('Allowed by you, always for this project.', exact)).toBeVisible();
    await expect(answered.getByText('Rule: Commands that start with go test', exact)).toBeVisible();
    expect(await record(request, `alpha-first-${width}`)).toMatchObject({ asked: true, outcome: 'selected', option: 'allow-once' });

    // The rule answers the next go test of the same project, which never waits for the owner.
    expect(await record(request, `alpha-rule-${width}`)).toMatchObject({ outcome: 'selected', option: 'allow-once' });
    await expect(bell(page)).toHaveAccessibleName(/1 open request/);

    // The owner denies the second project's request from Questions, and it leaves the open lists.
    await page.goto(`/#/p/${beta.id}/questions`);
    await page.locator('nav.qv-list .qv-row').filter({ hasText: 'make lint' }).click();
    const doc = page.locator('article.qd');
    await expect(doc.locator('pre.code').first()).toHaveText('make lint');
    await doc.getByRole('button', { name: 'Deny', ...exact }).click();
    expect(await record(request, `beta-first-${width}`)).toMatchObject({ outcome: 'selected', option: 'reject' });
    await expect(bell(page)).toHaveAccessibleName('No open requests');
    await page.goto('/#/home');
    await expect(page.getByRole('button', { name: /^Show / })).toHaveCount(0);
    await page.goto(`/#/p/${alpha.id}/center`);
    await expect(page.locator('.cc-grid').getByRole('link', { name: /go test \.\/src\/x/ })).toHaveCount(0);
    await expect(page.locator('[data-waiting-dock]').getByRole('button', { name: /Waiting on/ })).toHaveCount(0);
    await openNavigation(page);
    await expect(tree.locator('.tree-row.project', { hasText: alpha.name }).locator('.state')).not.toHaveText('1');
    await closeNavigation(page);

    // With the switch of standing rules off, a go test that the rule matches waits for the owner.
    await page.goto('/#/settings?section=stall-watch');
    const rules = page.getByRole('switch', { name: 'Standing rules answer requests', ...exact });
    await expect(rules).toHaveAttribute('aria-checked', 'true');
    await rules.click();
    await expect(rules).toHaveAttribute('aria-checked', 'false');
    await expect(rules).toBeEnabled();
    await release(request, `rules-off-${width}`);
    await expect(bell(page)).toHaveAccessibleName(/1 open request/);
    await page.goto(`/#/p/${alpha.id}/questions`);
    await page.locator('nav.qv-list .qv-row').filter({ hasText: 'go test ./src/z' }).click();
    await doc.getByRole('button', { name: 'Allow', ...exact }).click();
    expect(await record(request, `alpha-off-${width}`)).toMatchObject({ outcome: 'selected', option: 'allow-once' });
    await expect(bell(page)).toHaveAccessibleName('No open requests');

    // Project Settings lowers the lead to Read only, and the server then refuses its command by the level.
    await page.goto(`/#/p/${alpha.id}/settings/agents`);
    const lead = page.getByRole('combobox', { name: 'Project lead', ...exact });
    await lead.selectOption('Read only');
    await expect(lead).toHaveValue('Read only');
    await release(request, `read-only-${width}`);
    expect(await record(request, `alpha-level-${width}`)).toMatchObject({ outcome: 'selected', option: 'reject' });
    await page.goto(`/#/p/${alpha.id}/questions`);
    await page.locator('nav.qv-list .qv-row').filter({ hasText: 'make build' }).click();
    await expect(doc.getByText("Refused by the agent's permission level.")).toBeVisible();
    await expect(bell(page)).toHaveAccessibleName('No open requests');
  });
}
