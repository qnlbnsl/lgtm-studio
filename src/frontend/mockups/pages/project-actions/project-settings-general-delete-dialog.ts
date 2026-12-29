// Title: Project settings — general, delete-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/settings');
const { projectPage, control } = await import('../../records/project');
const { settingsState } = await import('../../records/project-settings');
await projectPage('/p/console/settings', server => settingsState(server, 'general', 'delete-dialog'));
await control('#ps-name');
(await control('.svc-danger .btn.danger')).click();
