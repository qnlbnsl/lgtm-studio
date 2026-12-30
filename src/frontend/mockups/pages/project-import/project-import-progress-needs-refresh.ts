// Title: Import progress — needs-refresh
import { prepare } from '../../host/runtime';
prepare('light', '/p/importlgtm/center/import');
const { projectPage } = await import('../../records/project');
const { importState } = await import('../../records/project-import');
await projectPage('/p/importlgtm/center/import', server => importState(server, 'progress', 'needs-refresh'), []);
