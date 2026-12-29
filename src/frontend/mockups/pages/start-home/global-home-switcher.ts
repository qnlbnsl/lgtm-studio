// Title: global-home — switcher
import { prepare, website } from '../../host/runtime';
prepare('light', "/home");
const { startHome } = await import('../../records/start-home');
await website(startHome("global-home", "switcher"));
const { openDialog } = await import('../../../../client/ui/src/actions');
openDialog({ type: 'switcher' });
const { startSteps } = await import('../../records/start-steps');
await startSteps([{ selector: '[role=dialog]' }]);
