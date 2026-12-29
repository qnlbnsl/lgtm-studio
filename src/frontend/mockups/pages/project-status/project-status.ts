// Title: Project status — overview
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/status');
const { projectPage } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/console/status', server => statusState(server, 'status', 'overview'));
