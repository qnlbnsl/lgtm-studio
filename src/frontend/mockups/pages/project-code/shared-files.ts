// Title: Files — text-file
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/files?f=README.md');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/files?f=README.md', server => codeState(server, 'files', 'text-file'), []);
