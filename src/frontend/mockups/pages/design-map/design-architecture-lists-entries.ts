// Title: Architecture · entries
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=entries');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('entries'));
await openMapState('entries');
