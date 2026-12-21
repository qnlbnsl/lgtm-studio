// Flow of three screens in a live Studio, read-only: Command center, then Board and Settings through the tab row.
// A screen's `via` names the link that leads to it; run.mjs follows the link by clicking it and records it in the tracking file.
const openRepo = async (page) => {
  await page.locator('a[href*="#/r/"]', { hasText: /^lgtm-studio$/ }).first().click();
  await page.waitForTimeout(1500);
};
const tabLink = (label) => ({ selector: 'a.tab', text: label });
const std = [
  { selector: 'a.tab:not(:has(.count)):not(:has(svg))', of: 'Tab', variant: (el) => ({ Active: el.getAttribute('aria-current') === 'page' ? 'Yes' : 'No' }), text: (el) => ({ Label: el.textContent.trim() }) },
];
export function components() {}
export function screens(lib) {
  lib.screen('Flow Command center', { route: openRepo, instances: std, names: { 'header.topbar': 'Top bar' } });
  lib.screen('Flow Board', { route: openRepo, via: { from: 'Flow Command center', ...tabLink('Board') }, instances: std, names: { 'header.topbar': 'Top bar' } });
  lib.screen('Flow Settings', { route: openRepo, via: { from: 'Flow Command center', ...tabLink('Settings') }, instances: std, names: { 'header.topbar': 'Top bar' } });
}
