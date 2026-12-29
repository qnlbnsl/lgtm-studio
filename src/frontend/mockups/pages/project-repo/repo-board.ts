// Title: repo-board — board
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/board');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/board', server => repoState(server, 'board', 'board'));
