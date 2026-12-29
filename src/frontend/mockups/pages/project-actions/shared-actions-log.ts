// Title: Actions — log
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/actions?run=console-passed');
const { projectPage, control } = await import('../../records/project');
const { actionState } = await import('../../records/project-actions');
await projectPage('/p/console/actions?run=console-passed', server => actionState(server, 'log'));
await control('.wf-joblist button');
(await control('.wf-step-row button')).click();
