// Title: design-screen-not-found
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/missing');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-not-found');
