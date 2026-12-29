// Title: project-sprint — plan
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/plan');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/plan');
