// Title: design-screen-frame-error
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-frame-error');
