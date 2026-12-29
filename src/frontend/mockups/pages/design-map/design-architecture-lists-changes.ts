// Title: Architecture · changes
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=changes');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('changes'));
await openMapState('changes');
