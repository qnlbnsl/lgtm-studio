// Title: design-data-empty
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/data');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-data-empty');
