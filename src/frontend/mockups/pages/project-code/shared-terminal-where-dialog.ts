// Title: Terminal — where-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/home');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/home', server => codeState(server, 'terminal', 'where-dialog'), ['button.nav-item[aria-pressed]']);
