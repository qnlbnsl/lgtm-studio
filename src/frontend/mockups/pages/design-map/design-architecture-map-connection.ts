// Title: Architecture · connection
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?from=a%3Aweb&to=a%3Aserver');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('connection'));
await openMapState('connection');
