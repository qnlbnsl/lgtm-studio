// Title: settings-addons-panel
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=addons');
const { mount } = await import('../../records/start-addons');
await mount('settings-addons', 'panel');
