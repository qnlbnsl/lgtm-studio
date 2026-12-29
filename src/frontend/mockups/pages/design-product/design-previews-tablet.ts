// Title: design-previews-tablet
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/previews');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-previews-tablet');
await control('.bw-bar'); await clickText('Tablet');
