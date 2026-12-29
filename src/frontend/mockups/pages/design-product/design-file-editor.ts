// Title: design-file-editor
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/file');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-file-editor');
await clickText('Open in OpenPencil');
