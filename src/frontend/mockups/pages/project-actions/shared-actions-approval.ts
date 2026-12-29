// Title: Actions — approval
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions?action=check');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions?action=check', server => actionState(server, 'approval'));
