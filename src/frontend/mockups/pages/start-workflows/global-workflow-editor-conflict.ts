// Title: global-workflow-editor — conflict
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop/diagram?details=1');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'conflict');
