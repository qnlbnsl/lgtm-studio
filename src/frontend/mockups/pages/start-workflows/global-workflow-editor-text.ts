// Title: global-workflow-editor — text
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop/text');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'text');
