// Title: Machines — rename-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('rename-dialog'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".svc-machines tbody tr:nth-child(2) .svc-acts button", "action": "click"}, {"selector": "[role=\"menuitem\"]:first-child", "action": "click"}]);
await startSteps([{"selector": "[role=\"dialog\"] input"}]);
