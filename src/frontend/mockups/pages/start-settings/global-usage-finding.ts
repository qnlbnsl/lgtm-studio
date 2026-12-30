// Title: global-usage — finding
import { prepare, website } from '../../host/runtime';
prepare('light', '/usage');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('usage', 'finding'));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".usg-cause .btn", "action": "click"}, {"selector": ".usg-chip"}]);
await startSteps([{ selector: '.usg-chip + .table-wrap tbody tr.usg-top td:first-child' }]);
