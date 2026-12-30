// Title: project-board — archived
import { prepare } from '../../host/runtime';
import { ProjectService } from '@lgtm/api/projects';
prepare('light', '/p/console/board');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/board', server => { server.change(ProjectService.method.watchProjects, 'console', { archived: true }); });
