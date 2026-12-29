// Title: start-setup-addons-no-match
import { prepare } from '../../host/runtime';
prepare('light', '/setup');
const { mount } = await import('../../records/start-addons');
await mount('start-setup-addons', 'no-match');
