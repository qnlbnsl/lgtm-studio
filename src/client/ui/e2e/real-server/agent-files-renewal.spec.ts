// The browser observations of checks H13 to H15, H17 and H18 of stage 2, part 10
// (docs/specs/2026-12-02-guardrail-files-design.md, "How part 10 is proven done"), item P8 of
// docs/specs/2026-12-04-final-gaps-design.md: the owner sets the levels, skills, secrets and history on the page Agent
// files of the real Go server and restarts the changed agents, and the stand-in of the real runner reports what each
// start received. It reuses the fixture of agent-files.ts. The paired checks of src/server/integration/link/agent_files_test.go and
// src/server/integration/link/agent_files_cursor_test.go prove the same outcomes through the server's calls, with Codex and Cursor.
import { expect, test, type Page } from '@playwright/test';
import {
  addSkill, agentStart, done, newProject, openSetup, part, saveDocument, saveText, seen, skillText, stopLead, type AgentStart,
} from './agent-files';
import { checkShippedAgentFiles } from '../support/shipped-agent-files';
import { exact, plan, release, signIn, text, wait } from './support';

const first = 'H17 line one.\nH17 line two.';
const second = 'H17 line one.\nH17 line two, changed.';
const third = 'H17 line one.\nH17 line three.';
const secret = 'h14-secret-value-0123456789abcdefghijklmnop';

