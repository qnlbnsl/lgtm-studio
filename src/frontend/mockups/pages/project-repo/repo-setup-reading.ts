// Title: repo-setup — reading
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/settings/import');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/settings/import', server => repoState(server, 'setup', 'reading'));
