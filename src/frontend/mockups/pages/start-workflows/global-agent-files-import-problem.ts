// Title: global-agent-files — import-problem
import { prepare } from '../../host/runtime';
prepare('light', '/agent-files');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-agent-files', 'import-problem');
document.querySelector('.af-import')?.scrollIntoView({ block: 'start' });
