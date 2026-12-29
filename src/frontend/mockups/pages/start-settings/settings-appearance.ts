// Title: settings-appearance — default
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=appearance');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('appearance', 'default'));
