// Title: global-home — studio-chat
import { prepare, website } from '../../host/runtime';
prepare('light', "/home");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "studio-chat"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".studio-launch", "action": "click"}]);
