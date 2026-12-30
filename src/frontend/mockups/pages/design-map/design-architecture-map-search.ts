// Title: Architecture · search
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('search'));
await openMapState('search');
