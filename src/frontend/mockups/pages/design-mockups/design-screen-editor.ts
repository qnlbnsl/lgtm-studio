// Title: design-screen-editor
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-editor');
await clickText('Edit design');
