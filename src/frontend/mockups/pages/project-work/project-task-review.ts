// Title: project-task — review
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/tasks/t21');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/tasks/t21');
