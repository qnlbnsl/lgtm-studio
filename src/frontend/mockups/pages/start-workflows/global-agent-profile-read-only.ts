// Title: global-agent-profile — read-only
import { prepare } from '../../host/runtime';
prepare('light', '/workflows/agent/shipped/builder');
const { mountWorkflow } = await import('../../records/start-workflows');
await mountWorkflow('global-agent-profile', 'read-only');
