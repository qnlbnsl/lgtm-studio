// Title: design-browser-failed
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-failed'); // stand-in, installed before website()
await mount('design-browser-failed');
