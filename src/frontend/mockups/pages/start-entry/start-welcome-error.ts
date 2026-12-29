// Title: Welcome — error (desktop bridge stand-in)
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
localStorage.removeItem('lgtm:server');
window.studioDesktop = { site: 'choice', listen: () => () => {}, command: async action => action === 'personal' ? { error: 'The sample desktop could not start Personal.' } : {} };
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('welcome'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".gs-card .btn.primary", "action": "click"}]);
