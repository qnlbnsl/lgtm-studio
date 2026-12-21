// Page script for the Command center of one repository in a live Studio. Read-only: it only opens a link and captures.
const openRepo = async (page) => {
  await page.locator('a[href*="#/r/"]', { hasText: /^lgtm-studio$/ }).first().click();
  await page.waitForTimeout(1500);
};
// The active tab of the Command center is an icon tab; a labelled active tab is on the Board.
const openBoard = async (page) => { await openRepo(page); await page.locator('a.tab', { hasText: /^\s*Board\b/ }).first().click(); await page.waitForTimeout(1200); };
const BTN = 'main button.btn.sm:not(.tab-start):not(.cc-menu)';
export function components(lib) {
  lib.component('Button', { route: openRepo, selector: BTN + ':has(svg)', variant: { Icon: 'Yes', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('Button', { route: openRepo, selector: BTN + ':not(:has(svg))', variant: { Icon: 'No', State: 'Enabled' }, texts: { Label: 0 } });
  lib.component('Button', { route: openRepo, selector: BTN + ':not(:has(svg))', force: 'hover', variant: { Icon: 'No', State: 'Hover' }, texts: { Label: 0 } });
  lib.component('Tab', { route: openRepo, selector: 'a.tab:not(:has(.count)):not(:has(svg))', nth: 0, variant: { Active: 'No' }, texts: { Label: 0 } });
  lib.component('Tab', { route: openBoard, selector: 'a.tab[aria-current="page"]', nth: 0, variant: { Active: 'Yes' }, texts: { Label: 0 } });
  lib.component('Count', { route: openRepo, selector: '.nav-item .count', nth: 0, variant: { Tone: 'Warn' }, texts: { Value: 0 } });
  lib.component('Count', { route: openRepo, selector: '.cc-w .count:not(.warn)', nth: 0, variant: { Tone: 'Neutral' }, texts: { Value: 0 } });
  lib.component('Tree row', { route: openRepo, selector: '.tree-row.repo:not([aria-current])', nth: 0, variant: { Kind: 'Plain' }, texts: { Label: 0 } });
  lib.component('Tree row', { route: openRepo, selector: '.tree-row.repo[aria-current="page"]', nth: 0, variant: { Kind: 'Selected' }, texts: { Label: 0, Count: 1 } });
}
export function screens(lib) {
  const tab = (el) => ({ Active: el.getAttribute('aria-current') === 'page' || el.getAttribute('aria-selected') === 'true' ? 'Yes' : 'No' });
  lib.screen('Command center', {
    route: openRepo,
    instances: [
      { selector: 'main button.btn.sm:not(.tab-start):not(.cc-menu)', of: 'Button', variant: (el) => ({ Icon: el.querySelector('svg') ? 'Yes' : 'No', State: 'Enabled' }), text: (el) => ({ Label: el.textContent.trim() }) },
      { selector: 'a.tab:not(:has(.count)):not(:has(svg))', of: 'Tab', variant: tab, text: (el) => ({ Label: el.textContent.trim() }) },
      { selector: '.count', of: 'Count', variant: (el) => ({ Tone: el.classList.contains('warn') ? 'Warn' : 'Neutral' }), text: (el) => ({ Value: el.textContent.trim() }) },
      { selector: '.tree-row.repo', of: 'Tree row', variant: (el) => ({ Kind: el.getAttribute('aria-current') === 'page' ? 'Selected' : 'Plain' }), text: (el) => { const t = { Label: el.querySelector('.label').textContent.trim() }; const c = el.querySelector('.state'); if (c && el.getAttribute('aria-current') === 'page') t.Count = c.textContent.trim(); return t; } },
    ],
    names: { 'section.cc-w': 'Widget', 'header.topbar': 'Top bar' },
  });
}
