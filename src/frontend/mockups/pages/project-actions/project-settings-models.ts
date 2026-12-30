// Title: Project settings — models, default
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings/models');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings/models', server => settingsState(server, 'models', 'default'));
