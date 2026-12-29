// Title: global-agent-profile — default
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/agent/global/builder');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-agent-profile', 'default');
