// Title: Architecture · flows
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=flows');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('flows'));
await openMapState('flows');
