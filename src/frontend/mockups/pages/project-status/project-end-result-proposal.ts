// Title: Project end-result — proposal
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/end-result');
const { projectPage } = await import('../../records/project');
const { statusState } = await import('../../records/project-status');
await projectPage('/p/console/end-result', server => statusState(server, 'end-result', 'proposal'));
