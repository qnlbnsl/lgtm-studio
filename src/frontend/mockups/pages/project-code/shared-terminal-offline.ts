// Title: Terminal — offline
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/files');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/files', server => codeState(server, 'terminal', 'offline'), ['button.nav-item[aria-pressed]']);
