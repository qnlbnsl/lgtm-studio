// Title: start-setup-addons-source-dialog
import { prepare } from '../../host/runtime';
prepare('light', '/setup');
const { mount } = await import('../../records/start-addons');
await mount('start-setup-addons', 'source-dialog');
