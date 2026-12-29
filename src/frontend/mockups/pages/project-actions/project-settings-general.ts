// Title: Project settings — general, default
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings', server => settingsState(server, 'general', 'default'));
