// Title: Login — sign-out-unconfirmed
import { prepare, website } from '../../host/runtime';
prepare('light', '/home');
sessionStorage.removeItem('lgtm:welcome-passed');
sessionStorage.removeItem('lgtm:welcome-path');
const { entryWorkspace } = await import('../../records/start-entry');
await website(entryWorkspace('sign-out-unconfirmed'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".app .sidebar button[data-tip][aria-label=\"Log out\"]", "action": "click"}]);
