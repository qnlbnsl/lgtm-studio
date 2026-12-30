// Title: design-changes-compared
import { prepare } from '../../host/runtime';
prepare('light', '/p/console/design/changes');
const { mount, clickText, keepSampleAddress } = await import('./setup.mts');
await mount('design-changes-compared');
await clickText('Compare');
await keepSampleAddress('/p/console/design/changes', 'change=filter-change', '.mk-cmprow');
