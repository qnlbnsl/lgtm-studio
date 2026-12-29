// Title: design-browser-inspecting
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/browser');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
desktopStandIn('design-browser-inspecting'); // stand-in, installed before website()
await mount('design-browser-inspecting');
await clickText('Inspect');
