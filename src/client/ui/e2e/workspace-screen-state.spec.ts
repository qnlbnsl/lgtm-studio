import { createHash } from 'node:crypto';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { CheckoutKind, FileKind, FileService } from '@lgtm/api/checkouts';
import { SettingsService } from '@lgtm/api/settings';
import { TerminalService, TerminalState } from '@lgtm/api/terminals';
import { expect } from '@playwright/test';
import { observeRepositorySession } from './support/repository-server';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

declare global {
  interface Window {
    pendingScreenCopy?: () => void;
  }
}

const readme = new TextEncoder().encode('# Readme\n');

// The lead's checkout with one file, and one open terminal of the project, with terminals turned on.
function workspaceWithFiles() {
  const server = workspace()
    .set(SettingsService.method.watchServiceSettings, [{ settings: { revision: 1n, firstRunDone: true, phoneOfferDismissed: true, terminalsEnabled: true },
      effectivePublicAddress: 'https://127.0.0.1:8787' }])
    .set(TerminalService.method.watchTerminals, [{ id: 'screen-term', name: 'Shell', place: { place: { case: 'projectId', value: 'console' } },
      runnerId: 'studio', folderLabel: 'feature/console', state: TerminalState.OPEN, openedAt: timestampFromMs(Date.now()) }])
    .answer(FileService.method.listCheckouts, () => ({ checkouts: [{ ref: { place: { case: 'agentId', value: 'console-lead' } }, label: 'feature/console',
      kind: CheckoutKind.PROJECT, branch: 'feature/console', runnerId: 'studio', runnerName: 'Workstation', agentId: 'console-lead', online: true }] }))
    .answer(FileService.method.listFolder, () => ({ entries: [] }))
    .answer(FileService.method.readFile, () => ({ data: readme, more: false, details: { size: BigInt(readme.length), mediaType: 'text/markdown',
      kind: FileKind.TEXT, sha256: createHash('sha256').update(readme).digest(), modifiedAt: timestampFromMs(Date.now()) } }));
  return server.use((router) => {
    router.rpc(TerminalService.method.attachTerminal, async function* (_, { signal }) {
      yield { change: { case: 'attached' as const, value: { attachId: 'screen-attach', holdsInput: true, oldestOffset: 0n } } };
      yield { change: { case: 'output' as const, value: { offset: 0n, data: new TextEncoder().encode('shell $ ') } } };
      await new Promise<void>((done) => signal.addEventListener('abort', () => done(), { once: true }));
    });
    return [TerminalService.method.attachTerminal];
  });
}

const test = studioTest(workspaceWithFiles);
test.use({ ignoreHTTPSErrors: true });

test('a new workspace has its own file drafts and ignores the old clipboard reply', async ({ page, studio }, info) => {
  test.skip(info.project.name !== 'desktop', 'The wide layout keeps Files and Terminal together.');
  await observeRepositorySession(page, [studio.origin, studio.address]);
  await page.addInitScript(() => {
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: () => new Promise<void>((done) => { window.pendingScreenCopy = done; }) },
    });
  });
  await openStudio(page, studio);
  // The session observer installs a clock; the editor mounts when it runs.
  await page.clock.resume();
  await goTo(page, '/p/console/files?f=README.md');
  const editor = page.locator('.cm-content');
  await expect(editor).toBeEditable();
  const draft = 'Unsaved text from the departing workspace';
  await editor.fill(draft);
  await expect(editor).toHaveText(draft);

  await page.getByRole('button', { name: /^Terminal/ }).first().click();
  await page.getByRole('button', { name: 'Session actions' }).click();
  await page.getByRole('menuitem', { name: 'Copy all output' }).click();
  await expect.poll(() => page.evaluate(() => Boolean(window.pendingScreenCopy))).toBe(true);
  await page.evaluate(() => window.repositorySessionProbe.bridge!.remount());
  await expect(editor).toBeEditable();
  await page.evaluate(async () => {
    window.pendingScreenCopy!();
    await new Promise<void>((done) => requestAnimationFrame(() => requestAnimationFrame(() => done())));
  });
  expect.soft(await page.getByText('Copied the session output', { exact: true }).count()).toBe(0);
  await expect(editor).not.toHaveText(draft);
});
