// Exact product routes select the default Field state of each sample screen.
export const sampleLinks: Record<string, { page: string; open?: string }> = {
  '/p/console/design': { page: 'design-screens' },
  '/p/console/design/changes': { page: 'design-changes' },
  '/p/console/design/screen/collection': { page: 'design-screen' },
  '/p/console/design/components': { page: 'design-components' },
  '/p/console/design/data': { page: 'design-data' },
  '/r/lgtm/design': { page: 'design-screens-repository' },
  '/r/orchard/design/file': { page: 'design-file' },
  '/r/orchard/design/browser': { page: 'design-browser' },
  '/r/orchard/design/previews': { page: 'design-previews' },
  '/r/dockside-new/design/architecture': { page: 'design-architecture' },
  '/r/dockside/design/architecture': { page: 'design-architecture-map' },
  '/r/dockside/design/architecture?list=flows': { page: 'design-architecture-lists' },
  '/home': { page: 'global-home' },
  '/projects': { page: 'global-projects' },
  '/usage': { page: 'global-usage' },
  '/machines': { page: 'global-machines' },
  '/harnesses': { page: 'global-harnesses' },
  '/notifications': { page: 'global-notifications' },
  '/workflows': { page: 'global-workflows' },
  '/agent-files': { page: 'global-agent-files' },
  '/settings': { page: 'settings-appearance', open: '/settings?section=appearance' },
  '/home?view=recommendations': { page: 'global-recommendations' },
  '/workflows/flow/global/build-loop': { page: 'global-workflow-editor' },
  '/workflows/agent/global/builder': { page: 'global-agent-profile' },
  '/p/console/center': { page: 'project-center' },
  '/p/console/chats': { page: 'shared-chats' },
  '/p/console/board': { page: 'project-board' },
  '/p/console/questions': { page: 'project-questions' },
  '/p/console/status': { page: 'project-status' },
  '/p/console/status/review': { page: 'project-review' },
  '/p/console/agents': { page: 'project-agents' },
  '/p/console/team': { page: 'project-teams' },
  '/p/console/team/console-threads': { page: 'project-team' },
  '/p/console/git': { page: 'shared-git' },
  '/p/console/files': { page: 'shared-files-tree' },
  '/p/console/end-result': { page: 'project-end-result-agreed' },
  '/p/console/sprint/sp2/tasks/t18': { page: 'project-task' },
  '/p/importlgtm/deliverables': { page: 'project-deliverables' },
  '/r/lgtm/board': { page: 'repo-board' },
  '/r/lgtm/tests': { page: 'repo-tests' },
  '/r/lgtm/settings/models': { page: 'repo-settings-models' },
  '/r/lgtm/settings/agent-files': { page: 'repo-settings-agent-files' },
  '/r/lgtm/settings/import': { page: 'repo-setup' },
  '/p/console/actions': { page: 'shared-actions' },
  '/p/console/settings': { page: 'project-settings-general' },
  '/r/lgtm/center': { page: 'repo-center', open: '/r/lgtm' },
  '/p/console/sprint/sp2': { page: 'project-sprint-requests', open: '/p/console/sprint/sp2/requests' },
  '/p/console/message-board': { page: 'project-message-board', open: '/p/console/message-board/ch-console-leads' },
  '/settings?section=appearance': { page: 'settings-appearance' },
  '/settings?section=defaults': { page: 'settings-defaults' },
  '/settings?section=remote': { page: 'settings-remote' },
  '/settings?section=stall-watch': { page: 'settings-stall-watch' },
  '/settings?section=workflow': { page: 'settings-workflow' },
  '/settings?section=models': { page: 'settings-models' },
  '/settings?section=git': { page: 'settings-git' },
  '/settings?section=connections': { page: 'settings-connections' },
  '/settings?section=reports': { page: 'settings-reports' },
  '/settings?section=addons': { page: 'settings-addons' },
  '/settings?section=backup': { page: 'settings-backup' },
  '/settings?section=chrome': { page: 'settings-chrome' },
  '/settings?section=debug': { page: 'settings-debug' },
  '/settings?section=about': { page: 'settings-about' },
  '/p/console/settings/agents': { page: 'project-settings-agents' },
  '/p/console/settings/models': { page: 'project-settings-models' },
  '/p/console/settings/workflow': { page: 'project-settings-workflow' },
  '/p/console/settings/previews': { page: 'project-settings-previews' },
  '/p/console/settings/agent-files': { page: 'project-settings-agent-files' },
};

