import { createHash } from 'node:crypto';
import { timestampFromMs } from '@bufbuild/protobuf/wkt';
import { ActionRole, ActionService, RunState } from '@lgtm/api/actions';
import { CheckoutKind, FileEntryKind, FileKind, FileService, GitService } from '@lgtm/api/checkouts';
import { FieldMatch, MockStatus, MockupService, ScreenKind } from '@lgtm/api/mockups';
import { ReviewRoundMode, ReviewSeriesKind, ReviewSeriesState, WorkService } from '@lgtm/api/work';
import { expect } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

// The workspace with a review series, a failed run, a recorded screen and a changed checkout, so each tool draws its parts.
function workspaceWithTools() {
  const at = timestampFromMs(Date.now());
  const readme = new TextEncoder().encode('# Readme\n');
  return workspace({ services: [ActionService, MockupService, GitService] })
    .set(WorkService.method.watchReviews, [{ id: 'series', projectId: 'console', sprintId: 'sp2', kind: ReviewSeriesKind.PRODUCT, state: ReviewSeriesState.OPEN,
      rounds: [{ number: 1, mode: ReviewRoundMode.FULL, openedAt: at, findings: [] }] }])
    .set(ActionService.method.watchActionRuns, [{ id: 'run', path: '.github/workflows/check.yml', name: 'Check', state: RunState.FAILED, role: ActionRole.CHECK,
      branch: 'feature/console', runnerId: 'studio', createdAt: at, endedAt: at }])
    .set(MockupService.method.watchDesignFile, [{ exists: false }])
    .set(MockupService.method.watchMockups, [{ revision: 1, screens: [{ id: 'request', name: 'Request', kind: ScreenKind.PHONE, rev: 1, status: MockStatus.DRAFT, updatedAt: at }],
      fields: [{ entity: 'request', name: 'title', match: FieldMatch.MATCHES, sample: 'Review this change', screenIds: ['request'] }] }])
    .answer(ActionService.method.listActions, () => ({ actions: [{ path: '.github/workflows/check.yml', name: 'Check' }] }))
    .answer(FileService.method.listCheckouts, () => ({ checkouts: [{ ref: { place: { case: 'agentId', value: 'console-lead' } }, label: 'feature/console',
      kind: CheckoutKind.PROJECT, branch: 'feature/console', runnerId: 'studio', runnerName: 'Workstation', agentId: 'console-lead', online: true }] }))
    .answer(FileService.method.listFolder, () => ({ entries: [{ name: 'README.md', kind: FileEntryKind.FILE, size: BigInt(readme.length) }] }))
    .answer(FileService.method.readFile, () => ({ data: readme, more: false, details: { size: BigInt(readme.length), mediaType: 'text/markdown',
      kind: FileKind.TEXT, sha256: createHash('sha256').update(readme).digest(), modifiedAt: at } }))
    .answer(GitService.method.getGitStatus, () => ({ status: { branch: 'feature/console', head: 'a'.repeat(40),
      changes: [{ path: 'README.md', index: 'M', worktree: ' ', added: 1, deleted: 0 }] } }))
    .answer(GitService.method.listCommits, () => ({ commits: [] }))
    .answer(GitService.method.getGitDiff, () => ({ patch: '@@ -1 +1 @@\n-# Read\n+# Readme\n' }));
}

const test = studioTest(workspaceWithTools);
test.use({ ignoreHTTPSErrors: true });

test('project tools fit a phone or a narrow pane beside the conversation', async ({ page, studio }, info) => {
  const phone = info.project.name === 'phone';
  await page.setViewportSize({ width: phone ? 320 : 1101, height: 720 });
  await openStudio(page, studio);

  // The lanes, file contents, diffs and logs have their own scroll areas. The controls must stay in the pane.
  const visit = async (path: string, ...selectors: string[]) => {
    await goTo(page, '/' + path);
    const pane = page.locator('.mc-pane');
    for (const selector of selectors) {
      const area = pane.locator(selector).first();
      await expect(area).toBeVisible();
      await expect.poll(() => area.evaluate((el) => el.scrollWidth - el.clientWidth), path + ' ' + selector).toBeLessThanOrEqual(1);
    }
    await expect.poll(() => pane.locator(':scope > .view-body').evaluate((el) => el.scrollWidth - el.clientWidth), path).toBeLessThanOrEqual(1);
  };
  await visit('p/console/board', '.board-bar', '.status-link');
  if (!phone) await expect(page.locator('.mc-talk')).toBeVisible();
  await visit('p/console/message-board', '.mb-stream', '.mb-filters', '.board-composer .tools-row');
  await expect(page.locator('.board-composer .send')).toBeInViewport({ ratio: 1 });
  await expect(page.locator('.mb-list')).toBeHidden();
  expect(await page.locator('.mb-stream').evaluate((el) => el.parentElement!.clientWidth - el.clientWidth)).toBeLessThanOrEqual(1);
  await visit('p/console/status', '.wf-strip', '.wf-body');
  await visit('p/console/status/review', '.wf-rounds');
  await visit('p/console/actions', '.wf-runlist', '.wf-runhead');
  await visit('p/console/design/data', '.wf-bar');
  await visit('p/console/design/file', '.page .row');
  await visit('p/console/design/screen/request', '.mk-stagebar');
  await visit('p/console/git', '.git-bar', '.git-pick', '.git-commit');
  await visit('p/console/files?f=README.md', '.fx-head');
  await visit('r/lgtm/center', '.cc-project');
  // The line with the project's name, branch and state stays short. The agents' activity stands under it.
  const first = page.locator('.mc-pane .cc-project > .cc-row').first();
  expect(await first.evaluate((row) => row.getBoundingClientRect().height)).toBeLessThan(100);
});
