import { CheckoutKind, FileService } from '@lgtm/api/checkouts';
import { expect, type Page } from '@playwright/test';
import { goTo, openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const test = studioTest(() => workspace().answer(FileService.method.listCheckouts, () => ({ checkouts: [{
  ref: { place: { case: 'agentId', value: 'console-lead' } }, label: 'feature/console', kind: CheckoutKind.PROJECT, branch: 'feature/console',
  runnerId: 'studio', runnerName: 'Workstation', agentId: 'console-lead', online: true,
}] })));
test.use({ ignoreHTTPSErrors: true });

async function machines(page: Page) {
  await goTo(page, '/machines');
  await expect(page.locator('.svc-machines tbody tr').first()).toBeVisible();
  await page.evaluate(() => document.fonts.ready.then(() => {}));
}

function contrastBetween(page: Page, theme: string) {
  return page.evaluate((theme) => {
    document.documentElement.dataset.theme = theme;
    const luminance = (color: string) => {
      const canvas = document.createElement('canvas');
      canvas.width = canvas.height = 1;
      const context = canvas.getContext('2d')!;
      context.fillStyle = color;
      context.fillRect(0, 0, 1, 1);
      const channels = context.getImageData(0, 0, 1, 1).data;
      const linear = (byte: number) => {
        const value = byte / 255;
        return value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4;
      };
      return 0.2126 * linear(channels[0]!) + 0.7152 * linear(channels[1]!) + 0.0722 * linear(channels[2]!);
    };
    const ratio = (first: string, second: string) => {
      const a = luminance(first);
      const b = luminance(second);
      return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
    };
    const tokens = getComputedStyle(document.documentElement);
    const track = document.querySelector('.svc-machines .progress')!;
    const edge = tokens.getPropertyValue('--color-line-strong');
    const trackStyle = getComputedStyle(track);
    const trackEdge = parseFloat(trackStyle.borderTopWidth) > 0 ? trackStyle.borderTopColor : trackStyle.backgroundColor;
    const surface = getComputedStyle(track.closest('.table-wrap')!).backgroundColor;
    return {
      edge: Math.min(...['surface', 'raised', 'bg', 'sunken', 'sidebar'].map((surface) =>
        ratio(edge, tokens.getPropertyValue('--color-' + surface)))),
      track: ratio(trackEdge, surface),
    };
  }, theme);
}

for (const theme of ['light', 'dark']) {
  test(`control edges and meter tracks have 3 to 1 contrast in the ${theme} theme`, async ({ page, studio }, info) => {
    test.skip(info.project.name === 'phone', 'The machine meters are shown on desktop.');
    await openStudio(page, studio);
    await machines(page);
    const contrast = await contrastBetween(page, theme);
    expect.soft(contrast.edge, 'Control edge against the surrounding surfaces').toBeGreaterThanOrEqual(3);
    expect.soft(contrast.track, 'An empty meter track against the table surface').toBeGreaterThanOrEqual(3);
  });
}

test('the Machines table fits in Settings at 1440 by 900 pixels', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'This check measures the 1440 by 900 viewport.');
  await openStudio(page, studio);
  await machines(page);
  const table = page.locator('.svc-settings .svc-machines');
  await expect(table.getByRole('columnheader', { name: 'Memory', exact: true })).toBeVisible();
  const wrap = table.locator('..');
  expect(await wrap.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  const actions = table.getByRole('button', { name: /^Actions for / }).first();
  const [frame, end] = await Promise.all([wrap.boundingBox(), actions.boundingBox()]);
  expect(end!.x + end!.width).toBeLessThanOrEqual(frame!.x + frame!.width);
});

test('increased text spacing preserves sidebar, project view, and worktree labels', async ({ page, studio }, info) => {
  test.skip(info.project.name === 'phone', 'This check measures the sidebar beside the project view.');
  await openStudio(page, studio, '/p/console/files');
  await expect(page.locator('.fx-where .fx-mach')).toContainText('Workstation');
  await page.addStyleTag({ content: `
    * { line-height: 1.5 !important; letter-spacing: .12em !important; word-spacing: .16em !important; }
    p { margin-bottom: 2em !important; }
  ` });
  const labels = page.locator('.sidebar .tree-row .label, .sidebar .nav-item .truncate, nav.tabrow .tab, .fx-where .fx-mach span');
  const clipped = await labels.evaluateAll((elements) => elements.filter((el) =>
    el.getClientRects().length > 0 && (el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1))
    .map((el) => el.textContent?.trim()));
  expect(clipped).toEqual([]);
});

