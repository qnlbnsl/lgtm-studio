// Title: settings-backup-changed
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=backup');
const { mount } = await import('../../records/start-addons');
await mount('settings-backup', 'changed');
