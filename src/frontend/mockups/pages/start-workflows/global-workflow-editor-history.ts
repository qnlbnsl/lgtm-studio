// Title: global-workflow-editor — history
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop/history');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'history');
document.querySelector('.wfb-history')?.scrollIntoView({ block: 'start' });
