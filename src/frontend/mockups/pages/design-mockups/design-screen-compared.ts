// Title: design-screen-compared
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-compared');
await clickText('Compare');
