// A workspace on the real server: the owner makes it in Settings, starts a project from it, and the start of the
// project's lead receives the workspace's shared instructions.
import { expect, test } from '@playwright/test';
import { agentStart, newProject } from './agent-files';
import { exact, signIn } from './support';

const shared = 'Both halves of the shop follow one contract.';

test('a project from a workspace starts with its instructions', async ({ page, request }) => {
  await signIn(page);
  await page.goto('/#/settings?section=workspaces');
  await page.getByRole('button', { name: 'New workspace', ...exact }).click();
  const make = page.getByRole('dialog', { name: 'New workspace', ...exact });
  await make.getByRole('textbox', { name: 'Name', ...exact }).fill('Shop');
  await make.getByRole('checkbox', { name: 'browser-repository', ...exact }).check();
  await make.getByRole('textbox', { name: 'Shared instructions', ...exact }).fill(shared);
  await make.getByRole('button', { name: 'Create workspace', ...exact }).click();
  await expect(make).toHaveCount(0);

  await page.getByRole('group', { name: 'Shop', ...exact }).getByRole('button', { name: 'New project', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await expect(dialog.getByRole('combobox', { name: 'Repository', ...exact }).locator('option')).toHaveText(['browser-repository']);
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Follow the shared contract.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  const project = /#\/p\/([^/?]+)/.exec(page.url())![1]!;
  expect((await agentStart(request, { project })).systemPrompt).toContain(shared);

  // A project outside the workspace starts without them.
  const plain = await newProject(page, 'Work without a workspace.');
  expect((await agentStart(request, { project: plain })).systemPrompt).not.toContain(shared);
});
