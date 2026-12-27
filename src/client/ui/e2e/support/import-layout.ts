import { expect, type Page, type TestInfo } from '@playwright/test';

const regions = {
  discover: ['.dc-map', '.dc-panel', '.dc-head', '.dc-found', '.dc-product:first-of-type .dc-tag', '.dc-parts', '.dc-next button'],
  products: ['.icp-left', '.icp-map', '.topbar .badge.success', '.icp-cards', '.icp-foot', '.icp-foot .primary'],
  extras: ['.ex-main', '.ex-side', '.ex-done', '.ex-table thead', '.ex-options', '.ex-foot', '.ex-actions .primary'],
  import: ['.mc-talk .mc-box', '.ic-body', '.mc-cols', '.mc-talk .mc-thread', '.mc-dock', '.ip-overall', '[data-group="needs"] .ip-head', '[data-group="running"] .ip-head'],
};

// Check the actual viewport image as well as the layout. A blank pane can have the right dimensions.
export async function checkImportLayout(page: Page, info: TestInfo, step: keyof typeof regions) {
  const tabs = page.locator('.tabrow').filter({ has: page.locator('.ic-steps') });
  await expect(tabs.locator('.tab-start')).toHaveText('Import lead');
  await expect(tabs.locator('.tab > span:first-of-type')).toHaveText([
    'Import center', 'Deliverables', 'Board', 'Map', 'Questions', 'Files', 'Git', 'Settings',
  ]);
  await expect(page.locator('.mc-talk')).toHaveCount(step === 'import' ? 1 : 0);
  for (const [width, height] of [[1280, 800], [1440, 900]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => document.fonts.ready);
    const selectors = [...regions[step], '.ic-nav', '.ic-steps', '.ic-nav .tab[aria-current="page"] > span', '.ic-nav .tab:last-of-type'];
    const boxes = [];
    for (const selector of selectors) {
      const region = page.locator(selector);
      await expect(region).toBeInViewport({ ratio: 0.99 });
      const box = await region.boundingBox();
      expect(await region.evaluate(el => el.scrollWidth - el.clientWidth), selector).toBeLessThanOrEqual(1);
      boxes.push({ ...box!, selector });
    }
    const [left, right] = boxes;
    expect(left.x + left.width).toBeLessThanOrEqual(right.x + 1);
    expect(right.width).toBeGreaterThanOrEqual(320);
    expect(right.y + right.height).toBeGreaterThanOrEqual(height - 2);
    expect(await page.locator('.ic-body').evaluate(el => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    expect(await tabs.evaluate(el => el.clientHeight)).toBeLessThan(48);
    if (step === 'products' || step === 'extras') {
      const foot = await page.locator(step === 'products' ? '.icp-foot' : '.ex-foot').boundingBox();
      expect(foot!.y + foot!.height).toBeGreaterThanOrEqual(height - 2);
    }
    if (step === 'extras') {
      const grid = await page.locator('.ex-table').boundingBox();
      const summary = await page.locator('.ex-sum').boundingBox();
      expect(summary!.y).toBeGreaterThanOrEqual(grid!.y + grid!.height);
      await expect(page.locator('.ex-table').getByRole('radio').first()).toBeInViewport();
    }
    const file = 'ic-' + step + (width === 1280 ? '' : '-1440') + '.png';
    const folder = process.env.LGTM_IMPORT_SCREENSHOTS;
    const png = await page.screenshot({ path: folder ? folder + '/' + file : info.outputPath(file), animations: 'disabled' });
    const blank = await page.evaluate(async ({ boxes, data }) => {
      const image = new Image();
      image.src = 'data:image/png;base64,' + data;
      await image.decode();
      const canvas = document.createElement('canvas');
      canvas.width = image.width;
      canvas.height = image.height;
      const ctx = canvas.getContext('2d')!;
      ctx.drawImage(image, 0, 0);
      return boxes.filter(({ x, y, width, height }) => {
        const pixels = ctx.getImageData(x + 2, y + 2, width - 4, height - 4).data;
        let min = 255, max = 0;
        for (let i = 0; i < pixels.length; i += 4) {
          min = Math.min(min, pixels[i]);
          max = Math.max(max, pixels[i]);
        }
        return max - min < 40;
      }).map(box => box.selector);
    }, { boxes, data: png.toString('base64') });
    expect(blank).toEqual([]);
  }
}
