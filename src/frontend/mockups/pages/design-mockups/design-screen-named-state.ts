// Title: design-screen-named-state
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/screen/collection');
const { mount, control, clickText } = await import('./setup.mts');
await mount('design-screen-named-state');
const select = await control('select[aria-label="State"]') as HTMLSelectElement; select.value = 'Empty'; select.dispatchEvent(new Event('change', { bubbles: true }));