// Pages are explicit: a state name alone does not establish its next step.
const welcomePages = [
  'start-welcome',
  'start-welcome-starting',
  'start-welcome-error'
];
const signInPages = [
  'start-sign-in',
  'start-sign-in-busy',
  'start-sign-in-rejected',
  'start-sign-in-expired',
  'start-sign-in-unavailable',
  'start-sign-in-caps-lock',
  'start-sign-in-sign-out-unconfirmed'
];
const agentPages = [
  'start-setup-agents',
  'start-setup-agents-none-signed-in',
  'start-setup-agents-registry-error',
  'start-setup-agents-machine-approving',
  'start-setup-agents-approval-failed',
  'start-setup-agents-sign-in-dialog'
];
const modelPages = [
  'start-setup-models',
  'start-setup-models-loading',
  'start-setup-models-error'
];
const repositoryPages = [
  'start-setup-repositories',
  'start-setup-repositories-github-signed-out',
  'start-setup-repositories-github-code',
  'start-setup-repositories-github-list',
  'start-setup-repositories-github-failed',
  'start-setup-repositories-link',
  'start-setup-repositories-name-error'
];
const addonPages = [
  'start-setup-addons',
  'start-setup-addons-loading',
  'start-setup-addons-no-match',
  'start-setup-addons-not-offered',
  'start-setup-addons-approval-dialog',
  'start-setup-addons-source-dialog'
];

