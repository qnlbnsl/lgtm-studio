// Title: Architecture · coverage
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?list=coverage');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('coverage'));
await openMapState('coverage');
