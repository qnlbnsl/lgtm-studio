// Title: design-browser-shared
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-shared'); // stand-in, installed before website()
await mount('design-browser-shared');
