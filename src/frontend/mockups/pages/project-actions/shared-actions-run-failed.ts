// Title: Actions — run-failed
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions?run=console-failed');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions?run=console-failed', server => actionState(server, 'run-failed'));
