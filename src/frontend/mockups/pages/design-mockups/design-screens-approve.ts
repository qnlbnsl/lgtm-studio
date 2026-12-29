// Title: design-screens-approve
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screens-approve');
await clickText('Approve design');
