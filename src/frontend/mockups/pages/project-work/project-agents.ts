// Title: project-agents — roster
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/agents');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/agents');
// The unfiltered empty roster is unreachable: server/agent-records.ts:199-201 requires the project lead.
// worker-history.ts:4-6 and 18-20 always retain that lead in the roster.
