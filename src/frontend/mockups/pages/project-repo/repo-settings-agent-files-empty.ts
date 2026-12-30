// Title: repo-settings-agent-files — empty
import { prepare } from '../../host/runtime';
prepare('light', '/r/lgtm/settings/agent-files');
const { projectPage, control } = await import('../../records/project');
const { repoState } = await import('../../records/project-repo');
await projectPage('/r/lgtm/settings/agent-files', server => repoState(server, 'agent-files', 'empty'));
