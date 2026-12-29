// Title: project-teams — list
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/team');
const { projectPage, control } = await import('../../records/project');
await projectPage('/p/console/team');
