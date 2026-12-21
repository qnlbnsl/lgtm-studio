// Later points of the website from the triage of 2026-12-01 (fixer s1-fix-web5).
//
// - Issue 1551: an agent's context and an account's usage each turn amber at one share on every screen;
//   the search of projects and agents finds Usage, Workflows and teams; the terminal keeps Control and B.
// - Issue 1556: a shell block in another agent's thread can be pasted into the terminal.
// - Issue 616: the Screens sheet of a design loads a live copy of the website only for the opened frame.
// - Issue 1616: a move chosen in the search by the keyboard offers Back, and Back returns a view to where it was scrolled.
//
// Each case runs on the sample workspace of the real build, which needs no server.
import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const exact = { exact: true };

const sampleTest = test.extend<{ web: string }>({
  web: async ({ website }, use, info) => {
    test.skip(info.project.name !== 'desktop', 'The cases measure the wide layout.');
    const served = await serveWebsite(website);
    try { await use(served.origin); } finally { await served.stop(); }
  },
});

async function openSample(page: Page, web: string, at = '/home') {
  await page.goto(web + '/?sample=1#/home');
  await page.getByRole('button', { name: 'Use sample data', ...exact }).click();
  await expect(page.getByRole('navigation', { name: 'Where you are', ...exact })).toBeVisible();
  if (at !== '/home') await navigate(page, at);
}

async function navigate(page: Page, path: string) {
  await page.evaluate(async (path) => {
    if (location.hash === '#' + path) return;
    const changed = new Promise<void>((done) => addEventListener('hashchange', () => done(), { once: true }));
    location.hash = path;
    await changed;
    await new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())));
  }, path);
}

/** Changes the sample state in the page and draws it again with the given agent's thread beside the view. */
async function sample(page: Page, change: string, arg: unknown, agent = 'threads-b1') {
  await page.evaluate(([change, arg, agent]) => {
    const { store, act } = window.lgtm as unknown as { store: { state: unknown }; act: { openSidePanel(id: string): void } };
    new Function('s', 'arg', change)(store.state, arg);
    act.openSidePanel(agent as string);
  }, [change, arg, agent] as const);
}

sampleTest('an agent\'s context turns amber at one share in the message box, on the agent\'s page and in its team\'s table', async ({ page, web }) => {
  // The project lead's message box shows its share of the context.
  await openSample(page, web, '/p/console/board');
  const box = page.locator('.ctxuse');
  const setLead = (n: number) => sample(page, 's.agents.find((a) => a.id === "console-lead").context = arg.n;', { n }, 'console-lead');
  await setLead(75);
  await expect(box).toHaveText('75%');
  await expect(box).not.toHaveClass(/warn-text/);
  await setLead(85);
  await expect(box).toHaveText('85%');
  await expect(box).toHaveClass(/warn-text/);

  // Builder 1 has no message box; its page and its team's table show the share.
  await navigate(page, '/p/console/conversation/threads-b1');
  const facts = page.locator('.agp-facts .num').filter({ hasText: 'context' });
  const setContext = (n: number) => sample(page, 's.agents.find((a) => a.id === "threads-b1").context = arg.n;', { n });
  await setContext(75);
  await expect(facts).toHaveText('75% context');
  await expect(facts, 'The page does not warn below the share of the message box.').not.toHaveClass(/warn-text/);
  await setContext(85);
  await expect(facts).toHaveText('85% context');
  await expect(facts).toHaveClass(/warn-text/);

  await navigate(page, '/p/console/team/console-threads');
  const cell = page.getByRole('row').filter({ hasText: 'Builder 1' }).filter({ hasNotText: 'Build lead' }).locator('td.num').filter({ hasText: '%' });
  await expect(cell).toHaveText('85%');
  await expect(cell).toHaveClass(/warn-text/);
  await setContext(75);
  await expect(cell).toHaveText('75%');
  await expect(cell, 'The team\'s table does not warn below the share of the message box.').not.toHaveClass(/warn-text/);
});

