// Title: Architecture · item
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?item=a%3Aweb');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('item'));
await openMapState('item');
