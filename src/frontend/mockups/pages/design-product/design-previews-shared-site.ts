// Title: design-previews-shared-site
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/previews');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-previews-shared-site');
