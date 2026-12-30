// Title: Architecture · conversation
import { prepare, website } from '../../host/runtime';
prepare('light', '/r/dockside/design/architecture?ask=1');
const { designMap, openMapState } = await import('../../records/design-map');
await website(await designMap('conversation'));
await openMapState('conversation');
