// Title: design-file-error
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/file');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-file-error');
