// Title: Harnesses — sign-in-remove
import { prepare, website } from '../../host/runtime';
prepare('light', '/harnesses');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('sign-in-remove'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": "#sign-in-claude-work .c-act .icon-btn", "action": "click"}, {"selector": "[role=\"menuitem\"]:last-child", "action": "click"}]);
await startSteps([{"selector": "[role=\"dialog\"] .dialog-head h2"}]);