/** The identifier of the disposable repository, from its link in the tree. */
async function repositoryId(page: Page): Promise<string> {
  await page.goto('/#/home');
  await page.getByRole('navigation', { name: 'Repositories', ...exact }).getByRole('link', { name: 'browser-repository', ...exact }).click();
  await expect(page).toHaveURL(/#\/r\/[^/?]+/);
  return /#\/r\/([^/?]+)/.exec(page.url())![1]!;
}

/** The number of changed agents on the button Restart changed agents of the global page. */
const restartButton = (page: Page) => page.getByRole('button', { name: /^Restart changed agents/ });

test('H13, H14, H15, H17 and H18: levels, skills, secrets, history and renewal on the real server', async ({ page, request }) => {
  test.setTimeout(12 * 60_000);
  await signIn(page);

  // H17: three saves of the text and one of a skill make four revisions. History compares the first and the third,
  // and Restore of the first makes a fifth revision, whose text a new agent gets.
  await page.goto('/#/agent-files');
  for (const value of [first, second, third]) await saveText(page, value);
  await addSkill(page, 'noted', skillText('noted', 'A skill of the history.'));
  await page.getByRole('button', { name: 'History', ...exact }).click();
  const history = page.getByRole('dialog', { name: 'History', ...exact });
  const revisions = history.getByRole('list', { name: 'Revisions', ...exact });
  await expect(revisions.getByRole('group')).toHaveCount(4);
  await expect(revisions.getByRole('group', { name: 'Revision 4', ...exact })).toContainText('noted');
  await expect(revisions.getByRole('group', { name: 'Revision 4', ...exact })).toContainText('Current');
  for (const revision of [1, 2, 3]) {
    await expect(revisions.getByRole('group', { name: `Revision ${revision}`, ...exact })).toContainText('Guardrail text');
  }
  await history.getByRole('combobox', { name: 'From', ...exact }).selectOption({ label: 'Revision 1' });
  await history.getByRole('combobox', { name: 'To', ...exact }).selectOption({ label: 'Revision 3' });
  const difference = history.getByLabel('Difference of Guardrail text', exact);
  await expect(difference.locator('[data-kind="del"]')).toHaveText(['- H17 line two.']);
  await expect(difference.locator('[data-kind="add"]')).toHaveText(['+ H17 line three.']);
  await expect(difference.locator('[data-kind="same"]')).toHaveText(['  H17 line one.']);
  await revisions.getByRole('group', { name: 'Revision 1', ...exact }).getByRole('button', { name: 'Restore', ...exact }).click();
  await expect(page.getByRole('textbox', { name: 'Guardrail text', ...exact })).toHaveValue(first);
  await done(page);
  await page.getByRole('button', { name: 'History', ...exact }).click();
  await expect(revisions.getByRole('group', { name: 'Revision 5', ...exact })).toContainText('Current');
  await done(page);

  // H13: the repository's text with "Add to global" reaches its project between the global text and the project's.
  const repository = await repositoryId(page);
  await page.goto(`/#/r/${repository}/settings/agent-files`);
  await saveText(page, 'H13 repository rule.', 'Add to global');
  const history17 = await newProject(page, 'Show the restored history.');
  const historyStart = await agentStart(request, { project: history17 });
  expect(historyStart.systemPrompt).toContain(first);
  expect(historyStart.systemPrompt).not.toContain('line three');
  await page.goto(`/#/p/${history17}/settings/agent-files`);
  await saveText(page, 'H13 project rule.', 'Add to repository');
  // The page shows LGTM Studio's keys of every harness read-only beside each document.
  await page.goto('/#/agent-files');
  await checkShippedAgentFiles(page);
  await expect(part(page, 'Cursor settings').getByRole('group', { name: "LGTM Studio's keys of Cursor settings", ...exact }))
    .toContainText('approvalMode');

  // H14: a skill of several files, and a secret named under env of the owner's tool server.
  await addSkill(page, 'helper', skillText('helper', 'Run the helper script.'), [
    { name: 'guide.md', text: 'The guide of the helper.\n' },
    { name: 'run.sh', text: '#!/bin/sh\necho helper\n', program: true },
  ]);
  const secrets = part(page, 'Secrets');
  await secrets.getByRole('textbox', { name: 'Secret name', ...exact }).fill('DOCS_TOKEN');
  await secrets.getByLabel('Secret value', exact).fill(secret);
  await secrets.getByRole('button', { name: 'Add secret', ...exact }).click();
  await expect(secrets.getByText('DOCS_TOKEN', exact)).toBeVisible();
  await expect(secrets.getByLabel('Secret value', exact)).toHaveValue('');
  const adapter = (await (await request.get('/.harness/adapter')).json() as { path: string }).path;
  const claude = part(page, 'Claude Code settings');
  const editor = claude.getByRole('textbox', { name: 'Claude Code settings', ...exact });
  await editor.fill(JSON.stringify({ mcpServers: { docs: { command: adapter, args: ['${secret:DOCS_TOKEN}'] } } }));
  await claude.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(claude.getByRole('alert')).toBeVisible();
  await saveDocument(page, 'Claude Code settings',
    JSON.stringify({ mcpServers: { docs: { command: adapter, args: ['--mcp-echo'], env: { DOCS_TOKEN: '${secret:DOCS_TOKEN}' } } } }));
  expect(await page.content(), 'The page holds no form of the secret\'s value.').not.toContain(secret);

  const lead = await newProject(page, 'Use the helper and the docs server.');
  const start = await agentStart(request, { project: lead });
  for (const [path, mode] of [['skills/helper/SKILL.md', 0o600], ['skills/helper/guide.md', 0o600], ['skills/helper/run.sh', 0o700]] as const) {
    expect(seen(start, path)?.mode, path).toBe(mode);
  }
  expect(start.systemPrompt.indexOf('H13 repository rule.')).toBeGreaterThan(start.systemPrompt.indexOf(first));
  expect(start.systemPrompt).not.toContain('H13 project rule.');
  expect(start.report.environment.some((entry) => entry.endsWith('=' + secret)), 'The harness has the secret in its environment.').toBe(true);
  for (const file of start.report.files) expect(file.text ?? '', file.path).not.toContain(secret);
  const setup = await openSetup(page, lead);
  await expect(setup.getByLabel('mcp.json', exact)).toContainText('DOCS_TOKEN');
  await expect(setup.getByLabel('skills/helper/guide.md', exact)).toContainText('The guide of the helper.');
  expect(await page.content()).not.toContain(secret);
  await done(page);

  // H18: an idle lead and a working lead run, and a stopped lead does not, when the owner changes the global text.
  await plan(request, { turns: [[wait('finish-working'), text('The working lead is done.')]] });
  const working = await newProject(page, 'Keep working until released.');
  const workingStart = await agentStart(request, { project: working });
  await plan(request, {});
  const stopped = await newProject(page, 'Stop before the change.');
  await agentStart(request, { project: stopped });
  await stopLead(page, stopped);
  await page.goto('/#/agent-files');
  const restart = restartButton(page);
  const threeChanged = /^Restart changed agents\s*3$/;
  const guardrail = part(page, 'Guardrail text');
  // Deliver the live count for the three running leads before returning the historical revision from Save.
  let releaseSaveReply!: () => void;
  const heldSaveReply = new Promise<void>((resolve) => { releaseSaveReply = resolve; });
  await page.route('**/lgtm.v1.AgentFilesService/SaveText', async (route) => {
    const response = await route.fetch();
    await heldSaveReply;
    await route.fulfill({ response });
  }, { times: 1 });
  try {
    await guardrail.getByRole('textbox', { name: 'Guardrail text', ...exact }).fill('H18 rule after.');
    await guardrail.getByRole('button', { name: 'Save', ...exact }).click();
    await expect(restart, 'The watch reports three changed leads while the save reply is held.').toHaveText(threeChanged);
  } finally {
    releaseSaveReply();
  }
  await expect(guardrail.getByRole('status')).toHaveText('Saved');
  expect(await restart.textContent(), 'The save reply preserves the changed-lead count.').toMatch(threeChanged);
  await restart.click();
  await expect(page.getByText('3 agents start again', exact)).toBeVisible();
  const renewed: AgentStart = await agentStart(request, { project: lead }, start.starts);
  expect(renewed.systemPrompt).toContain('H18 rule after.');
  expect(renewed.method).not.toBe('session/new');
  expect((await agentStart(request, { project: working })).starts, 'The working lead finishes its turn first.').toBe(1);
  await release(request, 'finish-working');
  const workingRenewed = await agentStart(request, { project: working }, workingStart.starts);
  expect(workingRenewed.systemPrompt).toContain('H18 rule after.');
  for (const project of [lead, working]) {
    await page.goto(`/#/p/${project}/conversation`);
    await expect(page.getByText('The agent started again with the new setup.', exact)).toBeVisible();
  }
  expect((await agentStart(request, { project: stopped })).starts, 'The stopped lead does not start again.').toBe(1);
  await page.goto('/#/agent-files');
  await expect(restartButton(page)).toBeDisabled();

  // H15: four skills of 150 KiB make a composition past 600 KiB, which a new agent receives whole. A save past 1 MiB
  // is refused.
  const parts = (letter: string, size: number, count: number) =>
    Array.from({ length: count }, (_, index) => ({ name: `part-${String.fromCharCode(97 + index)}.txt`, text: letter.repeat(size) }));
  for (const name of ['large-a', 'large-b', 'large-c', 'large-d']) {
    await addSkill(page, name, skillText(name, 'A large skill.'), parts(name.at(-1)!, 50 << 10, 3));
  }
  const large = await newProject(page, 'Receive the large composition.');
  const largeStart = await agentStart(request, { project: large });
  for (const name of ['large-a', 'large-b', 'large-c', 'large-d']) {
    expect(seen(largeStart, `skills/${name}/part-c.txt`)?.size, name).toBe(50 << 10);
  }
  await page.goto('/#/agent-files');
  await addSkill(page, 'large-e', skillText('large-e', 'A skill below the bound.'), parts('e', 62 << 10, 4));
  const skills = part(page, 'Skills');
  await skills.getByRole('textbox', { name: 'Skill name', ...exact }).fill('large-f');
  await skills.getByRole('button', { name: 'Add skill', ...exact }).click();
  const past = skills.getByRole('group', { name: 'Skill large-f', ...exact });
  await past.getByRole('textbox', { name: 'SKILL.md', ...exact }).fill(skillText('large-f', 'A skill past the bound.'));
  await past.getByLabel('Add files to large-f', exact).setInputFiles(parts('f', 62 << 10, 4).map((file) => ({
    name: file.name, mimeType: 'text/plain', buffer: Buffer.from(file.text),
  })));
  await past.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(past.getByRole('alert')).toBeVisible();
  await expect(skills.locator('summary').filter({ hasText: /^large-f/ })).toHaveCount(0);
});
