// Title: project-teams — empty
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
prepare('light', '/p/console/team');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/team', server => { server.set(WorkService.method.watchTeams, []); });
