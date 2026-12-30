// Title: project-board — empty
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
prepare('light', '/p/console/board');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/board', server => { server.set(WorkService.method.watchSprints, []); });
