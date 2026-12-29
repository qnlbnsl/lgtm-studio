// Title: repo-settings-models — default
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/settings/models');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/settings/models', server => repoState(server, 'models', 'default'));
