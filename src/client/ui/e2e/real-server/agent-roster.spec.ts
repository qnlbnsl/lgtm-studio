// Checks G2 and G3 of the final gaps design (docs/specs/2026-12-04-final-gaps-design.md), in the browser against the
// real Go server (issue 1887). A real project lead starts a real team lead for a planned sprint. The owner opens the
// conversation of the project, filters the Agents roster by team in both layouts, nudges the working lead and the idle team
// lead, and changes permission while preserving the team lead's governed model.
//
// The stack is the one of deploy/test/realserver: the server with its PostgreSQL, a real runner, and the stand-in of
// src/server/integration/link/ as the adapter of Claude Code. No real harness starts.
import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import { exact, plan, release, signIn, text, wait } from './support';

const question = 'Status check: what are you on, and is anything in your way?';

async function createProject(page: Page): Promise<string> {
  const repository = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await repository.getByRole('link', { name: 'browser-repository', ...exact }).hover();
  await repository.getByRole('button', { name: 'New project in browser-repository', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('combobox', { name: 'Permission', ...exact }).selectOption({ label: 'Edit files without asking' });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Show every agent on the roster.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  return /#\/p\/([^/?]+)/.exec(page.url())![1]!;
}

/** Writes the arguments of a call whose arguments_file names them, for every start so far. */
async function callArguments(request: APIRequestContext, name: string, value: Record<string, unknown>): Promise<void> {
  expect((await request.post(`/.harness/arguments?name=${encodeURIComponent(name)}`, { data: value })).status()).toBe(204);
}

/** Waits for the stand-in's record of a tool call, and returns the JSON object of its successful result. */
async function called(request: APIRequestContext, name: string): Promise<Record<string, unknown>> {
  let fields: Record<string, unknown> | undefined;
  await expect.poll(async () => {
    const reply = await request.get(`/.harness/record?name=${encodeURIComponent(name)}`);
    if (reply.status() !== 200) return 'pending';
    const record = await reply.json() as { result?: { isError?: boolean; content?: { type: string; text: string }[] }; error?: unknown };
    if (record.error || record.result?.isError) return 'refused: ' + JSON.stringify(record);
    fields = JSON.parse(record.result?.content?.find((block) => block.type === 'text')?.text ?? '{}');
    return 'done';
  }, { message: `the stand-in's record of the call ${name}` }).toBe('done');
  return fields!;
}

test('G2 and G3: the roster of a real project filters, nudges and changes an agent', async ({ page, request }) => {
  await signIn(page);
  // The project lead writes its end result, plans a sprint once the owner agreed it, starts a team lead for it, and
  // then works on until the spec lets its turn end.
  await plan(request, { turns: [[
    { call: { tool: 'write_end_result', result: 'written', arguments: { statements: [{ text: 'The roster shows every agent.' }] } } },
    wait('agreed'),
    { call: { tool: 'write_end_result', result: 'screens-decided', arguments: { screens_change: false } } },
    { call: { tool: 'plan_sprint', result: 'planned', arguments: { name: 'Roster', goal: 'Show the roster.', statements: [1] } } },
    { call: { tool: 'start_worker', result: 'team-started', arguments_file: 'team-arguments' } },
    text('The team is started.'),
    wait('nudged'),
    text('Nothing is in my way.'),
  ]] });
  const project = await createProject(page);
  const root = `/p/${project}`;
  await called(request, 'written');

  await page.goto(`/#${root}/end-result`);
  await page.getByRole('complementary', { name: 'End result', ...exact }).getByRole('button', { name: /^Agree/ }).click();
  await release(request, 'agreed');
  await called(request, 'screens-decided');
  const sprint = String((await called(request, 'planned')).sprint_id);
  expect(sprint).not.toBe('');
  // The team lead answers its first message and the nudge, each in a turn of its own.
  await plan(request, { turns: [[text('The team lead is ready.')], [text('Team 1 is on the roster sprint.'), wait('team-done')]] });
  await callArguments(request, 'team-arguments', { role: 'team_lead', sprint_id: sprint, work_area: 'backend', task: 'Lead the roster sprint.' });
  await called(request, 'team-started');

  // G2. The conversation address opens the project lead's conversation, which shows the lead at work.
  await page.goto(`/#${root}/conversation`);
  await expect(page).toHaveURL(new RegExp(`#${root}/conversation$`));
  await expect(page.getByRole('textbox', { name: 'Message', ...exact })).toBeVisible();

  await page.getByRole('navigation', { name: 'Project views' }).getByRole('link', { name: 'Agents', ...exact }).click();
  const roster = page.locator('.agents-page');
  await expect(roster.getByRole('region', { name: 'Working', ...exact }).getByRole('link', { name: 'Project lead', ...exact })).toBeVisible();
  const idle = roster.getByRole('region', { name: 'Idle', ...exact });
  const teamLeadLink = idle.getByRole('link', { name: /^Team lead/ });
  await expect(teamLeadLink).toBeVisible();
  const teamLead = (await teamLeadLink.textContent())!.trim();
  const teamLeadId = /\/conversation\/([^/?]+)$/.exec((await teamLeadLink.getAttribute('href'))!)![1]!;

  const filter = async (name: string) => {
    await roster.getByRole('button', { name: 'Filter by team' }).click();
    await page.getByRole('menuitemradio', { name, ...exact }).click();
  };
  for (const layout of ['Lanes', 'Table']) {
    await roster.getByRole('button', { name: layout, ...exact }).click();
    await filter('All teams');
    await expect(roster.getByRole('button', { name: 'More for Project lead', ...exact })).toBeVisible();
    await expect(roster.getByRole('button', { name: 'More for ' + teamLead, ...exact })).toBeVisible();
    // A team has the name of its sprint.
    await filter('Roster');
    await expect(roster.getByRole('button', { name: 'More for ' + teamLead, ...exact })).toBeVisible();
    await expect(roster.getByRole('button', { name: 'More for Project lead', ...exact })).toHaveCount(0);
    await filter('No team');
    await expect(roster.getByRole('button', { name: 'More for Project lead', ...exact })).toBeVisible();
    await expect(roster.getByRole('button', { name: 'More for ' + teamLead, ...exact })).toHaveCount(0);
  }
  await filter('All teams');
  const row = roster.getByRole('row', { name: new RegExp(teamLead) });
  await expect(row).toContainText('Browser machine');
  await expect(row.getByRole('link', { name: 'Open chat with ' + teamLead, ...exact })).toHaveAttribute('href', `#${root}/conversation/${teamLeadId}`);
  // The assignment also links the sprint, under the same name.
  await row.getByRole('link', { name: 'Roster', ...exact }).and(page.locator(`[href="#${root}/team/${teamLeadId}"]`)).click();
  await expect(page).toHaveURL(new RegExp(`#${root}/team/${teamLeadId}$`));
  await page.goto(`/#${root}/conversation/${teamLeadId}`);
  await expect(page).toHaveURL(new RegExp(`#${root}/conversation/${teamLeadId}$`));
  await expect(page.getByText('The team lead is ready.', exact)).toBeVisible();

  await page.goto(`/#${root}/agents`);
  await roster.getByRole('button', { name: 'Table', ...exact }).click();
  const menu = async (agent: string, label: string) => {
    await roster.getByRole('button', { name: 'More for ' + agent, ...exact }).click();
    const items = page.getByRole('menu');
    await items.getByRole('menuitem', { name: label, ...exact }).or(items.getByRole('menuitemradio', { name: label, ...exact })).click();
  };

  // G3. A nudge of the working lead joins its running turn as the owner's message. The stand-in receives it while the
  // turn runs and receives no cancel, and the same turn goes on to its end once the spec lets it.
  await menu('Project lead', 'Nudge');
  await expect(roster.getByRole('link', { name: 'Question queued for Project lead', ...exact })).toHaveAttribute('href', new RegExp(`#${root}/message-board/post/`));
  let frames: { method?: string; params?: unknown }[] = [];
  await expect.poll(async () => {
    const journal = await request.get('/.harness/record?name=journal');
    frames = journal.ok() ? (await journal.text()).split('\n').filter(Boolean).map((line) => JSON.parse(line)) : [];
    return frames.some((frame) => JSON.stringify(frame.params ?? '').includes(question));
  }, { message: 'the nudge reaching the running turn of the stand-in' }).toBe(true);
  expect(frames.filter((frame) => frame.method === 'session/cancel')).toEqual([]);
  await expect(roster.getByRole('row', { name: /Project lead/ }).locator('.ws')).toHaveText('Working');
  await release(request, 'nudged');
  await page.goto(`/#${root}/conversation`);
  // The conversation links the question on the board instead of the prompt that the agent received.
  const onBoard = page.getByRole('link', { name: 'Your message on the board', ...exact });
  await expect(onBoard).toHaveAttribute('href', new RegExp(`#${root}/message-board/post/`));
  await expect(page.getByText('The team is started.Nothing is in my way.', exact)).toBeVisible();
  await onBoard.click();
  await expect(page.getByRole('complementary', { name: 'Thread', ...exact }).getByText(question, exact)).toBeVisible();

  // Permission changes still apply from the roster. Models owns the running assignment's model, so a legacy
  // model edit is refused. The nudge wakes the idle team lead under its existing resolution.
  await page.goto(`/#${root}/agents`);
  await roster.getByRole('button', { name: 'Table', ...exact }).click();
  await expect(row.locator('td').nth(9)).toContainText('claude-opus-5-5');
  await menu(teamLead, 'Read only');
  await expect(row).toContainText('Read only');
  await menu(teamLead, 'Sonnet');
  await expect(page.getByRole('status').filter({ hasText: 'The selected agent choice' })).toContainText('The selected agent choice is not available on this machine.');
  await menu(teamLead, 'Nudge');
  await expect(roster.getByRole('link', { name: 'Question queued for ' + teamLead, ...exact })).toBeVisible();
  await expect(row.locator('td').nth(11)).toHaveText('Read only');
  await expect(row.locator('td').nth(9)).toContainText('claude-opus-5-5');
  await page.goto(`/#${root}/conversation/${teamLeadId}`);
  await expect(onBoard).toBeVisible();
  // The runner may hold the last character of a running answer while a secret could begin with it (issue 2575).
  await expect(page.getByText(/^Team 1 is on the roster sprint\.?$/)).toBeVisible();

  // The lead is idle. Work in the team must remain visible even with the repository collapsed.
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  const repo = tree.locator('.tree-row.repo').filter({ hasText: 'browser-repository' });
  await expect(repo.getByRole('img', { name: /1 working.*Team lead/ })).toBeVisible();
  const expand = async (row: ReturnType<Page['locator']>) => {
    const button = row.locator('button.twist');
    if (await button.getAttribute('aria-expanded') === 'false') await button.click();
  };
  await expand(repo);
  const projectRow = tree.locator('.tree-row.project').first();
  await expect(projectRow.locator('.dot.working')).toBeVisible();
  await expand(projectRow);
  await expect(tree.locator('.tree-row.team .dot.working')).toBeVisible();
  await page.goto('/#' + root + '/center');
  await expect(page.getByRole('region', { name: 'Active agents', ...exact })).toContainText(teamLead);
  const projects = page.getByRole('region', { name: 'Projects', ...exact });
  await expect(projects).toContainText('1 working');
  await expect(projects).toContainText('Last output');
  await expect(projects).not.toContainText('Idle');
  await expect(projects.getByRole('link', { name: teamLead, ...exact })).toHaveAttribute('href', '#' + root + '/conversation/' + teamLeadId);
  await release(request, 'team-done');
  await expect(projects).toContainText('Idle');
  await expect(repo.locator('.dot.working')).toHaveCount(0);
  // The finished answer is whole, with the character that the running one may hold back.
  await page.goto(`/#${root}/conversation/${teamLeadId}`);
  await expect(page.getByText('Team 1 is on the roster sprint.', exact)).toBeVisible();
});
