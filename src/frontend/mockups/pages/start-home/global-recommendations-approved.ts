// Title: global-recommendations — approved
import { prepare, website } from '../../host/runtime';
prepare('light', "/home?view=recommendations");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-recommendations", "approved"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".rec-list .seg button:nth-child(2)", "action": "click"}]);
