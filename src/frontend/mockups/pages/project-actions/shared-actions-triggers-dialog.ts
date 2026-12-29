// Title: Actions — triggers-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/actions');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/r/lgtm/actions', server => actionState(server, 'triggers-dialog'));
await control('.ac-list .ac-progress');
(await control('.ac-top li:first-child button')).click();
