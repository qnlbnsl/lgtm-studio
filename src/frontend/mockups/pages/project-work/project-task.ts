// Title: project-task — claimed
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/tasks/t18');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks/t18');
