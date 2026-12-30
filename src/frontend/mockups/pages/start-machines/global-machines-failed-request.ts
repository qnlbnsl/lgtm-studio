// Title: Machines — failed-request
import { prepare, website } from '../../host/runtime';
prepare('light', '/machines');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('failed-request'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".topbar button.bell", "action": "click"}]);
await startSteps([{"selector": ".topbar [role=\"menuitem\"]"}]);
