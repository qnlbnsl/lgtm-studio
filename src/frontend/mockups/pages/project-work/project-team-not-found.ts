// Title: project-team — not-found
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
prepare('light', '/p/console/team/console-threads');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/team/console-threads', server => { server.set(WorkService.method.watchTeams, []); });
