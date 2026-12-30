// Title: design-components-demo
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/components');
const { mount, clickText, keepSampleAddress } = await import('./setup.mts');
await mount('design-components-demo');
await clickText('Preview');
await keepSampleAddress('/p/console/design/components', 'demo=collection-filter', '.mk-comps button[aria-expanded="true"]');
