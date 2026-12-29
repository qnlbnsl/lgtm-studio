// Title: settings-git — default
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=git');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('git', 'default'));
