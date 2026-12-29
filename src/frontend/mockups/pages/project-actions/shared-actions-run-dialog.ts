// Title: Actions — run-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions?action=publish');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions?action=publish', server => actionState(server, 'run-dialog'));
await control('.ac-meta');
(await control('.ac-head button:first-of-type')).click();
