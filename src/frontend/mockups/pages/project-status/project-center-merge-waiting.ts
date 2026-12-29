// Title: Project center — merge-waiting
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/center');
const { projectPage } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/console/center', server => statusState(server, 'center', 'merge-waiting'));
