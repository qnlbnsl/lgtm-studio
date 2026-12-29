// Title: Connect — desktop (desktop bridge stand-in)
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
localStorage.removeItem('lgtm:server');
sessionStorage.setItem('lgtm:welcome-passed', '1');
window.studioDesktop = { site: 'choice', listen: () => () => {}, command: async action => action === 'personal' ? {} : {} };
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('connect'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([
  { selector: '#server-address', action: 'type', value: '/' },
  { selector: '.auth-form button[type=submit]', action: 'click' },
]);
