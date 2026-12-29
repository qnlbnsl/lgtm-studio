// Title: project-task — done
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp1/tasks/t11');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp1/tasks/t11');
