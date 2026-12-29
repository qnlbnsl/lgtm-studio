// Title: Machines — remove-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('remove-dialog'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".svc-machines tbody tr:nth-child(2) .svc-acts button", "action": "click"}, {"selector": "[role=\"menuitem\"]:last-child", "action": "click"}]);
await startSteps([{"selector": "[role=\"dialog\"] .dialog-head h2"}]);
