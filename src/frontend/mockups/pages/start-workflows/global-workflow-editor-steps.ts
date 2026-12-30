// Title: global-workflow-editor — steps
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop/steps');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'steps');
