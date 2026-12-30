// Title: settings-chrome-connected (desktop bridge stand-in)
import { prepare } from '../../host/runtime';
prepare('light', '/settings?section=chrome');
const { mount } = await import('../../records/start-addons');
await mount('settings-chrome', 'connected');
