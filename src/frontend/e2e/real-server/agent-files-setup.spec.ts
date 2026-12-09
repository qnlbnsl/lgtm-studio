// The browser observations of checks H1 to H8 of stage 2, part 10 (docs/specs/2026-12-02-guardrail-files-design.md,
// "How part 10 is proven done"), item P5 of docs/specs/2026-12-04-final-gaps-design.md: the owner sets the agent files
// on the page Agent files of the real Go server, approves a repository file, and reads Setup, and the stand-in of the
// real client reports what each start received. The paired checks of src/linktest/agent_files_test.go prove the same
// outcomes through the server's calls, also for Codex, which this stack does not run.
import { expect, test } from '@playwright/test';
import {
  addSkill, agentStart, commitRepositoryFile, done, leadAction, newProject, openSetup, part, restartLead, saveDocument, saveText, seen,
  skillText,
} from './agent-files';
import { exact, signIn } from './support';

// Run each viewport against a fresh disposable stack.
if (process.env.LGTM_REAL_SERVER_PHONE === '1') test.use({ viewport: { width: 390, height: 844 } });

const global = 'H1 global rule: every agent writes plain sentences.';
const changed = 'H6 global rule after the change.';
const own = 'H2 project rule.';
const agentsRule = 'H5 repository rule from AGENTS.md.';
const settings = '{"hooks": {"PostToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "true"}]}]}, "permissions": {"allow": ["Bash(ls:*)"]}}';

