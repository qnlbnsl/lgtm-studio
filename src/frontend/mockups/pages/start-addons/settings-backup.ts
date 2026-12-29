// Title: settings-backup
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=backup');
const { mount } = await import('../../records/start-addons');
await mount('settings-backup', 'default');
