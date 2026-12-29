// Title: settings-appearance — dusk
import { prepare, website } from '../../host/runtime';
prepare('dark', '/settings?section=appearance');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('appearance', 'dusk'));
