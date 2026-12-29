// Title: Project settings — agents, default
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings/agents');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings/agents', server => settingsState(server, 'agents', 'default'));
