// Title: Architecture · corrections
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=corrections');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('corrections'));
await openMapState('corrections');
