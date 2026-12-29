// Title: project-sprint — tasks
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/tasks');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks');
