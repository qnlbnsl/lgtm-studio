// Title: design-browser-picking
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-picking'); // stand-in, installed before website()
await mount('design-browser-picking');
(await control('button[aria-label="Pick an element"]')).click();
