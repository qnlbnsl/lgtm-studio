// Title: project-sprint — add-task
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/tasks');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks');
await control('.tk-t-label a');
(await control('.tk-tabrow button[aria-expanded]')).click();
