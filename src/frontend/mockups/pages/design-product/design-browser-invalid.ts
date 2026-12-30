// Title: design-browser-invalid
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-invalid'); // stand-in, installed before website()
await mount('design-browser-invalid');
