// Title: global-home — delete-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', "/home?center=own%2Fsample-center");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "delete-dialog"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: '.hc-actions button[aria-label]', action: 'click' }, { selector: '[role=dialog]' }]);
