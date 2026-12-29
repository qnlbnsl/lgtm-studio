import { installSampleLinks } from './links';
installSampleLinks();
export const FIXED_NOW = Date.parse('2026-12-01T09:00:00Z');
export function prepare(theme = 'light', route = '/home') {
  window.studioServer = { host: 'Sample studio' };
  const queryTheme = new URLSearchParams(location.search).get('theme');
  theme = queryTheme === 'dark' || queryTheme === 'light' ? queryTheme : theme;
  document.documentElement.dataset.theme = theme;
  document.documentElement.dataset.density = 'compact';
  localStorage.setItem('lgtm-mock:theme', JSON.stringify(theme));
  localStorage.setItem('lgtm:server', '/');
  if (!location.hash) location.hash = route;
}
