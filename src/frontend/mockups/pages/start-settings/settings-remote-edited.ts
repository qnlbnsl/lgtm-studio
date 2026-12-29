// Title: settings-remote — edited
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=remote');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('remote', 'edited'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": "#ra-port", "action": "type", "value": "9090"}]);
await startSteps([{ selector: '.svc-save .btn.ghost' }]);
document.querySelector<HTMLInputElement>('#ra-port')?.blur();
