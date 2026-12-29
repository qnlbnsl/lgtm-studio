// Title: project-sprint — acceptance
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/sprint/sp2/acceptance');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/sprint/sp2/acceptance');
