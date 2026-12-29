// Title: design-screens-thumbnail
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-thumbnail');
(await control('button[aria-label="Collection preview"]')).click();
