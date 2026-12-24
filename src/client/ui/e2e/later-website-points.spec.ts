// Later points of the website from the triage of 2026-12-01 (fixer s1-fix-web5).
//
// - Issue 1551: an agent's context and an account's usage each turn amber at one share on every screen;
//   the search of projects and agents finds Usage, Workflows and teams; the terminal keeps Control and B.
// - Issue 1556: a shell block in another agent's thread can be pasted into the terminal.
// - Issue 1616: a move chosen in the search by the keyboard offers Back, and Back returns a view to where it was scrolled.
//
// Each case runs on the seeded workspace of a test server. rest-gap-views.spec.ts checks that the Screens sheet of a
// design loads a live copy only of the opened frame (issue 616).
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService, ThreadItemKind } from '@lgtm/api/agents';
import { SettingsService } from '@lgtm/api/settings';
import { SignInService } from '@lgtm/api/signins';
import { TerminalService, TerminalState } from '@lgtm/api/terminals';
import { UsageService } from '@lgtm/api/usage';
import { expect, type Page } from '@playwright/test';
import { untilAborted } from './support/final-gaps-pages';
import { goTo, openStudio, studioTest, type StudioServer, type StudioSite } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const exact = { exact: true };

/** Turns terminals on and answers their calls, so that a test reads what the page opened and wrote. */
function serveTerminals(server: StudioServer) {
  server.set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: true, phoneOfferDismissed: true, terminalsEnabled: true } }]);
  server.set(TerminalService.method.watchTerminals, []);
  server.answer(TerminalService.method.openTerminal, ({ name, place }) => {
    const terminal = { id: 'term-1', name, place, runnerId: 'studio', folderLabel: 'feature/console', state: TerminalState.OPEN, openedAt: timestampFromMs(Date.now()) };
    server.save(TerminalService.method.watchTerminals, terminal);
    return { terminal };
  });
  server.answer(TerminalService.method.writeTerminal, () => ({}));
  server.answer(TerminalService.method.resizeTerminal, () => ({}));
  server.answer(TerminalService.method.reportTerminalView, () => ({}));
  server.use((router) => {
    router.rpc(TerminalService.method.attachTerminal, async function* (_, { signal }) {
      yield { change: { case: 'attached', value: { attachId: 'attach-1', holdsInput: true, oldestOffset: 0n } } };
      await untilAborted(signal);
    });
    return [TerminalService.method.attachTerminal];
  });
}

// A call is answered only when it was set before the server started, so the terminal and usage calls are set here.
const laterTest = studioTest(() => {
  const server = workspace({ services: [TerminalService] });
  serveTerminals(server);
  server.answer(UsageService.method.getUsage, () => ({}));
  return server;
});
laterTest.use({ ignoreHTTPSErrors: true });
laterTest.beforeEach(({}, info) => laterTest.skip(info.project.name !== 'desktop', 'The cases measure the wide layout.'));

async function navigate(page: Page, path: string) {
  await goTo(page, path);
  await page.evaluate(() => new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done()))));
}

const openPanel = (page: Page, agent: string) => page.evaluate((id) => window.lgtm.act.openSidePanel(id), agent);

/** What the page wrote to the terminal, in order. */
const typed = ({ server }: StudioSite) => server.callsOf(TerminalService.method.writeTerminal)
  .map((call) => new TextDecoder().decode((call.request as { data: Uint8Array }).data)).join('');

laterTest('an agent\'s context turns amber at one share in the message box, and on the agent\'s page', async ({ page, studio }) => {
  const setContext = (id: string, percent: number) => studio.server.change(AgentService.method.watchAgents, id,
    { context: { usedTokens: BigInt(percent * 10), windowTokens: 1000n } });
  // The project lead's message box shows its share of the context.
  await openStudio(page, studio, '/p/console/board');
  await openPanel(page, 'console-lead');
  const box = page.locator('.ctxuse');
  setContext('console-lead', 75);
  await expect(box).toHaveText('75%');
  await expect(box).not.toHaveClass(/warn-text/);
  setContext('console-lead', 85);
  await expect(box).toHaveText('85%');
  await expect(box).toHaveClass(/warn-text/);

  // Builder 1 has no message box; its page shows the share.
  await navigate(page, '/p/console/conversation/threads-b1');
  const facts = page.locator('.agp-facts .num').filter({ hasText: 'context' });
  setContext('threads-b1', 75);
  await expect(facts).toHaveText('75% context');
  await expect(facts, 'The page does not warn below the share of the message box.').not.toHaveClass(/warn-text/);
  setContext('threads-b1', 85);
  await expect(facts).toHaveText('85% context');
  await expect(facts).toHaveClass(/warn-text/);
});