sampleTest('the Command center of a project shows its tokens, and an account\'s usage turns amber at the share of the server\'s warning on the Harnesses page', async ({ page, web }) => {
  await openSample(page, web, '/p/console/center');
  const usage = page.getByRole('region', { name: 'Usage by project', ...exact });
  const setTokens = (m: number) => sample(page, 'for (const a of s.agents) a.tokens = a.project === "console" && a.id === "console-lead" ? arg.m : 0;', { m });

  // Filtered, the widget counts the project alone.
  await setTokens(3);
  await expect(usage).toContainText('3.0M');
  await expect(usage.getByRole('link', { name: 'Agent console', ...exact })).toBeVisible();
  await expect(usage.getByRole('link', { name: 'Standing permission rules', ...exact })).toHaveCount(0);
  await setTokens(0.5);
  await expect(usage).toContainText('500k');

  const setUsage = (pct: number) => sample(page, 'for (const x of s.subscriptions) { if (x.usage) x.usage.pct = arg.pct; if (x.window) x.window.pct = arg.pct; }', { pct });
  await setUsage(90);
  await navigate(page, '/harnesses');
  const meter = page.locator('.c-use .svc-meter .progress i').first();
  await expect(meter).toBeAttached();
  await expect(meter).toHaveClass(/warn/);
  await setUsage(85);
  await expect(meter, 'The Harnesses page does not warn at 85 percent.').not.toHaveClass(/warn/);
});

