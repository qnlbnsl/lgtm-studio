// Title: repo-board — roadmap
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/board/roadmap');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/board/roadmap', server => repoState(server, 'board', 'roadmap'));
