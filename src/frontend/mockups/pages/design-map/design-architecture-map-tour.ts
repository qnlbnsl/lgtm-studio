// Title: Architecture · tour
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?tour=1');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('tour'));
await openMapState('tour');
