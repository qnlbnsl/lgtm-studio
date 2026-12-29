// Title: global-projects — archive-dialog
import { prepare, website } from '../../host/runtime';
prepare('light', "/projects");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-projects", "archive-dialog"));
const { startSteps } = await import('../../records/start-steps');
await startSteps([{"selector": ".project-list button[aria-label^=\"Archive\"]", "action": "click"}]);
