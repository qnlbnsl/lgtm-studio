// Title: design-screen-phone
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-phone');
(await control('button[aria-label="Phone"]')).click();
