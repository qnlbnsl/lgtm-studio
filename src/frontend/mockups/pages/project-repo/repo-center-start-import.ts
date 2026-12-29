// Title: repo-center — start-import
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm', server => repoState(server, 'center', 'start-import'));
