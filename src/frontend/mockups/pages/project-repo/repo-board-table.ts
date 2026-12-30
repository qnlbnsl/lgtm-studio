// Title: repo-board — table
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/board/table');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/board/table', server => repoState(server, 'board', 'table'));