test('H1 to H8: the owner sets agent files, approves a repository file and reads Setup on the real server', async ({ page, request }) => {
  test.setTimeout(10 * 60_000);
  await signIn(page);

  // H1, H3 and H4: the global level on the page Agent files.
  await page.goto('/#/agent-files');
  await saveText(page, global);
  const claude = part(page, 'Claude Code settings');
  await claude.getByRole('textbox', { name: 'Claude Code settings', ...exact }).fill('{"model": "opus"}');
  await expect(claude.getByRole('alert')).toHaveText('Reserved by LGTM Studio: model');
  await expect(claude.getByRole('button', { name: 'Save', ...exact })).toBeDisabled();
  await saveDocument(page, 'Claude Code settings', settings);
  await addSkill(page, 'review', skillText('review', 'Review the change.'));

  // H5: every harness selects AGENTS.md, even when CLAUDE.md imports it.
  await commitRepositoryFile(request, 'AGENTS.md', agentsRule + '\n');
  await commitRepositoryFile(request, 'CLAUDE.md', '@AGENTS.md\n');

  const project = await newProject(page, 'Show the agent files.');
  const first = await agentStart(request, { project });
  expect(first.systemPrompt.indexOf(global), 'The guardrail text follows the role instructions.').toBeGreaterThan(0);
  expect(first.systemPrompt).not.toContain(agentsRule);
  const settingsFile = seen(first, 'settings.json');
  expect(settingsFile?.text).toContain('Bash(ls:*)');
  expect(settingsFile?.text).toContain('PostToolUse');
  expect(seen(first, 'skills/review/SKILL.md')?.text).toContain('Review the change.');
  expect(first.report.setting_sources).toEqual(['user']);

  // H7: Setup shows what the start received, and names the repository file that it did not give.
  let setup = await openSetup(page, project);
  await expect(setup.getByRole('region', { name: 'Instructions', ...exact })).toContainText(global);
  expect((await setup.getByRole('region', { name: 'Instructions', ...exact }).locator('pre').textContent())?.trim())
    .toBe(first.systemPrompt.trim());
  await expect(setup.getByLabel('settings.json', exact)).toContainText('Bash(ls:*)');
  await expect(setup.getByLabel('skills/review/SKILL.md', exact)).toContainText('Review the change.');
  await expect(setup.getByRole('region', { name: 'Repository file', ...exact })).toContainText('AGENTS.md');
  await expect(setup.getByRole('region', { name: 'Repository file', ...exact })).toContainText('Not given: not approved');
  await expect(setup.getByRole('region', { name: "LGTM Studio's keys", ...exact })).toContainText('disableRemoteControl');
  await expect(setup.getByText('Changed since this start', exact)).toHaveCount(0);
  await done(page);

  // H5: one request waits on the bell, and the owner approves it from the repository's settings.
  const bell = page.getByRole('button', { name: /1 repository file waits for approval/ });
  // The bell polls approvals every 30 seconds. Allow a further poll and the server's reply.
  await expect(bell).toBeVisible({ timeout: 65_000 });
  await bell.click();
  await page.getByRole('menuitem', { name: /Let agents use this repository.s instructions file\?/ }).click();
  await expect(page).toHaveURL(/#\/r\/[^/]+\/settings$/);
  const files = part(page, 'Repository file');
  const waiting = files.getByRole('group', { name: /^AGENTS\.md / });
  await expect(waiting).toContainText('Waiting');
  await expect(waiting).toContainText(agentsRule);
  await waiting.getByRole('button', { name: 'Approve', ...exact }).click();
  await expect(waiting).toContainText('Approved');
  await expect(page.getByRole('button', { name: /repository file waits for approval/ })).toHaveCount(0);

  // H2 and H6: while the lead runs, the owner changes the global text and adds the project's text. Setup marks the
  // change, and the lead's next start has the new global text, then the project's text, then the repository file.
  await page.goto('/#/agent-files');
  await saveText(page, changed);
  await page.goto(`/#/p/${project}/settings/agent-files`);
  await saveText(page, own, 'Add to repository');
  setup = await openSetup(page, project);
  await expect(setup.getByText('Changed since this start', exact)).toBeVisible();
  await done(page);
  expect((await agentStart(request, { project })).starts, 'The change does not start the running lead again.').toBe(1);

  const second = await restartLead(page, request, project, first);
  const prompt = second.systemPrompt;
  expect(prompt).not.toContain(global);
  expect(prompt.indexOf(changed)).toBeGreaterThan(0);
  expect(prompt.indexOf(own)).toBeGreaterThan(prompt.indexOf(changed));
  expect(prompt.indexOf(agentsRule), 'The approved repository file follows the guardrail text.').toBeGreaterThan(prompt.indexOf(own));
  setup = await openSetup(page, project);
  await expect(setup.getByText('Changed since this start', exact)).toHaveCount(0);
  await expect(setup.getByRole('region', { name: 'Repository file', ...exact })).toContainText('Given');
  await done(page);

  // H2: with "Replace repository", the project's agent gets only the project's text, without the levels above it.
  await page.goto(`/#/p/${project}/settings/agent-files`);
  await saveText(page, own, 'Replace repository');
  const third = await restartLead(page, request, project, second);
  expect(third.systemPrompt).toContain(own);
  expect(third.systemPrompt).not.toContain(changed);

  // H8: the owner saves a builder's text, which stays after a reload, and restores the shipped text.
  await page.goto('/#/agent-files');
  const roles = part(page, 'Roles');
  await roles.getByText('Builder', exact).click();
  const builder = roles.getByRole('textbox', { name: 'Text of Builder', ...exact });
  const shipped = await builder.inputValue();
  await builder.fill('H8 builder text of the owner.');
  await roles.getByRole('button', { name: 'Save', ...exact }).click();
  await page.reload();
  await part(page, 'Roles').getByText('Builder', exact).click();
  await expect(builder).toHaveValue('H8 builder text of the owner.');
  await roles.getByRole('button', { name: 'Restore shipped text', ...exact }).click();
  await expect(builder).toHaveValue(shipped);
  await page.reload();
  await part(page, 'Roles').getByText('Builder', exact).click();
  await expect(builder).toHaveValue(shipped);

  // The lead's thread still answers after the restarts.
  await leadAction(page, project, 'Setup');
  await expect(page.getByRole('dialog', { name: /^Setup · / }).getByRole('region', { name: 'Instructions', ...exact })).toContainText(own);
});
