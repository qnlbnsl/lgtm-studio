// Title: design-components-empty
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/components');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-components-empty');
