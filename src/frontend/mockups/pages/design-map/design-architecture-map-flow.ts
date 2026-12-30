// Title: Architecture · flow
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?flow=approve-import&one=1');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('flow'));
await openMapState('flow');
