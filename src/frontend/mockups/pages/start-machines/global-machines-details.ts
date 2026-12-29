// Title: Machines — details
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('details'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".svc-machines tbody tr:nth-child(1) .svc-twist", "action": "click"}]);
await startSteps([{"selector": ".svc-detail"}]);
