// Title: project-sprint — not-found
import { prepare } from '../../host/runtime';
import { WorkService } from '@lgtm/api/work';
prepare('light', '/p/console/sprint/sp2/tasks');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks', server => { server.set(WorkService.method.watchSprints, server.list<any>(WorkService.method.watchSprints).filter(s => s.id !== 'sp2')); });
