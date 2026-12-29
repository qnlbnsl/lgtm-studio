// Title: design-browser-page-loading
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-page-loading'); // stand-in, installed before website()
await mount('design-browser-page-loading');
