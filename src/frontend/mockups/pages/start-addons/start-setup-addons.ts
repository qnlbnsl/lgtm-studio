// Title: start-setup-addons
import { prepare } from '../../host/runtime';
prepare('light', '/setup');
const { mount } = await import('../../records/start-addons');
await mount('start-setup-addons', 'default');
