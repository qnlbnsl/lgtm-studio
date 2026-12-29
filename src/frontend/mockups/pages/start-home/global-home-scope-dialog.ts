// Title: global-home — scope-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', "/home?center=own%2Fsample-center");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "scope-dialog"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: '.hc-scope-row > button', action: 'click' }, { selector: '[role=dialog]' }]);
