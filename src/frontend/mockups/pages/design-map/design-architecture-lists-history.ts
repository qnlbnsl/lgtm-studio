// Title: Architecture · history
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=history');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('history'));
await openMapState('history');
