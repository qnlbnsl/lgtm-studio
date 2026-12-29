// Title: project-agent — no-task
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
import { AgentService, AgentState } from '@lgtm/api/agents';
prepare('light', '/p/console/conversation/threads-b1');
const { projectPage, control } = await import('../../records/project');
const { workerCheckout } = await import('../../records/project-work');
await projectPage('/p/console/conversation/threads-b1', server => { workerCheckout(server); server.change(AgentService.method.watchAgents, 'threads-b1', { state: AgentState.IDLE, assignmentTaskId: undefined, assignmentSprintId: undefined, assignmentLabel: '', activity: '' }); server.set(WorkService.method.watchTasks, server.list<any>(WorkService.method.watchTasks).filter(t => t.holderAgentId !== 'threads-b1')); server.change(WorkService.method.watchSprints, 'sp2', { taskCounts: { queued: 1, claimed: 1 } }); });
