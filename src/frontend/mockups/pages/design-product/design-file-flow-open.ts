// Title: design-file-flow-open
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/file');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-file-flow-open');
(await control('button.dz-frame')).click();
