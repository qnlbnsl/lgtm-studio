// Title: design-browser
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser'); // stand-in, installed before website()
await mount('design-browser');
