// Title: project-team — team
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/team/console-threads');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/team/console-threads');
