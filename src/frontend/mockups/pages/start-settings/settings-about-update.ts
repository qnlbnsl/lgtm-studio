// Title: settings-about — update
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=about');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('about', 'update'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".svc-pane .svc-rows .btn.sm", "action": "click"}]);
await startSteps([{ selector: '.svc-pane .svc-control [role="status"]' }]);
