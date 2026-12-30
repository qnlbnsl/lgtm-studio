// Title: design-file-components
import { prepare } from '../../host/runtime';
prepare('light', '/r/orchard/design/file/components/overview');
const { mount, control, clickText, desktopStandIn } = await import('./setup.mts');
await mount('design-file-components');
