// Title: settings-connections-connect-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=connections');
const { mount } = await import('../../records/start-addons');
await mount('settings-connections', 'connect-dialog');
