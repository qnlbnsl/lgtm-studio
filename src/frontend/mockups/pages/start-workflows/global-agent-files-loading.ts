// Title: global-agent-files — loading
import { prepare } from '../../host/runtime';
prepare('light', '/agent-files');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-agent-files', 'loading');
