// Title: settings-remote — apply-failed
import { prepare, website } from '../../host/runtime';
prepare('light', '/settings?section=remote');
const { settingsWorkspace } = await import('../../records/start-settings');
await website(settingsWorkspace('remote', 'apply-failed'));