sampleTest('the search of projects and agents finds Usage, Workflows and a team', async ({ page, web }) => {
  await openSample(page, web);
  const dialog = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  const search = async (text: string) => {
    if (await dialog.isVisible()) await page.keyboard.press('Escape');
    await page.keyboard.press('Control+k');
    await dialog.getByRole('textbox').fill(text);
    return dialog.getByRole('option');
  };
  await expect((await search('Usage')).filter({ hasText: /Page$/ }).filter({ hasText: 'Usage' })).toHaveCount(1);
  await expect((await search('Workflows')).filter({ hasText: /Page$/ }).filter({ hasText: 'Workflows' })).toHaveCount(1);
  const team = (await search('Review team')).filter({ hasText: /Team$/ }).filter({ hasText: 'Agent console' });
  await expect(team).toHaveCount(1);
  await team.click();
  await expect(page).toHaveURL(/#\/p\/console\/team\/console-review$/);
});

sampleTest('the terminal keeps Control and B, and the sidebar stays as it is', async ({ page, web }) => {
  await openSample(page, web, '/p/console/board');
  const folded = () => page.evaluate(() => (window.lgtm as unknown as { store: { state: { prefs: { sidebarFolded: boolean } } } }).store.state.prefs.sidebarFolded);
  await page.getByRole('button', { name: 'Terminal' }).first().click();
  const input = page.locator('.term-input').first();
  await expect(input).toBeAttached();
  await input.focus();
  await page.keyboard.type('git status');
  await page.keyboard.press('Control+b');
  expect(await folded(), 'Control and B in the terminal does not fold the sidebar.').toBe(false);
  await page.keyboard.type('X');
  await expect(page.getByText('git statuXs')).toBeVisible();
  // Outside the terminal the shortcut still folds the sidebar.
  await input.blur();
  await page.keyboard.press('Control+b');
  await expect.poll(folded).toBe(true);
});

sampleTest('a shell block in another agent\'s thread pastes into the terminal', async ({ page, web }) => {
  await openSample(page, web, '/p/console/conversation/threads-b1');
  await sample(page, 's.threads["threads-b1"] = [...(s.threads["threads-b1"] || []), { id: "web5-sh", type: "agent", ts: Date.now(), text: "Run this:\\n\\n```sh\\npnpm test thread\\n```" }];', null);
  const paste = page.getByRole('button', { name: 'Paste in terminal', ...exact });
  await expect(paste).toHaveCount(1);
  await paste.click();
  await expect(page.locator('.term-input').first()).toBeFocused();
  await expect(page.getByText('pnpm test thread').last()).toBeVisible();
});

sampleTest('the Screens sheet loads a live copy only of the frame that the owner opens', async ({ page, web }) => {
  await openSample(page, web, '/p/console/design/file');
  const frames = page.locator('.dz-frame:not(.dashed)');
  await expect(frames.first()).toBeAttached();
  expect(await frames.count(), 'The first flow has several frames.').toBeGreaterThan(1);
  await expect(page.locator('.dz-frame iframe'), 'No frame loads before one is opened.').toHaveCount(0);
  await frames.nth(1).click();
  await expect(page.locator('.dz-frame iframe')).toHaveCount(1);
  await expect(frames.nth(1).locator('iframe')).toHaveCount(1);
  await frames.nth(0).click();
  await expect(page.locator('.dz-frame iframe')).toHaveCount(1);
  await expect(frames.nth(0).locator('iframe')).toHaveCount(1);
});

sampleTest('a move chosen in the search by the keyboard offers Back', async ({ page, web }) => {
  await openSample(page, web, '/p/console/git');
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  await dialog.getByRole('textbox').fill('Review team console');
  await expect(dialog.getByRole('option').first()).toContainText('Review team');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/p\/console\/team\/console-review$/);
  const back = page.getByRole('button', { name: 'Back to Git', ...exact });
  await expect(back).toBeVisible();
  await back.click();
  await expect(page).toHaveURL(/#\/p\/console\/git$/);
});

sampleTest('Back returns a view to where it was scrolled', async ({ page, web }) => {
  await page.setViewportSize({ width: 1440, height: 700 });
  await openSample(page, web, '/p/console/status');
  const body = page.locator('.view-body').first();
  const room = await body.evaluate((el) => el.scrollHeight - el.clientHeight);
  expect(room, 'Status is taller than its pane.').toBeGreaterThan(60);
  const top = Math.min(200, room);
  await body.evaluate((el, top) => { el.scrollTop = top; }, top);
  await expect.poll(() => body.evaluate((el) => el.scrollTop)).toBe(top);
  // The box's scroll event arrives on the next frame.
  await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
  await navigate(page, '/p/console/board');
  await expect(page.locator('.board-lanes')).toBeVisible();
  await page.goBack();
  await expect(page).toHaveURL(/#\/p\/console\/status$/);
  await expect.poll(() => body.evaluate((el) => el.scrollTop)).toBe(top);
});

// Issue 1991: the sample says errored, never failed, for an agent and a start.
sampleTest('the sample Design file and Git history say errored for an agent and a start', async ({ page, web }) => {
  await openSample(page, web, '/p/console/design/file/components/status');
  await expect(page.getByText('Status=Errored', exact)).toBeVisible();
  await expect(page.getByText('Status=Failed', exact)).toHaveCount(0);

  await navigate(page, '/p/console/git');
  await page.getByRole('button', { name: 'History', ...exact }).click();
  await page.getByRole('button', { name: /Count each open request once in the bell/ }).click();
  await expect(page.getByText(/An errored start is already an open request\./)).toBeVisible();
  await expect(page.getByText(/failed start/i)).toHaveCount(0);
});

// The second review of 2026-12-05 (finding m3): the mockups, the design agents and the Design output belong to
// 2 Design and teams, after the owner agrees to the end result in Define (issue 1545).
sampleTest('the sample overview places the mockups and the design agents in Design and teams', async ({ page, web }) => {
  await openSample(page, web, '/p/console/status?phase=define');
  const define = page.getByRole('region', { name: 'Define', ...exact });
  await expect(define).toBeVisible();
  await expect(define.getByText('Say what to change. The end-result page is written, and you agree to it.', exact)).toBeVisible();
  for (const absent of ['Design lead', 'Designer']) await expect(define.getByText(absent, exact)).toHaveCount(0);
  await expect(define.getByRole('link', { name: /^Design/ })).toHaveCount(0);

  await navigate(page, '/p/console/status?phase=design');
  const design = page.getByRole('region', { name: 'Design and teams', ...exact });
  await expect(design).toBeVisible();
  await expect(design.getByText(/^Mockups are made from the agreed page if screens change\./)).toBeVisible();
  for (const agent of ['Design lead', 'Designer']) await expect(design.getByText(agent, exact)).toBeVisible();
  await expect(design.getByRole('link', { name: /^Design\s*Screens drawn by the Design team/ })).toBeVisible();
});
