// Title: global-workflow-editor — read-only
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/shipped/build-loop');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'read-only');
