// Title: Actions — withdraw-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions?action=check');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions?action=check', server => actionState(server, 'withdraw-dialog'));
await control('.ac-meta');
(await control('.ac-head button:last-of-type')).click();
