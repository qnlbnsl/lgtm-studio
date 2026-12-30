// Title: global-notifications — empty
import { prepare, website } from '../../host/runtime';
prepare('light', '/notifications');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('notifications', 'empty'));