export const sampleButtons: { pages: string[]; selector: string; page: string; route: string }[] = [
  { pages: welcomePages, selector: '.gs-card:last-child .btn', page: 'start-connect', route: '/home' },
  // The desktop error retries the bridge; it does not open sign-in.
  { pages: ['start-welcome'], selector: '.gs-card .btn.primary', page: 'start-sign-in', route: '/home' },
  { pages: signInPages, selector: '.auth-foot button.link', page: 'start-connect', route: '/home' },
  // Scope step controls to the active rail step; a sample can change steps in place.
  // The other agent states have no ready harness and Continue stays on Agents.
  { pages: ['start-setup-agents', 'start-setup-agents-registry-error', 'start-setup-agents-sign-in-dialog'], selector: '.guided:has(.gs-steps li:nth-child(1)[aria-current=step]) .gs-foot .primary', page: 'start-setup-models', route: '/setup' },
  { pages: agentPages, selector: '.guided:has(.gs-steps li:nth-child(1)[aria-current=step]) .gs-foot .ghost:first-child', page: 'start-welcome', route: '/home' },
  { pages: agentPages, selector: '.gs-rail-foot .btn', page: 'global-home', route: '/home' },
  { pages: modelPages, selector: '.guided:has(.gs-steps li:nth-child(2)[aria-current=step]) .model-save-actions .primary', page: 'start-setup-repositories', route: '/setup' },
  { pages: modelPages, selector: '.guided:has(.gs-steps li:nth-child(2)[aria-current=step]) .model-save-actions .btn:first-child', page: 'start-setup-agents', route: '/setup' },
  { pages: repositoryPages, selector: '.guided:has(.gs-steps li:nth-child(3)[aria-current=step]) .gs-foot .ghost:first-child', page: 'start-setup-models', route: '/setup' },
  { pages: addonPages, selector: '.guided:has(.gs-steps li:nth-child(4)[aria-current=step]) .gs-foot .btn:first-child', page: 'start-setup-repositories', route: '/setup' },
  { pages: addonPages, selector: '.guided:has(.gs-steps li:nth-child(4)[aria-current=step]) .gs-foot .primary', page: 'start-setup-done', route: '/setup' },
  { pages: addonPages, selector: '.guided:has(.gs-steps li:nth-child(4)[aria-current=step]) .gs-foot .btn:nth-of-type(2)', page: 'start-setup-done', route: '/setup' },
  { pages: ['start-setup-done', 'start-setup-done-adding'], selector: '.guided:has(.gs-steps li:nth-child(5)[aria-current=step]) .gs-foot .ghost:last-child', page: 'global-home', route: '/home' },
  { pages: ['start-setup-done-failed'], selector: '.guided:has(.gs-steps li:nth-child(5)[aria-current=step]) .gs-foot button:nth-of-type(2)', page: 'global-home', route: '/home' },
  // Import buttons are scoped to both their fixture page and the currently shown step.
  { pages: ['project-import-products', 'project-import-products-closed'], selector: 'body:has(ol.ic-steps li:nth-child(2) > button[aria-current=step]) ol.ic-steps li:nth-child(1) > button', page: 'project-import-discover-done', route: '/p/importlgtm/center/discover' },
  { pages: ['project-import-extras', 'project-import-extras-cell-panel', 'project-import-extras-reading', 'project-import-extras-failed', 'project-import-extras-settled', 'project-import-extras-preview-refused'], selector: 'body:has(ol.ic-steps li:nth-child(3) > button[aria-current=step]) ol.ic-steps li:nth-child(1) > button', page: 'project-import-discover-done', route: '/p/importlgtm/center/discover' },
  { pages: ['project-import-progress', 'project-import-progress-waiting-owner', 'project-import-progress-ending', 'project-import-progress-end-dialog', 'project-import-progress-complete', 'project-import-progress-partial', 'project-import-progress-needs-refresh', 'project-import-progress-preview-failure', 'project-import-progress-loading', 'project-import-progress-empty'], selector: 'body:has(ol.ic-steps li:nth-child(4) > button[aria-current=step]) ol.ic-steps li:nth-child(1) > button', page: 'project-import-discover-done', route: '/p/importlgtm/center/discover' },
  { pages: ['project-import-discover-done'], selector: 'body:has(ol.ic-steps li:nth-child(1) > button[aria-current=step]) ol.ic-steps li:nth-child(2) > button', page: 'project-import-products', route: '/p/importlgtm/center/products' },
  { pages: ['project-import-extras', 'project-import-extras-cell-panel', 'project-import-extras-reading', 'project-import-extras-failed', 'project-import-extras-settled', 'project-import-extras-preview-refused'], selector: 'body:has(ol.ic-steps li:nth-child(3) > button[aria-current=step]) ol.ic-steps li:nth-child(2) > button', page: 'project-import-products', route: '/p/importlgtm/center/products' },
  { pages: ['project-import-progress', 'project-import-progress-waiting-owner', 'project-import-progress-ending', 'project-import-progress-end-dialog', 'project-import-progress-complete', 'project-import-progress-partial', 'project-import-progress-needs-refresh', 'project-import-progress-preview-failure', 'project-import-progress-loading', 'project-import-progress-empty'], selector: 'body:has(ol.ic-steps li:nth-child(4) > button[aria-current=step]) ol.ic-steps li:nth-child(2) > button', page: 'project-import-products', route: '/p/importlgtm/center/products' },
  { pages: ['project-import-progress', 'project-import-progress-waiting-owner', 'project-import-progress-ending', 'project-import-progress-end-dialog', 'project-import-progress-complete', 'project-import-progress-partial', 'project-import-progress-needs-refresh', 'project-import-progress-preview-failure', 'project-import-progress-loading', 'project-import-progress-empty'], selector: 'body:has(ol.ic-steps li:nth-child(4) > button[aria-current=step]) ol.ic-steps li:nth-child(3) > button', page: 'project-import-extras-settled', route: '/p/importlgtm/center/extras' },
  { pages: ['project-import-extras-settled', 'project-import-extras-preview-refused'], selector: 'body:has(ol.ic-steps li:nth-child(3) > button[aria-current=step]) ol.ic-steps li:nth-child(4) > button', page: 'project-import-progress', route: '/p/importlgtm/center/import' },
  { pages: ['project-import-discover-done'], selector: 'body:has(ol.ic-steps li:nth-child(1) > button[aria-current=step]) .dc-next > button', page: 'project-import-products', route: '/p/importlgtm/center/products' },
  { pages: ['project-import-products'], selector: 'body:has(ol.ic-steps li:nth-child(2) > button[aria-current=step]) .icp-foot > button.primary:not(:disabled)', page: 'project-import-extras', route: '/p/importlgtm/center/extras' },
  { pages: ['project-import-extras-settled'], selector: 'body:has(ol.ic-steps li:nth-child(3) > button[aria-current=step]) .ex-actions > button.primary', page: 'project-import-progress', route: '/p/importlgtm/center/import' },
  { pages: ['project-import-progress', 'project-import-progress-waiting-owner', 'project-import-progress-ending', 'project-import-progress-end-dialog', 'project-import-progress-complete', 'project-import-progress-partial', 'project-import-progress-needs-refresh', 'project-import-progress-preview-failure', 'project-import-progress-loading', 'project-import-progress-empty'], selector: 'body:has(ol.ic-steps li:nth-child(4) > button[aria-current=step]) .ic-review > button', page: 'project-deliverables-approved', route: '/p/importlgtm/deliverables' },
  { pages: ['project-import-discover-done'], selector: 'body:has(ol.ic-steps li:nth-child(1) > button[aria-current=step]) ol.ic-steps li:nth-child(3) > button', page: 'project-import-extras', route: '/p/importlgtm/center/extras' },
];

