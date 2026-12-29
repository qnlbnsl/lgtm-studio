// Title: design-screens-approved
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-approved');
