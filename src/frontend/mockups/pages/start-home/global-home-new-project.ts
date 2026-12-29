// Title: global-home — new-project
import { prepare, website } from '../../host/runtime';
prepare('light', "/home");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "new-project"));
const { openDialog } = await import('../../../../client/ui/src/actions');
openDialog({ type: 'new-project' });
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: '[role=dialog]' }]);