function plainClick(event: MouseEvent) {
  return event.isTrusted && !event.defaultPrevented && event.button === 0 && !event.altKey && !event.ctrlKey && !event.metaKey && !event.shiftKey;
}

function currentPage() {
  if (location.pathname.endsWith('.html')) return location.pathname.split('/').pop()!.slice(0, -5);
  const page = new URLSearchParams(location.search).get('page');
  if (page !== null) return page;
  for (const script of document.querySelectorAll<HTMLScriptElement>('script[type="module"][src]')) {
    const filename = new URL(script.src, location.href).pathname.split('/').pop()!;
    if (!filename.endsWith('.js')) continue;
    const name = filename.slice(0, -3);
    if ((window as any).__samplePages?.includes(name)) return name;
  }
  return null;
}

function openSample(event: MouseEvent, page: string, route: string) {
  if (!(window as any).__samplePages?.includes(page)) return false;
  const address = new URLSearchParams(location.search).has('page') ? '/?page=' + page + '#' + route : page + '.html#' + route;
  const target = new URL(address, location.href);
  try { sessionStorage.setItem('sample-navigation', JSON.stringify({ url: target.href, time: performance.timeOrigin + performance.now() })); } catch { /* Navigation still works without storage. */ }
  event.preventDefault();
  location.assign(address);
  return true;
}

export function installSampleLinks() {
  // Handle listed buttons before their product handlers can mutate this sample.
  // Synthetic state-opening clicks continue through to the product unchanged.
  window.addEventListener('click', event => {
    if (!plainClick(event)) return;
    const button = event.target instanceof Element ? event.target.closest<HTMLButtonElement>('button') : null;
    if (!button || button.matches(':disabled') || button.getAttribute('aria-disabled') === 'true') return;
    const current = currentPage();
    const entry = sampleButtons.find(entry => current && entry.pages.includes(current) && button.matches(entry.selector));
    if (entry && openSample(event, entry.page, entry.route)) event.stopImmediatePropagation();
  }, { capture: true });
  window.addEventListener('click', event => {
    // Setup scripts use HTMLElement.click(); browser and capture clicks are trusted.
    if (!plainClick(event)) return;
    const anchor = event.target instanceof Element ? event.target.closest<HTMLAnchorElement>('a[href^="#"]') : null;
    if (!anchor || anchor.hasAttribute('download') || (anchor.target && anchor.target !== '_self')) return;
    const route = anchor.getAttribute('href')!.slice(1);
    const destination = sampleLinks[route];
    if (route === location.hash.slice(1) || !destination || destination.page === currentPage()) return;
    openSample(event, destination.page, destination.open ?? route);
  });
}
