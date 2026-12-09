// The shared fixture of the browser checks of agent files against the real Go server (stage 2, part 10, checks H1 to H8,
// H13 to H15, H17 and H18; items P5 and P8 of docs/specs/2026-12-04-final-gaps-design.md). The test
// deploy/test/realserver makes every start report its harness folder, and serves the report and the start's opening
// request under /.harness/agent-start (deploy/test/realserver/agent_files_test.go).
import { expect, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import { exact } from './support';

/** One regular file of the harness folder, as the stand-in saw it when its session opened. */
export interface FileSeen { path: string; mode: number; size: number; sha256: string; text?: string }

/** What the stand-in of a start reported when its session opened. */
export interface FilesReport {
  method: string; folder: string; files: FileSeen[]; environment: string[]; setting_sources: string[]; hooks: string[];
}

/** The newest start of an agent: its identifier, the agent's number of starts, the report, and the opening request. */
export interface AgentStart { start: string; starts: number; report: FilesReport; method: string; systemPrompt: string }

/**
 * Waits for the newest start of an agent, or of a project's lead, whose session opened after the agent's first `after`
 * starts, and returns it.
 */
export async function agentStart(request: APIRequestContext, who: { agent?: string; project?: string }, after = 0): Promise<AgentStart> {
  const query = who.agent ? `agent=${encodeURIComponent(who.agent)}` : `project=${encodeURIComponent(who.project!)}`;
  let found: AgentStart | undefined;
  await expect.poll(async () => {
    const reply = await request.get(`/.harness/agent-start?${query}`);
    if (reply.status() !== 200) return false;
    found = await reply.json() as AgentStart;
    return found.starts > after;
  }, { message: `start ${after + 1} of ${query}`, timeout: 60_000 }).toBe(true);
  return found!;
}

/** The file of a start's harness folder at path. */
export const seen = (start: AgentStart, path: string): FileSeen | undefined => start.report.files.find((file) => file.path === path);

/** Commits a file at the root of the repository's checkout, so that the next agent's checkout holds it. */
export async function commitRepositoryFile(request: APIRequestContext, name: string, text: string): Promise<void> {
  const reply = await request.post(`/.harness/repository-file?name=${encodeURIComponent(name)}`, { data: text, headers: { 'Content-Type': 'text/plain' } });
  expect(reply.status(), await reply.text()).toBe(204);
}

/** Creates a project of the disposable repository through New project and returns its identifier. */
export async function newProject(page: Page, goal: string): Promise<string> {
  await page.goto('/#/home');
  const navigation = page.getByRole('button', { name: 'Open navigation', ...exact });
  if (await navigation.isVisible()) await navigation.click();
  const tree = page.getByRole('navigation', { name: 'Repositories', ...exact });
  await tree.getByRole('link', { name: 'browser-repository', ...exact }).hover();
  await tree.getByRole('button', { name: 'New project in browser-repository', ...exact }).click();
  const dialog = page.getByRole('dialog', { name: 'New project', ...exact });
  await dialog.getByRole('combobox', { name: 'Permission', ...exact }).selectOption({ label: 'Edit files without asking' });
  await dialog.getByRole('textbox', { name: 'Goal', ...exact }).fill(goal);
  await dialog.getByRole('button', { name: 'Create project', ...exact }).click();
  await expect(page).toHaveURL(/#\/p\/[^/]+\//);
  if (await page.locator('.drawer-open').count()) {
    await page.locator('.drawer-scrim').click({ position: { x: page.viewportSize()!.width - 1, y: 500 } });
  }
  return /#\/p\/([^/?]+)/.exec(page.url())![1]!;
}

/** A part of the page Agent files, such as Guardrail text or Claude Code settings. */
export const part = (page: Page, title: string): Locator => page.getByRole('region', { name: title, ...exact });

/** Saves the guardrail text of the open level, with a mode when the level has one. */
export async function saveText(page: Page, text: string, mode?: string): Promise<void> {
  if (mode) await page.getByRole('combobox', { name: 'Mode of Guardrail text', ...exact }).selectOption({ label: mode });
  await page.getByRole('textbox', { name: 'Guardrail text', ...exact }).fill(text);
  await part(page, 'Guardrail text').getByRole('button', { name: 'Save', ...exact }).click();
  await expect(part(page, 'Guardrail text').getByRole('status')).toHaveText('Saved');
}

/** Saves the document of a harness on the open level. */
export async function saveDocument(page: Page, title: string, text: string, mode?: string): Promise<void> {
  const region = part(page, title);
  if (mode) await page.getByRole('combobox', { name: `Mode of ${title}`, ...exact }).selectOption({ label: mode });
  await region.getByRole('textbox', { name: title, ...exact }).fill(text);
  await expect(region.getByRole('alert')).toHaveCount(0);
  await region.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(region.getByRole('status')).toHaveText('Saved');
}

/** Adds a skill on the open level with its SKILL.md and files, and waits until the level lists it. */
export async function addSkill(page: Page, name: string, text: string,
  files: { name: string; text: string; program?: boolean }[] = []): Promise<void> {
  const skills = part(page, 'Skills');
  await skills.getByRole('textbox', { name: 'Skill name', ...exact }).fill(name);
  await skills.getByRole('button', { name: 'Add skill', ...exact }).click();
  const editor = skills.getByRole('group', { name: `Skill ${name}`, ...exact });
  await editor.getByRole('textbox', { name: 'SKILL.md', ...exact }).fill(text);
  if (files.length) {
    await editor.getByLabel(`Add files to ${name}`, exact).setInputFiles(files.map((file) => ({
      name: file.name, mimeType: 'text/plain', buffer: Buffer.from(file.text),
    })));
    for (const file of files.filter((f) => f.program)) {
      await editor.getByRole('checkbox', { name: `${file.name} is a program`, ...exact }).check();
    }
  }
  await editor.getByRole('button', { name: 'Save', ...exact }).click();
  await expect(skills.locator('summary').filter({ hasText: new RegExp(`^${name}`) })).toBeVisible();
}

/** The SKILL.md of a skill with its front matter. */
export const skillText = (name: string, body: string): string =>
  `---\nname: ${name}\ndescription: The skill ${name} of the browser checks.\n---\n${body}\n`;

/** Opens the menu of the project lead in its thread and chooses an entry. */
export async function leadAction(page: Page, project: string, entry: string): Promise<void> {
  await page.goto(`/#/p/${project}/conversation`);
  await page.getByRole('button', { name: 'Agent actions', ...exact }).first().click();
  await page.getByRole('menuitem', { name: entry, ...exact }).click();
}

/** Opens the Setup of the project lead's newest start. */
export async function openSetup(page: Page, project: string): Promise<Locator> {
  await leadAction(page, project, 'Setup');
  const dialog = page.getByRole('dialog', { name: /^Setup · / });
  await expect(dialog).toBeVisible();
  return dialog;
}

/** Stops the project lead and waits until its thread says that it stopped. */
export async function stopLead(page: Page, project: string): Promise<void> {
  await leadAction(page, project, 'Stop agent');
  await expect(page.getByText('The agent stopped.', exact)).toBeVisible();
}

/** Stops the project lead and resumes it from its thread, and returns its next start. */
export async function restartLead(page: Page, request: APIRequestContext, project: string, before: AgentStart): Promise<AgentStart> {
  await stopLead(page, project);
  await page.getByRole('button', { name: 'Resume', ...exact }).click();
  return agentStart(request, { project }, before.starts);
}

/** Closes the open dialog of the page Agent files or of Setup with its button Done. */
export async function done(page: Page): Promise<void> {
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Done', ...exact }).click();
  await expect(dialog).toHaveCount(0);
}
