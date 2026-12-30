// Title: design-file-palette
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/file/palette/colour');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-file-palette');
