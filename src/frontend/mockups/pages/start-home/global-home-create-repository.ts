// Title: global-home — create-repository
import { prepare, website } from '../../host/runtime';
prepare('light', "/home");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "create-repository"));
const { openDialog } = await import('../../../../client/ui/src/actions');
openDialog({ type: 'create-repository' });
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: '[role=dialog]' }]);
