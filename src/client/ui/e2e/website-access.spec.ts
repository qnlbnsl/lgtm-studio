import { expect, type Page } from '@playwright/test';
import { serveWebsite, test } from './support/repository-server';

const sample = test.extend<{ site: string }>({
  site: async ({ page, website }, use) => {
    const web = await serveWebsite(website);
    try {
      await page.goto(web.origin + '/?sample=1#/home');
      await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
      await use(web.origin);
    } finally {
      await web.stop();
    }
  },
});

async function machines(page: Page) {
  await page.evaluate(() => { location.hash = '/machines'; });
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
  sample(`control edges and meter tracks have 3 to 1 contrast in the ${theme} theme`, async ({ page, site }, info) => {
    sample.skip(info.project.name === 'phone', 'The machine meters are shown on desktop.');
    await machines(page);
    const contrast = await contrastBetween(page, theme);
    expect.soft(contrast.edge, 'Control edge against the surrounding surfaces').toBeGreaterThanOrEqual(3);
    expect.soft(contrast.track, 'An empty meter track against the table surface').toBeGreaterThanOrEqual(3);
  });
}

sample('the Machines table fits in Settings at 1440 by 900 pixels', async ({ page, site }, info) => {
  sample.skip(info.project.name === 'phone', 'This check measures the 1440 by 900 viewport.');
  await machines(page);
  const table = page.locator('.svc-settings .svc-machines');
  await expect(table.getByRole('columnheader', { name: 'Memory', exact: true })).toBeVisible();
  const wrap = table.locator('..');
  expect(await wrap.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0);
  const actions = table.getByRole('button', { name: /^Actions for / }).first();
  const [frame, end] = await Promise.all([wrap.boundingBox(), actions.boundingBox()]);
  expect(end!.x + end!.width).toBeLessThanOrEqual(frame!.x + frame!.width);
});

sample('the model for every kind of work has a visible label', async ({ page, site }) => {
  await page.evaluate(() => { location.hash = '/p/console/settings/agents'; });
  const field = page.getByRole('combobox', { name: 'A model for every kind of work', exact: true });
  await expect(field).toBeVisible();
  await expect(page.locator('label[for="ps-all"]')).toBeVisible();
  await expect(page.locator('label[for="ps-all"]')).toHaveText('A model for every kind of work');
});

sample('increased text spacing preserves sidebar, project view, and worktree labels', async ({ page, site }, info) => {
  sample.skip(info.project.name === 'phone', 'This check measures the sidebar beside the project view.');
  await page.evaluate(() => { location.hash = '/p/console/files'; });
  await expect(page.locator('.fx-where [title]').last()).toBeVisible();
  await page.addStyleTag({ content: `
    * { line-height: 1.5 !important; letter-spacing: .12em !important; word-spacing: .16em !important; }
    p { margin-bottom: 2em !important; }
  ` });
  const labels = page.locator('.sidebar .tree-row .label, .sidebar .nav-item .truncate, nav.tabrow .tab, .fx-where .fx-mach [title]');
  const clipped = await labels.evaluateAll((elements) => elements.filter((el) =>
    el.getClientRects().length > 0 && (el.scrollWidth > el.clientWidth + 1 || el.scrollHeight > el.clientHeight + 1))
    .map((el) => el.textContent?.trim()));
  expect(clipped).toEqual([]);
});

sample('the sample plan serves its stylesheet and fonts from the website', async ({ page, site }) => {
  await page.evaluate(() => { location.hash = '/p/console/sprint/sp1'; });
  await page.getByRole('tab', { name: 'Plan', exact: true }).click();
  const frame = page.frameLocator('.tk-frame');
  const html = frame.locator('html');
  await expect(html).toHaveCSS('background-color', 'rgb(247, 249, 245)');
  await expect.poll(() => html.evaluate(async () => {
    await document.fonts.load('13px Inter');
    return [...document.fonts].some((font) => font.family === 'Inter' && font.status === 'loaded');
  })).toBe(true);
});

sample('the sample plan opens the task section and tracks theme changes inside an opaque frame', async ({ page, site }) => {
  await page.evaluate(() => { location.hash = '/p/console/sprint/sp7/tasks'; });
  await page.getByRole('button', { name: /Show LS-A01-28 in the plan/ }).click();
  const plan = page.frameLocator('.tk-frame');
  const target = plan.locator('h2:target');
  await expect(target).toHaveText('Pages with their own cases');
  await page.locator('.tk-frame').evaluate((node: HTMLIFrameElement) => {
    node.setAttribute('sandbox', 'allow-scripts');
    const url = new URL(node.src);
    url.searchParams.set('sandbox', '1');
    node.src = url.href;
  });
  await expect.poll(() => page.locator('.tk-frame').evaluate((node: HTMLIFrameElement) => node.contentDocument === null)).toBe(true);
  await expect(target).toBeInViewport();
  for (const [theme, background] of [['dark', 'rgb(30, 25, 33)'], ['light', 'rgb(247, 249, 245)']] as const) {
    await page.evaluate(value => { document.documentElement.dataset.theme = value; }, theme);
    await expect(plan.locator('html')).toHaveCSS('background-color', background);
  }
});
