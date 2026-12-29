// Title: design-changes-empty
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/changes');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-changes-empty');
