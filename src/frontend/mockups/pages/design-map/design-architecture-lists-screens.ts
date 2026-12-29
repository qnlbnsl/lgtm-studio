// Title: Architecture · screens
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=screens');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('screens'));
await openMapState('screens');