laterTest('the Command center of a project shows its tokens, and an account\'s usage turns amber at the share of the server\'s warning on the Harnesses page', async ({ page, studio }) => {
  let tokens = 3_000_000n;
  studio.server.answer(UsageService.method.getUsage, () => ({ periodTotal: { tokens }, parentTotal: { tokens } }));
  await openStudio(page, studio, '/p/console/center');
  const usage = page.getByRole('region', { name: 'Usage by project', ...exact });

  // Filtered, the widget counts the project alone.
  await expect(usage).toContainText('3.0M');
  await expect(usage.getByRole('link', { name: 'Agent console', ...exact })).toBeVisible();
  await expect(usage.getByRole('link', { name: 'Standing permission rules', ...exact })).toHaveCount(0);
  tokens = 500_000n;
  await navigate(page, '/home');
  await navigate(page, '/p/console/center');
  await expect(usage).toContainText('500K');

  const setUsage = (percent: number) => {
    for (const id of ['claude-work', 'codex-work']) {
      studio.server.change(SignInService.method.watchSignIns, id, { limits: [{ key: 'five_hour', windowMinutes: 300,
        usedBasisPoints: percent * 100, observedAt: timestampFromMs(Date.now()), resetsAt: timestampFromMs(Date.now() + 3_600_000) }] });
    }
  };
  setUsage(90);
  await navigate(page, '/harnesses');
  const meter = page.locator('.c-use .svc-meter .progress i').first();
  await expect(meter).toBeAttached();
  await expect(meter).toHaveClass(/warn/);
  setUsage(85);
  await expect(meter, 'The Harnesses page does not warn at 85 percent.').not.toHaveClass(/warn/);
});

laterTest('the search of projects and agents finds Usage and a team', async ({ page, studio }) => {
  await openStudio(page, studio);
  const dialog = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  const search = async (text: string) => {
    if (await dialog.isVisible()) await page.keyboard.press('Escape');
    await page.keyboard.press('Control+k');
    await dialog.getByRole('textbox').fill(text);
    return dialog.getByRole('option');
  };
  await expect((await search('Usage')).filter({ hasText: /Page$/ }).filter({ hasText: 'Usage' })).toHaveCount(1);
  const team = (await search('Threads')).filter({ hasText: /Team$/ }).filter({ hasText: 'Agent console' });
  await expect(team).toHaveCount(1);
  await team.click();
  await expect(page).toHaveURL(/#\/p\/console\/team\/console-threads$/);
});

laterTest('the search of projects and agents finds the Workflows page that the sidebar links', async ({ page, studio }) => {
  await openStudio(page, studio);
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  await dialog.getByRole('textbox').fill('Workflows');
  await expect(dialog.getByRole('option').filter({ hasText: /Page$/ }).filter({ hasText: 'Workflows' })).toHaveCount(1);
});

laterTest('the terminal keeps Control and B, and the sidebar stays as it is', async ({ page, studio }) => {
  studio.server.set(TerminalService.method.watchTerminals, [{ id: 'term-1', name: 'Terminal 1', place: { place: { case: 'projectId', value: 'console' } },
    runnerId: 'studio', folderLabel: 'feature/console', state: TerminalState.OPEN, openedAt: timestampFromMs(Date.now()) }]);
  await openStudio(page, studio, '/p/console/board');
  const folded = () => page.evaluate(() => window.lgtm.store.state.prefs.sidebarFolded);
  await page.keyboard.press('Control+Backquote');
  const screen = page.locator('.term-host:not([hidden]) .xterm');
  await screen.click();
  await page.keyboard.type('git status');
  await page.keyboard.press('Control+b');
  expect(await folded(), 'Control and B in the terminal does not fold the sidebar.').toBeFalsy();
  await page.keyboard.type('X');
  // The shell receives Control and B as its own control character.
  await expect.poll(() => typed(studio)).toBe('git status\x02X');
  // Outside the terminal the shortcut still folds the sidebar.
  await page.evaluate(() => (document.activeElement as HTMLElement).blur());
  await page.keyboard.press('Control+b');
  await expect.poll(folded).toBe(true);
});

laterTest('a shell block in another agent\'s thread pastes into the terminal', async ({ page, studio }) => {
  studio.server.set(AgentService.method.watchThread, [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT,
    content: { case: 'text', value: 'Run this:\n\n```sh\npnpm test thread\n```' } }]);
  await openStudio(page, studio, '/p/console/conversation/threads-b1');
  const paste = page.getByRole('button', { name: 'Paste in terminal', ...exact });
  await expect(paste).toHaveCount(1);
  await paste.click();
  await expect.poll(() => typed(studio)).toBe('pnpm test thread');
});

laterTest('a move chosen in the search by the keyboard offers Back', async ({ page, studio }) => {
  await openStudio(page, studio, '/p/console/git');
  await page.keyboard.press('Control+k');
  const dialog = page.getByRole('dialog', { name: 'Find project or agent', ...exact });
  await dialog.getByRole('textbox').fill('Threads console');
  await expect(dialog.getByRole('option').first()).toContainText('Threads');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/#\/p\/console\/team\/console-threads$/);
  const back = page.getByRole('button', { name: 'Back to Git', ...exact });
  await expect(back).toBeVisible();
  await back.click();
  await expect(page).toHaveURL(/#\/p\/console\/git$/);
});

laterTest('Back returns a view to where it was scrolled', async ({ page, studio }) => {
  await page.setViewportSize({ width: 1440, height: 700 });
  await openStudio(page, studio, '/p/console/status');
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
