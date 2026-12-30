// Title: global-projects — open-requests
import { prepare, website } from '../../host/runtime';
prepare('light', "/projects");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-projects", "open-requests"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".toolbar .seg button:nth-child(2)", "action": "click"}]);
