// Title: Harnesses — machine-sign-in
import { prepare, website } from '../../host/runtime';
prepare('light', '/harnesses');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('machine-sign-in'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": "#sign-in-claude-work .c-act .icon-btn", "action": "click"}, {"selector": "[role=\"menuitem\"]:nth-last-child(3)", "action": "click"}]);
await startSteps([{"selector": "#si-machine"}]);
