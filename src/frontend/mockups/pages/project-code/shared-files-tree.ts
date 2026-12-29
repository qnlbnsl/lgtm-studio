// Title: Files — tree
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/files');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/files', server => codeState(server, 'files', 'tree'), ['.fx-row.dir:first-child']);
