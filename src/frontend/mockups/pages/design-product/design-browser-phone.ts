// Title: design-browser-phone
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-phone'); // stand-in, installed before website()
await mount('design-browser-phone');
await control('.bw-bar'); await clickText('Phone');
