// Title: settings-stall-watch — off
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=stall-watch');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('stall-watch', 'off'));
