// Title: Actions — error
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions', server => actionState(server, 'error'));
