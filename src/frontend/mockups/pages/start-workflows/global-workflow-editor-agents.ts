// Title: global-workflow-editor — agents
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/flow/global/build-loop/agents');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-workflow-editor', 'agents');
