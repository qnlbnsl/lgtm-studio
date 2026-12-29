// Title: global-home — editing
import { prepare, website } from '../../host/runtime';
prepare('light', "/home");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "editing"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".hc-actions button:first-child", "action": "click"}]);
