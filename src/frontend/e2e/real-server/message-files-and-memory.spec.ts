import { expect, test, type Page } from '@playwright/test';
import { exact, plan, signIn, text } from './support';

const memory = 'notes/MEMORY.md';
const removed = 'src/tracked';
const initial = 'Keep the first note.';
const edited = 'Keep the checked and edited note.';
const message = 'Review this memory file.';

async function createProject(page: Page): Promise<string> {
  const repository = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await repository.getByRole('link', { name: 'browser-repository', ...exact }).hover();
  await repository.getByRole('button', { name: 'New project in browser-repository', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('combobox', { name: 'Permission', ...exact }).selectOption({ label: 'Edit files without asking' });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill('Keep a repository memory.');
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  return /#\/p\/([^/?]+)/.exec(page.url())![1]!;
}

test('G9 and G10: the lead receives a file pointer and records a guarded memory edit', async ({ page, request }) => {
  await signIn(page);
  await plan(request, { turns: [
    [{ write: { path: memory, text: initial + '\n' } }, text('The first note is ready.')],
    [
      { write: { path: memory, text: edited + '\n' } },
      { tool: { id: 'memory-edit', title: 'Update repository memory', kind: 'edit', path: memory,
        output: `--- ${memory}\n+++ ${memory}\n@@ -1 +1 @@\n-${initial}\n+${edited}\n` } },
      text('The memory is updated.'),
    ],
  ] });
  const project = await createProject(page);
  await page.goto(`/#/p/${project}/conversation`);
  await expect(page.getByText('The first note is ready.', exact)).toBeVisible();

  const addFile = async (path: string) => {
    await page.getByRole('button', { name: 'Add a task or a file', ...exact }).click();
    await page.getByRole('textbox', { name: 'Search tasks, statements and files', ...exact }).fill(path);
    await page.getByRole('button', { name: path, ...exact }).click();
  };
  await addFile(memory);
  await addFile(removed);
  await page.getByRole('button', { name: `Remove ${removed}`, ...exact }).click();

  const beforeSend = page.locator('.composer .ctx .chip');
  await expect(beforeSend).toHaveCount(1);
  await expect(beforeSend).toContainText(memory);
  await page.getByRole('textbox', { name: 'Message', ...exact }).fill(message);
  await page.getByRole('button', { name: 'Send', ...exact }).click();
  await expect(page.getByText('The memory is updated.', exact)).toBeVisible();

  const sent = page.locator('.mine').filter({ hasText: message });
  await expect(sent.getByRole('link', { name: memory, ...exact })).toHaveAttribute('href', /[?&]f=notes%2FMEMORY\.md/);
  await expect(sent).not.toContainText(removed);
  const journal = await request.get('/.harness/record?name=journal');
  expect(journal.ok()).toBe(true);
  const prompt = (await journal.text()).split('\n').filter(Boolean).map((line) => JSON.parse(line))
    .filter((frame) => frame.method === 'session/prompt')
    .flatMap((frame) => frame.params.prompt)
    .find((block) => typeof block.text === 'string' && block.text.startsWith(message));
  expect(prompt?.text).toContain(`- File "${memory}"`);
  expect(prompt?.text).not.toContain(removed);

  const openEdit = async () => {
    await page.locator('summary').filter({ hasText: 'Update repository memory' }).click();
    await page.getByRole('button', { name: 'Open whole output', ...exact }).click();
    const output = page.getByRole('dialog', { name: 'Whole output', ...exact });
    await expect(output.locator('pre')).toContainText('+' + edited);
    return output.getByRole('link', { name: memory, ...exact });
  };
  await (await openEdit()).click();
  await expect(page).toHaveURL(/\/files\?.*f=notes%2FMEMORY\.md/);
  await expect(page.getByRole('region', { name: 'Open file', ...exact })).toContainText(edited);
  await page.goto(`/#/p/${project}/conversation`);
  await page.reload();
  await expect(sent.getByRole('link', { name: memory, ...exact })).toBeVisible();
  const savedEdit = await openEdit();
  await expect(savedEdit).toBeVisible();

  // The saved label survives even when the Files call can no longer open the path.
  await savedEdit.click();
  await page.getByRole('region', { name: 'Open file', ...exact }).getByRole('button', { name: 'More', ...exact }).click();
  await page.getByRole('menuitem', { name: 'Delete', ...exact }).click();
  await page.getByRole('dialog', { name: 'Delete MEMORY.md', ...exact }).getByRole('button', { name: 'Delete', ...exact }).click();
  await expect(page).toHaveURL(/\/files$/);
  await page.goto(`/#/p/${project}/conversation`);
  await page.reload();
  await expect(sent.locator('.tag').filter({ hasText: memory })).toBeVisible();
  await expect(sent.getByRole('link', { name: memory, ...exact })).toHaveCount(0);
});
