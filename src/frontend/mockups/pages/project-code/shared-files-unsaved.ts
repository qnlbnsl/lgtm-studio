// Title: Files — unsaved
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/files?f=README.md');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/files?f=README.md', server => codeState(server, 'files', 'unsaved'), []);

const editor = await control('.cm-content[contenteditable=true]');
editor.focus();
document.execCommand('insertText', false, 'A draft waiting to be saved.');
