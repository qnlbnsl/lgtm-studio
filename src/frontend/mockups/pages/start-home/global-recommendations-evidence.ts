// Title: global-recommendations — evidence
import { prepare, website } from '../../host/runtime';
prepare('light', "/home?view=recommendations");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-recommendations", "evidence"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".rec-list article button.link", "action": "click"}]);
