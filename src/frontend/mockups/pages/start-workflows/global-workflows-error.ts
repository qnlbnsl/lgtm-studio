// Title: global-workflows — error
import { prepare } from '../../host/runtime';
prepare('light', '/workflows');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflows', 'error');
