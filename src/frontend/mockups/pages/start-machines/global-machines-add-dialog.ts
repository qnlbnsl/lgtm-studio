// Title: Machines — add-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('add-dialog'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".page-head .btn.primary", "action": "click"}]);
await startSteps([{"selector": "#runner-platform"}]);
