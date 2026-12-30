// Title: settings-workflow — default
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=workflow');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('workflow', 'default'));
