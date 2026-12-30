// Title: global-workflow-editor — step-picker
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'step-picker');
