// Title: settings-defaults — loading
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=defaults');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('defaults', 'loading'));
