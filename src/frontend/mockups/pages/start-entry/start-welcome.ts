// Title: Welcome — default
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
localStorage.removeItem('lgtm:server');
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('welcome'));
// Optional reproducible walk, entirely through the real controls.
if (new URLSearchParams(location.search).get('walk') === 'home') {
  const { startSteps } = await import('../../records/start-steps');
  await startSteps([
    { selector: '.gs-card:last-child .btn', action: 'click' },
    { selector: '#server-address', action: 'type', value: '/' },
    { selector: '.auth-form button[type=submit]', action: 'click' },
    { selector: '#login-password', action: 'type', value: 'sample-password' },
    { selector: '.auth-form button[type=submit]', action: 'click' },
    { selector: '.app', action: 'focus' },
  ]);
}
