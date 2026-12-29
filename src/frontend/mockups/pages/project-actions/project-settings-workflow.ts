// Title: Project settings — workflow, default
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings/workflow');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings/workflow', server => settingsState(server, 'workflow', 'default'));
