// Title: Project settings — previews, empty
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings/previews');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings/previews', server => settingsState(server, 'previews', 'empty'));
