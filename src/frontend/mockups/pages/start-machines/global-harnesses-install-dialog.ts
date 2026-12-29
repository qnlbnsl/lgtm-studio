// Title: Harnesses — install-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', '/harnesses');
const { startMachines } = await import('../../records/start-machines');
await website(startMachines('install-dialog'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": "#harness-cursor .svc-seg[aria-label=\"Workstation\"] button", "action": "click"}]);
await startSteps([{"selector": "[role=\"dialog\"] .dialog-head h2"}]);
