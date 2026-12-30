// Title: Git — no-commits
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/git');
const { projectPage, control } = await import('../../records/project');
const { codeState } = await import('../../records/project-code');
await projectPage('/p/console/git', server => codeState(server, 'git', 'no-commits'), ['.git-bar .seg button:nth-child(2)']);
