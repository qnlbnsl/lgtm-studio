// Title: settings-reports — editor
import { prepare, website } from '../../host/runtime';
prepare('light', "/settings?section=reports");
const { startHome } = await import('../../records/start-home');
await website(startHome("settings-reports", "editor"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".session-reports .btn.primary", "action": "click"}]);
