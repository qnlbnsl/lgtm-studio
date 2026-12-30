import { expect, type Locator } from '@playwright/test';
import { resolve } from 'node:path';
import { openStudio, studioTest } from './support/studio/server';
import { workspace } from './support/studio/workspace';

const test = studioTest(() => workspace());
test.use({ ignoreHTTPSErrors: true });

async function expectWarning(mark: Locator) {
  await expect(mark).toBeVisible();
  await expect(mark).toHaveAttribute('aria-hidden', 'true');
  const warningColor = await mark.evaluate((icon) => {
    const probe = document.createElement('span');
    probe.style.color = 'var(--color-warn)';
    icon.parentElement!.append(probe);
    const color = getComputedStyle(probe).color;
    probe.remove();
    return color;
  });
  await expect(mark).toHaveCSS('color', warningColor);
}

for (const theme of ['light', 'dark'] as const) {
  test(`Add-ons filters, stages activation and saves a key in ${theme}`, async ({ page, studio }, info) => {
      const phone = info.project.name === 'phone';
      await page.addInitScript((choice) => localStorage.setItem('lgtm-mock:theme', JSON.stringify(choice)), theme);
      await openStudio(page, studio, '/settings?section=addons');
      const heading = page.getByRole('heading', { name: 'Add-ons', exact: true });
      await expect(heading).toBeVisible();
      await expect(page.locator('html')).toHaveAttribute('data-theme', theme);
      const nav = page.getByRole('navigation', { name: 'Settings', exact: true });
      await expect(nav.getByRole('link', { name: 'Add-ons' })).toHaveAttribute('aria-current', 'page');
      await expect(nav.locator('a[href="#/harnesses"] + a')).toHaveText('Add-ons');
      if (phone) await page.getByRole('button', { name: 'Open navigation' }).click();
      const link = page.locator('.side-foot').getByRole('link', { name: 'Add-ons', exact: true });
      await expect(link).toHaveAttribute('href', '#/settings?section=addons');
      await link.click();

      const table = page.getByRole('table', { name: 'Add-ons' });
      const row = (name: string) => table.getByRole('row').filter({ has: page.getByRole('button', { name: new RegExp(`^${name}(?: |$)`) }) });
      const detail = (name: string) => page.getByRole(phone ? 'dialog' : 'complementary', { name, exact: true });
      const search = page.getByRole('searchbox', { name: 'Search add-ons' });
      const segments = page.getByRole('group', { name: 'Show add-ons' });
      const kind = page.getByRole('button', { name: 'Filter by kind' });
      const mcp = detail('Studio MCP server');
      const voice = detail('ChatGPT Live voice');
      const addVoice = row('ChatGPT Live voice').getByRole('button', { name: 'Add ChatGPT Live voice', exact: true });
      await expect(row('Studio MCP server')).toContainText('Off');
      await expect(addVoice).toBeVisible();
      if (!phone) {
        await expect(row('Studio MCP server').getByRole('cell', { name: 'Built in', exact: true })).toBeVisible();
        await expect(row('Release watch').getByRole('cell', { name: 'Example author', exact: true })).toBeVisible();
      }
      await expect(row('Grok bot')).toContainText('Needs Studio MCP server');
      await expectWarning(row('Grok bot').locator('.addons-needs-mark'));
      // The warning stays beside the name, so it does not make its row taller, and its text shows on hover.
      const height = (name: string) => row(name).evaluate((item) => item.getBoundingClientRect().height);
      expect(await height('Grok bot')).toBeCloseTo(await height('ChatGPT Live voice'), 1);
      const mark = row('Grok bot').locator('.addons-row-needs');
      if (!phone) {
        await mark.hover();
        await expect.poll(() => mark.evaluate((el) => getComputedStyle(el, '::after').content)).toBe('"Needs Studio MCP server"');
      }
      await search.fill('built in');
      await expect(addVoice).toBeVisible();
      await expect(row('Release watch')).toHaveCount(0);
      await search.clear();
      await addVoice.click();
      await expect(voice.getByText('Voice · Built in', { exact: true })).toBeVisible();
      await voice.getByRole('button', { name: 'Add', exact: true }).click();
      await expect(voice.getByText('Needs a key', { exact: true })).toBeVisible();
      await voice.getByRole('button', { name: 'Close', exact: true }).click();

      await segments.getByRole('button', { name: /^Needs setup / }).click();
      await expect(row('Studio MCP server')).toHaveCount(0);
      await row('ChatGPT Live voice').getByRole('button', { name: /^ChatGPT Live voice/ }).click();
      await voice.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(voice.getByText(/Remove ChatGPT Live voice/)).toBeVisible();
      await voice.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(voice).toHaveCount(0);
      await expect(row('ChatGPT Live voice')).toHaveCount(0);
      await segments.getByRole('button', { name: /^Made by me / }).click();
      await expect(row('My queue')).toBeVisible();
      await segments.getByRole('button', { name: /^All / }).click();
      await expect(addVoice).toBeVisible();
      await kind.press('Enter');
      await kind.press('End');
      await page.keyboard.press('Enter');
      await expect(table.getByRole('columnheader', { name: /Kind · Dashboard/ })).toBeVisible();
      await expect(row('Studio MCP server')).toHaveCount(0);
      await expect(row('Release watch')).toBeVisible();
      await search.fill('no add-on with this name');
      await expect(page.getByText('No add-on matches.')).toBeVisible();
      await page.locator('.addons-toolbar').getByRole('button', { name: 'Clear', exact: true }).click();
      await expect(search).toBeFocused();
      await expect(search).toHaveValue('');

      await row('Studio MCP server').getByRole('button').press('Space');
      await expect(mcp).toBeVisible();
      if (!phone) {
        await expect(detail('Studio MCP server')).toHaveCSS('width', '344px');
        await expect.poll(() => detail('Studio MCP server').evaluate((panel) =>
          Math.abs(window.innerHeight - panel.getBoundingClientRect().bottom))).toBeLessThanOrEqual(1);
        await expect(table.getByRole('columnheader', { name: 'Adds', exact: true })).toHaveCount(0);
        await expect(table.getByRole('columnheader', { name: 'By', exact: true })).toHaveCount(0);
      }
      await expect(mcp.getByRole('switch')).not.toBeChecked();
      await expect(mcp.getByRole('button', { name: 'Remove', exact: true })).toHaveCount(0);
      await page.keyboard.press('Escape');
      await expect(detail('Studio MCP server')).toHaveCount(0);
      await expect(row('Studio MCP server').getByRole('button')).toBeFocused();

      await row('Grok bot').getByRole('button', { name: 'Add Grok bot' }).click();
      const grok = detail('Grok bot');
      await expectWarning(grok.getByRole('heading', { name: 'Needs', exact: true }).locator('.addons-needs-mark'));
      await expect(grok.getByRole('heading', { name: 'What will turn on' })).toBeVisible();
      await expect(grok.getByText('Stop and resume agents', { exact: true })).toBeVisible();
      await expect(grok.getByText('Send requests and project names to xAI (api.x.ai) with your key', { exact: true })).toBeVisible();
      await expect(grok.getByText(/Run its own program on/)).toBeVisible();
      await expect(grok.getByText('xAI API key for Grok bot', { exact: true })).toBeVisible();
      await expect(grok.getByRole('heading', { name: 'What will turn on' })).toBeFocused();
      if (!phone) await expect(row('Studio MCP server')).toContainText('Off');
      if (!phone && process.env.LGTM_ADDONS_SCREENSHOTS) {
        await page.screenshot({ path: resolve(process.env.LGTM_ADDONS_SCREENSHOTS, `T5-addons-${theme}.png`), animations: 'disabled' });
      }

      await grok.getByRole('button', { name: 'Add with Studio MCP server', exact: true }).click();
      await expect(grok.getByRole('switch')).toBeChecked();
      await expect(grok.getByText('Needs a key', { exact: true })).toBeVisible();
      const key = grok.getByLabel('xAI API key');
      await key.fill('value-for-the-addons-test');
      await grok.getByRole('button', { name: 'Save key', exact: true }).click();
      await expect(key).toHaveValue('');
      await expect(grok.getByText('Key saved', { exact: true })).toBeVisible();
      await expect(grok.getByText('On', { exact: true }).first()).toBeVisible();
      await grok.getByRole('button', { name: 'Remove key', exact: true }).click();
      await expect(grok.getByText('Key removed', { exact: true })).toBeVisible();
      await expect(grok.getByText('Needs a key', { exact: true })).toBeVisible();
      await expect(grok.getByRole('switch')).toBeChecked();
      await key.fill('value-for-the-addons-test');
      await grok.getByRole('button', { name: 'Save key', exact: true }).click();
      await expect(grok.getByText('On', { exact: true }).first()).toBeVisible();

      if (phone) {
        await expect(grok).toHaveCSS('width', '390px');
        await page.setViewportSize({ width: 400, height: 844 });
        await expect(grok).toHaveCSS('width', '400px');
      } else {
        await page.setViewportSize({ width: 1280, height: 900 });
        await expect(grok).toHaveCSS('width', '344px');
      }
      for (const selector of ['html', '.addons-page', '.addons-list', phone ? '.addons-sheet' : '.addons-panel']) {
        await expect.poll(() => page.locator(selector).evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      }
      if (phone) {
        await page.setViewportSize({ width: 320, height: 844 });
        await expect(grok).toHaveCSS('width', '320px');
        await expect.poll(() => grok.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
      }
      await grok.getByRole('button', { name: 'Close', exact: true }).click();
      await expect(row('Studio MCP server')).toContainText('On');
      await expect(row('Grok bot')).toContainText('On');
      await row('Studio MCP server').getByRole('button').click();
      await detail('Studio MCP server').getByRole('switch').click();
      await detail('Studio MCP server').getByRole('button', { name: 'Close', exact: true }).click();
      await expect(row('Grok bot')).toContainText('Needs Studio MCP server');
      await expectWarning(row('Grok bot').locator('.addons-state .addons-needs-mark'));

      const template = page.getByRole('button', { name: 'New from a template', exact: true });
      await template.click();
      const menu = page.getByRole('menu');
      await expect(menu.getByRole('menuitem', { name: /Voice.*Coming soon/ })).toBeDisabled();
      await expect(menu.getByRole('menuitem')).toHaveCount(4);
      await menu.getByRole('menuitem', { name: /^Widget/ }).click();
      const form = page.getByRole('dialog', { name: 'New Widget from a template' });
      await form.getByLabel('Name', { exact: true }).fill('Test task widget');
      const machine = form.getByRole('combobox', { name: 'Machine', exact: true });
      await machine.selectOption({ label: 'Buildbox' });
      await form.getByLabel('Folder path on the selected machine').fill('/tmp/test-task-widget');
      await form.getByRole('button', { name: 'Create', exact: true }).click();
      const widget = detail('Test task widget');
      await expect(widget.getByRole('switch')).not.toBeChecked();
      await widget.getByRole('button', { name: 'Refresh', exact: true }).click();
      await expect(widget.getByText('Folder checked', { exact: true })).toBeVisible();
      await widget.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(widget.getByText(/Remove Test task widget/)).toBeVisible();
      await widget.getByRole('button', { name: 'Remove', exact: true }).click();
      await expect(widget).toHaveCount(0);
      await expect(row('Test task widget')).toHaveCount(0);

      await page.getByRole('button', { name: 'Add from a folder or Git link', exact: true }).click();
      const source = page.getByRole('dialog', { name: 'Add from a folder or Git link' });
      await source.getByRole('textbox', { name: 'Git link', exact: true }).fill('http://example.test/addon.git');
      await source.getByRole('button', { name: 'Review add-on', exact: true }).click();
      await expect(source.getByRole('alert')).toContainText('starts with https://');
      await source.getByRole('textbox', { name: 'Git link', exact: true }).fill('https://example.test/addon.git');
      await source.getByRole('button', { name: 'Review add-on', exact: true }).click();
      const imported = detail('addon');
      await expect(imported.getByRole('heading', { name: 'What will turn on' })).toBeVisible();
      await imported.getByRole('button', { name: 'Add', exact: true }).click();
      await expect(imported.getByRole('switch')).toBeChecked();
      await imported.getByRole('button', { name: 'Close', exact: true }).click();
      await expect(row('addon')).toContainText('On');

      await page.getByRole('button', { name: 'Add from a folder or Git link', exact: true }).click();
      await source.getByRole('button', { name: 'Folder', exact: true }).click();
      await source.getByRole('combobox', { name: 'Machine', exact: true }).selectOption({ label: 'Buildbox' });
      await source.getByLabel('Folder path on the selected machine').fill('/tmp/test-folder-addon');
      await source.getByRole('button', { name: 'Review add-on', exact: true }).click();
      const folder = detail('test-folder-addon');
      await expect(folder.getByRole('heading', { name: 'What will turn on' })).toBeVisible();
      await folder.getByRole('button', { name: 'Cancel', exact: true }).click();
      await expect(folder).toHaveCount(0);
      await expect(row('test-folder-addon')).toHaveCount(0);

      await row('CI runs').getByRole('button', { name: 'Add CI runs', exact: true }).click();
      const ci = detail('CI runs');
      await expect(ci.getByRole('switch')).toBeChecked();
      await ci.getByRole('switch').click();
      await expect(ci.getByRole('switch')).not.toBeChecked();
      await ci.getByRole('button', { name: 'Close', exact: true }).click();
      await page.getByRole('button', { name: 'Check for updates', exact: true }).click();
      await expect(page.getByText(/^Checked /)).toBeVisible();
      await expect(row('CI runs').getByRole('img', { name: 'Update 2.1.0 available' })).toBeVisible();
      await row('CI runs').getByRole('button', { name: /^CI runs/ }).click();
      await ci.getByRole('button', { name: 'Update to 2.1.0', exact: true }).click();
      await expect(ci.getByText('2.1.0', { exact: true })).toBeVisible();
  });
}
