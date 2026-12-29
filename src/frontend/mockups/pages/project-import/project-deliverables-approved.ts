// Title: Import deliverables — approved
import { prepare } from '../../host/runtime';
prepare('light', '/p/importlgtm/deliverables');
const { projectPage } = await import('../../records/project');
const { importState } = await import('../../records/project-import');
await projectPage('/p/importlgtm/deliverables', server => importState(server, 'deliverables', 'approved'), []);
