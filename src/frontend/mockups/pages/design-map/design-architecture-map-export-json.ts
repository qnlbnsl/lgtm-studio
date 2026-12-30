// Title: Architecture · export-json
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('export-json'));
await openMapState('export-json');
