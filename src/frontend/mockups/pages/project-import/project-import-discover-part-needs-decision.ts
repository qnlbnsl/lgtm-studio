// Title: Import discover — part-needs-decision
import { prepare } from '../../host/runtime';
prepare('light', '/p/importlgtm/center/discover');
const { projectPage } = await import('../../records/project');
const { importState } = await import('../../records/project-import');
await projectPage('/p/importlgtm/center/discover', server => importState(server, 'discover', 'part-needs-decision'), []);
