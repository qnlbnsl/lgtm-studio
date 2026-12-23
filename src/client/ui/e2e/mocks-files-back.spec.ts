import { createHash } from 'node:crypto';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { AgentService, ThreadItemKind } from '@lgtm/api/agents';
import { CheckoutKind, FileEntryKind, FileKind, FileService } from '@lgtm/api/checkouts';
import { FieldMatch, MockStatus, MockupService, ScreenKind } from '@lgtm/api/mockups';
import { expect, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

// The project's recorded mocks and the files of its lead's checkout.
function workspaceWithMocks() {
  const at = timestampFromMs(Date.now());
  const readme = new TextEncoder().encode('# Readme\n');
  return workspace({ services: [MockupService] })
    .set(AgentService.method.watchThread, [{ number: 1n, turn: 1n, threadRevision: 1n, kind: ThreadItemKind.AGENT, beganAt: at,
      content: { case: 'text', value: 'The design is ready for you.' }, references: [{ target: { case: 'taskId', value: 't18' } }] }])
    .set(MockupService.method.watchMockups, [{
      revision: 2, screens: [{ id: 'inbox', name: 'Inbox', kind: ScreenKind.PHONE, rev: 2, status: MockStatus.CHANGED, updatedAt: at }],
      changes: [{ id: 'inbox-change', screenId: 'inbox', fromRev: 1, toRev: 2, at, agentId: 'console-lead' }],
      fields: [{ entity: 'request', name: 'title', match: FieldMatch.MATCHES, sample: 'Review this change', screenIds: ['inbox'] },
        { entity: 'request', name: 'group', match: FieldMatch.DIFFERS, sample: 'Personal', screenIds: ['inbox'] }],
    }])
    .answer(FileService.method.listCheckouts, () => ({ checkouts: [{ ref: { place: { case: 'agentId', value: 'console-lead' } }, label: 'feature/console',
      kind: CheckoutKind.PROJECT, branch: 'feature/console', runnerId: 'studio', runnerName: 'Workstation', agentId: 'console-lead', online: true }] }))
    .answer(FileService.method.listFolder, () => ({ entries: ['README.md', 'Sidebar.tsx'].map((name) => ({ name, kind: FileEntryKind.FILE, size: BigInt(readme.length) })) }))
    .answer(FileService.method.readFile, () => ({ data: readme, more: false, details: { size: BigInt(readme.length), mediaType: 'text/plain',
      kind: FileKind.TEXT, sha256: createHash('sha256').update(readme).digest(), modifiedAt: at } }));
}

const test = studioTest(workspaceWithMocks);
test.use({ ignoreHTTPSErrors: true });
test.beforeEach(({}, info) => { test.skip(info.project.name !== 'desktop', 'The checks use the wide layout.'); });

/** Follows the task that the lead's message names, whose page has its own Back, and returns by it. */
async function leaveDesign(page: Page) {
  await page.locator('.mc-talk').getByRole('link', { name: /LS-A01-18/ }).click();
  await expect(page).toHaveURL(/tasks\/t18$/);
  await page.getByRole('button', { name: 'Back to Design' }).click();
}

test('Back returns to the open mock comparison', async ({ page, studio }) => {
  await openStudio(page, studio, '/p/console/design/changes');
  await page.getByText('Compare', { exact: true }).click();
  await expect(page.locator('.mk-cmprow')).toBeVisible();
  await leaveDesign(page);
  await expect(page.locator('.mk-cmprow')).toBeVisible();
});

test('Back returns to the chosen mock data filter', async ({ page, studio }) => {
  await openStudio(page, studio, '/p/console/design/data');
  const filter = page.getByRole('button', { name: /^Differs/ });
  await filter.click();
  await expect(filter).toHaveAttribute('aria-pressed', 'true');
  await leaveDesign(page);
  await expect(filter).toHaveAttribute('aria-pressed', 'true');
});

test('the browser goes Back through files picked in the wide tree', async ({ page, studio }) => {
  await openStudio(page, studio, '/p/console/files');
  const files = page.getByRole('tree');
  const file = (name: string) => files.getByRole('treeitem').filter({ hasText: name }).locator('button.fx-row').first();
  await file('README.md').click();
  await expect(page).toHaveURL(/f=README.md$/);
  await file('Sidebar.tsx').click();
  await expect(page).toHaveURL(/f=Sidebar.tsx$/);
  await page.goBack();
  await expect(page).toHaveURL(/#\/p\/console\/files\?f=README.md$/);
});

test('a link that opens after a reply still offers Back', async ({ page, studio }) => {
  await page.clock.install();
  await openStudio(page, studio);
  await goTo(page, '/p/console/center');
  const sprint = page.locator('.cc a.cc-row.sprint').first();
  await sprint.evaluate((link: HTMLAnchorElement) => {
    link.addEventListener('click', (event) => {
      event.preventDefault();
      setTimeout(() => { location.hash = link.hash; }, 1100);
    }, { once: true });
  });
  await sprint.click();
  await page.clock.fastForward(1200);
  await expect(page).toHaveURL(/#\/p\/console\/sprint\//);
  await page.locator('.tk-titlerow .back-btn').click();
  await expect(page).toHaveURL(/#\/p\/console\/center$/);
});

// A row such as an agent's row in Agents is a list item, not a link or a button, and it changes the address on a click.
test('a click on a row that is no link or button still offers Back', async ({ page, studio }) => {
  await openStudio(page, studio);
  await goTo(page, '/p/console/center');
  const tile = page.locator('.cc .cc-w').first();
  await expect(tile).toBeVisible();
  await expect(page.locator('.cc a.cc-row.sprint').first()).toBeAttached();
  await tile.evaluate((row: HTMLElement) => {
    const target = document.querySelector<HTMLAnchorElement>('.cc a.cc-row.sprint')!.hash;
    row.addEventListener('click', () => { location.hash = target; }, { once: true });
  });
  await tile.dispatchEvent('click');
  await expect(page).toHaveURL(/#\/p\/console\/sprint\//);
  await page.locator('.tk-titlerow .back-btn').click();
  await expect(page).toHaveURL(/#\/p\/console\/center$/);
});
