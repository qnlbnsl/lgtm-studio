// Title: Harnesses — sign-in-add
import { prepare, website } from '../../host/runtime';
prepare('light', '/harnesses');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('sign-in-add'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: "#registry-agent" }]);
await startSteps([{"selector": "#harness-claude .svc-card-head button:last-child", "action": "click"}]);
await startSteps([{"selector": "#registry-runner"}]);
