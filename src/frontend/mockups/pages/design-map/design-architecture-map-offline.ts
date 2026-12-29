// Title: Architecture · offline
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('offline'));
await openMapState('offline');
