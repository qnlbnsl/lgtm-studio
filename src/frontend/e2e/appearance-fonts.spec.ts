import { expect } from '@playwright/test';
import { resolve } from 'node:path';
import { serveWebsite, test } from './support/repository-server';

const stack = /^["']?MesloLGS NF["']?, ["']?JetBrains Mono/;

test('Appearance saves fonts and applies them to the sample terminal in light and dark', async ({ page, website }, info) => {
  test.skip(info.project.name !== 'desktop', 'This check includes both desktop and 400-pixel layouts.');
  const web = await serveWebsite(website);
  try {
    await page.goto(web.origin + '/?sample=1#/home');
    await page.getByRole('button', { name: 'Use sample data', exact: true }).click();
    await expect(page.locator('.app')).toBeVisible();
    await page.evaluate(() => { location.hash = '/settings?section=appearance'; });
    const fonts = page.getByRole('region', { name: 'Fonts' });
    const name = fonts.getByRole('combobox', { name: 'Terminal and code' });
    const size = fonts.getByRole('spinbutton', { name: 'Terminal size' });
    const ligatures = fonts.getByRole('switch', { name: 'Ligatures' });
    const preview = fonts.getByRole('group', { name: 'Terminal preview' });
    const iface = fonts.getByRole('combobox', { name: 'Interface' });
    const storedName = () => page.evaluate(() => localStorage.getItem('lgtm-mock:terminalFontName'));

    await expect(name).toHaveValue('JetBrains Mono');
    await expect(page.getByText('Preview', { exact: true })).toBeVisible();
    await expect(size).toHaveValue('13');
    await expect(ligatures).not.toBeChecked();
    await expect(preview).toHaveCSS('font-variant-ligatures', 'none');
    await page.setViewportSize({ width: 1440, height: 1250 });
    await page.locator('.side-top').getByRole('button', { name: /^Terminal\b/ }).click();
    await page.getByRole('dialog', { name: 'Open a terminal in' }).getByRole('button', { name: /^lgtm-studio\b/ }).click();
    const terminal = page.locator('.term-screen').first();
    await expect(terminal).toHaveCSS('font-size', '13px');
    await iface.selectOption('system');
    await expect(page.locator('body')).toHaveCSS('font-family', /^system-ui,/);
    await iface.selectOption('inter');
    await name.fill('  Menlo  ');
    await expect(preview).toHaveCSS('font-family', /^["']?Menlo["']?,/);
    await expect(terminal).toHaveCSS('font-family', /^["']?JetBrains Mono["']?,/);
    expect(await storedName()).toBeNull();
    await name.press('Tab');
    await expect(name).toHaveValue('Menlo');
    await expect(terminal).toHaveCSS('font-family', /^["']?Menlo["']?,/);
    await name.fill('  MesloLGS NF  ');
    await expect(preview).toHaveCSS('font-family', stack);
    expect(await storedName()).toBe(JSON.stringify('Menlo'));
    await name.press('Enter');
    await expect(name).toHaveValue('MesloLGS NF');
    await expect(terminal).toHaveCSS('font-family', stack);
    await expect(page.locator('.svc-saved')).toHaveText('Saved');
    await size.fill('15');
    await expect(preview).toHaveCSS('font-size', '15px');
    await expect(page.locator('.svc-saved')).toHaveText('Saved');
    await ligatures.click();
    await expect(preview).toHaveCSS('font-variant-ligatures', 'normal');

    for (const [theme, label] of [['light', 'Field'], ['dark', 'Dusk']]) {
      await page.getByRole('button', { name: label, exact: true }).click();
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
      await expect(terminal).toBeVisible();
      await expect(terminal).toHaveCSS('font-family', stack);
      await expect(terminal).toHaveCSS('font-size', '15px');
      await expect(terminal).toHaveCSS('font-variant-ligatures', 'normal');
      if (process.env.LGTM_FONT_SCREENSHOTS) {
        await expect(preview).toBeInViewport({ ratio: 1 });
        await page.screenshot({ path: resolve(process.env.LGTM_FONT_SCREENSHOTS, `T2-fonts-${theme}.png`), animations: 'disabled' });
      }
    }

    await page.getByRole('button', { name: 'Close the terminal' }).click();
    await page.reload();
    await expect(name).toHaveValue('MesloLGS NF');
    await expect(size).toHaveValue('15');
    await expect(ligatures).toBeChecked();
    const cappedName = 'A'.repeat(100);
    await name.fill(`  ${cappedName} extra  `);
    await name.press('Tab');
    await expect(name).toHaveValue(cappedName);
    expect(await storedName()).toBe(JSON.stringify(cappedName));
    await page.setViewportSize({ width: 400, height: 850 });
    await expect(fonts).toBeVisible();
    await size.fill('24');
    await size.press('Tab');
    for (const area of ['html', '.svc-pane', '.svc-fonts', '.svc-font-preview']) {
      await expect.poll(() => page.locator(area).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    }
  } finally {
    await web.stop();
  }
});
