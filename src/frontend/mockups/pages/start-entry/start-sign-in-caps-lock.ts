// Title: Login — caps-lock
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('caps-lock'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": "#login-password", "action": "type", "value": "SAMPLE"}]);
const key = new KeyboardEvent('keyup', { key: 'A', bubbles: true, modifierCapsLock: true });
document.querySelector('#login-password')!.dispatchEvent(key);
