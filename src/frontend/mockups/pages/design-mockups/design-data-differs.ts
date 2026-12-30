// Title: design-data-differs
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/data');
const { mount, control, keepSampleAddress } = await import('./setup.mts');
await mount('design-data-differs');
(await control('.wf-bar .seg button:nth-child(3)')).click();
await keepSampleAddress('/p/console/design/data', 'filter=differs', '.wf-bar .seg button:nth-child(3)[aria-pressed="true"]');
