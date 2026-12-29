// Title: Git — merge-review-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/git');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/git', server => codeState(server, 'git', 'merge-review-dialog'));
// The review captures the current ahead count; wait for the status reply first.
await control('.git-ab[title^="2 " ]');
(await control('.git-integrate button.primary')).click();
