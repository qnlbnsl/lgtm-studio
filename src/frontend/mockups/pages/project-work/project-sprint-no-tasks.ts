// Title: project-sprint — no-tasks
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
prepare('light', '/p/console/sprint/sp2/tasks');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks', server => { server.set(WorkService.method.watchTasks, server.list<any>(WorkService.method.watchTasks).filter(t => t.sprintId !== 'sp2')); server.change(WorkService.method.watchSprints, 'sp2', { taskCounts: {} }); });
