// Title: Project settings — agent-files, default
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings/agent-files');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings/agent-files', server => settingsState(server, 'agent-files', 'default'));
